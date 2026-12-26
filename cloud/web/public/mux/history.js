// Native-scrolling scrollback.
//
// The terminal area is one ordinary scroll container: the scrollback as plain DOM rows,
// then xterm's live screen as the last child. The browser scrolls it on the compositor
// with its own momentum and rubber-banding; no JS runs in the scroll path. xterm's own
// viewport never scrolls; its buffer is just the data source for the rows.
//
// Rows mirror xterm buffer lines [start, end) of the normal buffer's scrollback
// (end === baseY when in sync). Every row is exactly one cell high and characters advance
// exactly one cell, so a line looks identical before and after it leaves the live screen.

import { cellLinkId, linkUri, classifyLink } from './links.js';
import { xterm256, cellSize, applyCellMetrics, indexAtColumn, rowRuns, PRIVATE_USE, CELL_FILLING, ZERO_WIDTH } from './term-util.js';
import { findWrappedLinks } from './wrap-links.js';
import { ansiLineHTML } from './ansi-row.js';

const isHistoryRow = (n) => n?.classList?.contains('hr');
function prevHistoryRow(r) {
  let p = r.previousElementSibling;
  while (p && !isHistoryRow(p)) p = p.previousElementSibling;
  if (p) return p;
  let c = r.parentElement?.previousElementSibling;
  while (c && !c.classList?.contains('hchunk')) c = c.previousElementSibling;
  return c ? [...c.children].reverse().find(isHistoryRow) || null : null;
}
function nextHistoryRow(r) {
  let p = r.nextElementSibling;
  while (p && !isHistoryRow(p)) p = p.nextElementSibling;
  if (p) return p;
  let c = r.parentElement?.nextElementSibling;
  while (c && !c.classList?.contains('hchunk')) c = c.nextElementSibling;
  return c ? [...c.children].find(isHistoryRow) || null : null;
}

// Convert one `.hr` DOM row into cell descriptors matching live.js's cell array.
function domRowCells(rowEl, rowIdx) {
  const cells = [];
  let col = 0;
  for (const { text, width } of rowRuns(rowEl)) {
    if (width === 2) {
      cells.push({ ch: text, row: rowIdx, col, w: 2 });
      col += 2;
      continue;
    }
    let first = true;
    for (const ch of text) {
      if (!first && ZERO_WIDTH.test(ch) && cells.length) {
        cells[cells.length - 1].ch += ch;
      } else {
        cells.push({ ch, row: rowIdx, col, w: 1 });
        col++;
      }
      first = false;
    }
  }
  return cells;
}

const CHUNK = 128;          // rows per chunk (chunks skip rendering while offscreen)
const SYNC_NEWEST = 200;    // rows built synchronously on rebuild; older ones arrive idle
const IDLE_BATCH = 200;     // rows per idle step while back-filling
const STALE_MAX = 2000;     // trimmed rows we tolerate keeping while the user is scrolled up
const PINNED_MAX_ROWS = 400;// max rows kept in DOM while pinned at bottom (trims lazy remote rows)
const PAGE_SIZE = 300;      // older tmux history rows fetched per scroll-up page

const idle = window.requestIdleCallback
  ? (fn) => window.requestIdleCallback(fn, { timeout: 120 })
  : (fn) => setTimeout(fn, 16);

const esc = (s) => s.replace(/[&<>]/g, (c) => (c === '&' ? '&amp;' : c === '<' ? '&lt;' : '&gt;'));

export class History {
  constructor({ term, scroller, el, theme, onPinnedChange }) {
    this.term = term;
    this.scroller = scroller;
    this.el = el;
    this.onPinnedChange = onPinnedChange || (() => {});
    this.palette = [
      theme.black, theme.red, theme.green, theme.yellow, theme.blue, theme.magenta, theme.cyan, theme.white,
      theme.brightBlack, theme.brightRed, theme.brightGreen, theme.brightYellow,
      theme.brightBlue, theme.brightMagenta, theme.brightCyan, theme.brightWhite,
    ];
    for (let i = 16; i < 256; i++) this.palette.push(xterm256(i));
    this.fg = theme.foreground;
    this.bg = theme.background;
    this.cell = null; // reused IBufferCell
    // Links behind words (links.js): xterm's link id -> address, for the ids drawn into rows.
    // Kept here because xterm forgets an address once its lines are trimmed, while the rows
    // that show it may stay a while longer (stale rows).
    this.links = new Map();

    this.chunks = []; // [{ el, n }]
    this.rows = 0;    // rows in the DOM (remoteRows + stale + (end - start))
    this.start = 0;   // buffer line of the first *current* row (after remoteRows + stale)
    this.end = 0;     // buffer line after the last row
    this.staleMax = STALE_MAX;
    this.stale = 0;   // rows for lines xterm has already trimmed
    this.remoteRows = 0;    // lazily-fetched older tmux rows prepended above xterm's buffer
    this.historyTotal = 0;  // tmux history_size reported at last seed
    this.hasMore = false;
    this.loadingMore = false;
    this.loadGen = 0;
    this.fetchHistory = null;
    this.topNear = false;
    this.marker = null;
    this.markerLine = 0;
    this.fillTo = 0;  // back-fill: buffer lines [fillFrom, start) still to prepend
    this.fillGen = 0;
    this.needRebuild = true;
    this.hidden = false;
    this.pinned = true;
    this.cols = term.cols;

    this.holding = false;
    this._raf = 0;
    el.style.color = theme.foreground;

    // Top sentinel + subtle loading indicator for lazy scroll-up history pagination.
    this.topSentinel = document.createElement('div');
    this.topSentinel.className = 'h-top-sentinel';
    this.moreEl = document.createElement('div');
    this.moreEl.className = 'h-more';
    this.moreEl.textContent = 'Loading older output…';
    this.moreEl.hidden = true;
    this.ul = document.createElement('div');
    this.ul.className = 'link-hover';
    this.hoverKey = '';
    el.append(this.topSentinel, this.moreEl, this.ul);

    term.onWriteParsed(() => this.schedule());
    term.onResize(() => { if (term.cols !== this.cols) { this.cols = term.cols; this.needRebuild = true; } this.schedule(); });

    // Whether the user is at the bottom comes from an IntersectionObserver on a sentinel
    // after the live screen, not from scroll events: nothing of ours runs per scroll frame.
    this.sentinel = document.createElement('div');
    this.sentinel.style.cssText = 'height:1px;margin-top:-1px;pointer-events:none';
    scroller.append(this.sentinel);
    new IntersectionObserver((ents) => {
      const e = ents[ents.length - 1];
      this.setPinned(e.isIntersecting);
    }, { root: scroller, rootMargin: '0px 0px 4px 0px', threshold: 0 }).observe(this.sentinel);

    new IntersectionObserver((ents) => {
      const e = ents[ents.length - 1];
      this.topNear = e.isIntersecting;
      if (this.topNear && !this.pinned) this.maybeLoadOlder();
    }, { root: scroller, rootMargin: '400px 0px 0px 0px', threshold: 0 }).observe(this.topSentinel);
    // Size changes (keyboard, rotation, font size, grid size) keep a pinned view pinned. These
    // callbacks run after layout and before paint, so there is no visible jump.
    const ro = new ResizeObserver(() => { this.measureIfChanged(); if (this.pinned) this.toBottom(); });
    ro.observe(scroller);
    if (term.element) ro.observe(term.element);
  }

  // The next output is a seed (full reset + history): don't mirror the half-written state.
  hold() { this.holding = true; }
  setRemoteMeta({ historyTotal = 0, historyLoaded = 0, fetchHistory = null } = {}) {
    this.loadGen++;
    this.loadingMore = false;
    this.moreEl.hidden = true;
    this.remoteRows = 0;
    this.historyTotal = Math.max(0, Number(historyTotal) || 0);
    this.fetchHistory = fetchHistory;
    this.hasMore = !!fetchHistory && this.historyTotal > Math.max(0, Number(historyLoaded) || 0);
  }
  release() {
    this.holding = false;
    this.needRebuild = true;
    this.schedule();
  }

  // ---------------------------------------------------------------- geometry

  measure() {
    const dims = cellSize(this.term);
    let cw = dims?.width, ch = dims?.height;
    if (!cw || !ch) {
      const scr = this.term.element?.querySelector('.xterm-screen');
      if (!scr) return;
      const r = scr.getBoundingClientRect();
      cw = r.width / this.term.cols;
      ch = r.height / this.term.rows;
    }
    this.rawCh = ch;
    this.cw = cw;
    this.ch = applyCellMetrics(this.el, this.term, cw, ch);
    this.fs = this.term.options.fontSize;
  }

  measureIfChanged() {
    const c = cellSize(this.term);
    if (c && (c.width !== this.cw || c.height !== this.rawCh || this.term.options.fontSize !== this.fs)) this.measure();
  }

  get atBottom() {
    const sc = this.scroller;
    return sc.scrollTop + sc.clientHeight >= sc.scrollHeight - 6;
  }

  setPinned(p) {
    if (p === this.pinned) return;
    this.pinned = p;
    this.onPinnedChange(p);
    if (p && (this.stale || this.rows > PINNED_MAX_ROWS)) this.schedule();
    if (!p && (this.topNear || this.scroller.scrollTop < 400)) this.maybeLoadOlder();
  }

  toBottom() {
    const sc = this.scroller;
    const max = sc.scrollHeight - sc.clientHeight;
    if (sc.scrollTop < max) sc.scrollTop = max;
    this.setPinned(true);
  }

  // Scroll so buffer line y (of the normal buffer) is in view, a third of the way down, and
  // return where its row is (px from the top of the scroller's content), or null when it is
  // on the live screen (scrolled to the bottom) or not built yet.
  scrollToLine(y) {
    const t = this.term;
    if (this.hidden || y >= t.buffer.normal.baseY) { this.toBottom(); return null; }
    if (y < this.start) return null;
    const top = this.el.offsetTop + (this.remoteRows + this.stale + y - this.start) * this.ch;
    const sc = this.scroller;
    sc.scrollTop = Math.max(0, top - sc.clientHeight / 3);
    this.setPinned(false);
    return top;
  }

  // Hidden while a full-screen program runs. If the reader had scrolled up when it started,
  // they come back to the same place when it ends; otherwise to the bottom as before.
  setHidden(h) {
    if (h === this.hidden) return;
    // Where the reader is, taken before the rows go. A place still waiting to be restored
    // (a seed passes through the normal screen on its way back to the full-screen one) is kept.
    if (h) this.saved = this.restoreTo || (!this.pinned && this.rows ? this.anchor() : null);
    this.hidden = h;
    this.el.hidden = h;
    if (h) {
      this.fillGen++;
      this.restoreTo = null;
      this.toBottom();
      return;
    }
    const saved = this.saved;
    this.saved = null;
    // The normal screen doesn't change underneath a full-screen program, so the rows are
    // still right and the place can be restored now, before anything new is appended below.
    // After a rebuild (a seed while it ran) it's restored once the rows are back.
    if (saved && !this.needRebuild && !this.holding) this.restore(saved);
    else { this.restoreTo = saved; this.toBottom(); }
    this.schedule();
  }

  // Where the reader is: the top visible row, counted back from the newest row (rows above
  // are numbered the same way after a rebuild), plus how far into that row.
  anchor() {
    const ch = this.ch || 1;
    const top = Math.max(0, this.scroller.scrollTop - this.el.offsetTop);
    const r = Math.min(this.rows - 1, Math.floor(top / ch));
    return { fromEnd: this.rows - r, frac: top - r * ch };
  }

  // Scroll back to an anchor. False while the row isn't built yet (back-fill still running).
  restore(a) {
    const r = this.rows - a.fromEnd;
    const ready = r >= 0 || this.fillTo <= 0;
    const top = this.el.offsetTop + Math.max(0, r) * this.ch + (r >= 0 ? a.frac : 0);
    const sc = this.scroller;
    const max = sc.scrollHeight - sc.clientHeight;
    if (top >= max - 2) { this.toBottom(); return true; }
    sc.scrollTop = top;
    this.setPinned(false);
    return ready;
  }

  // ---------------------------------------------------------------- sync

  schedule() {
    if (this._raf) return;
    this._raf = requestAnimationFrame(() => { this._raf = 0; this.sync(); });
  }

  sync() {
    const t = this.term;
    const buf = t.buffer.normal;
    if (this.holding || this.hidden) return;
    if (t.buffer.active !== buf) return; // alternate screen: nothing changes in normal
    this.measureIfChanged();
    const baseY = buf.baseY;

    // Lines trimmed off the top of xterm's scrollback since last time.
    let trimmed = 0;
    if (!this.needRebuild) {
      if (!this.marker || this.marker.isDisposed) {
        // More output than the whole scrollback since the last frame (or the program
        // cleared it). If the user is reading history, keep what they see as stale rows
        // and add the new lines below instead of rebuilding under them.
        if (!this.pinned && this.rows && this.fillTo <= 0) {
          this.stale = this.rows - this.remoteRows;
          this.start = this.end = this.fillTo = 0;
        } else this.needRebuild = true;
      } else trimmed = this.markerLine - this.marker.line;
    }
    if (!this.needRebuild && (this.end - trimmed > baseY + t.rows || trimmed < 0)) this.needRebuild = true;
    if (this.needRebuild) {
      this.rebuild();
      if (this.restoreTo && this.restore(this.restoreTo)) this.restoreTo = null;
      return;
    }

    const wasPinned = this.pinned && this.atBottom;
    if (!wasPinned && this.pinned) {
      this.pinned = false;
      this.onPinnedChange(false);
    }
    let topDelta = 0; // rows added (+) or removed (-) above the user's view

    if (trimmed) {
      this.start -= trimmed;
      this.end -= trimmed;
      this.fillTo -= trimmed;
      if (this.start < 0) { this.stale += -this.start; this.start = 0; }
      if (this.fillTo < 0) this.fillTo = 0;
    }
    // Rows for lines xterm has trimmed stay while the user is reading up there (changing
    // scrollTop would also stop a fling). Past a limit, drop the ones well above the view.
    if (this.stale && (wasPinned || this.stale > this.staleMax)) {
      let n = this.stale + (wasPinned ? this.remoteRows : 0);
      if (!wasPinned) {
        const above = Math.floor(this.scroller.scrollTop / this.ch) - 2 * this.term.rows;
        n = Math.max(0, Math.min(this.remoteRows + this.stale, above));
      }
      if (n > 0) {
        const dropRemote = Math.min(n, this.remoteRows);
        const dropStale = Math.min(n - dropRemote, this.stale);
        const totalDrop = dropRemote + dropStale;
        if (totalDrop > 0) {
          this.removeTop(totalDrop);
          topDelta -= totalDrop;
          this.remoteRows -= dropRemote;
          this.stale -= dropStale;
          if (dropRemote > 0) this.hasMore = !!this.fetchHistory;
        }
      }
    }
    if (this.end > baseY) {
      // Rows grew: xterm pulled lines back from scrollback onto the screen.
      const n = Math.min(this.end - baseY, this.rows - this.remoteRows - this.stale);
      this.removeBottom(n);
      this.end -= n;
      if (this.end < this.start) { this.start = this.end; }
    } else if (this.end < baseY) {
      this.appendRows(this.html(this.end, baseY), baseY - this.end);
      this.end = baseY;
    }
    // While pinned at the bottom, keep the DOM compact (<= PINNED_MAX_ROWS) by trimming old
    // rows off the top (remote first, then stale, then older xterm rows). They reload on demand
    // whenever the user scrolls back up.
    if (wasPinned && this.rows > PINNED_MAX_ROWS) {
      let drop = this.rows - PINNED_MAX_ROWS;
      const dropRemote = Math.min(drop, this.remoteRows);
      drop -= dropRemote;
      const dropStale = Math.min(drop, this.stale);
      drop -= dropStale;
      const dropBuf = Math.min(drop, Math.max(0, this.end - this.start));
      const totalDrop = dropRemote + dropStale + dropBuf;
      if (totalDrop > 0) {
        this.removeTop(totalDrop);
        this.remoteRows -= dropRemote;
        this.stale -= dropStale;
        this.start += dropBuf;
        this.fillTo = Math.max(this.fillTo, this.start);
        if (dropRemote > 0 || dropStale > 0 || this.start > 0) this.hasMore = !!this.fetchHistory;
        topDelta -= totalDrop;
      }
    }
    this.placeMarker();
    if (wasPinned) this.toBottom();
    else if (topDelta) this.scroller.scrollTop += topDelta * this.ch;
  }

  placeMarker() {
    const t = this.term;
    if (this.marker) this.marker.dispose();
    // Marker at the top of the live screen; how far it moves up tells us what was trimmed.
    this.marker = t.registerMarker(-t.buffer.normal.cursorY) || null;
    this.markerLine = this.marker ? this.marker.line : 0;
  }

  rebuild() {
    const buf = this.term.buffer.normal;
    this.needRebuild = false;
    this.fillGen++;
    this.loadGen++;
    this.loadingMore = false;
    this.moreEl.hidden = true;
    this.measure();
    for (const c of this.chunks) c.el.remove();
    this.chunks = [];
    this.rows = 0;
    this.stale = 0;
    this.remoteRows = 0;
    const baseY = buf.baseY;
    const from = Math.max(0, baseY - SYNC_NEWEST);
    this.start = from;
    this.end = baseY;
    if (baseY > from) this.appendRows(this.html(from, baseY), baseY - from);
    this.fillTo = from;
    this.hasMore = !!this.fetchHistory && (this.historyTotal > baseY || from > 0);
    this.placeMarker();
    this.toBottom();
    // Only backfill immediately if restoring a scrolled-up anchor; otherwise older rows load
    // lazily when the user actually scrolls up, keeping tablet/web DOM lean.
    if (this.fillTo > 0 && this.restoreTo) this.backfill(this.fillGen);
  }

  // Lazy scroll-up pagination: first drain any unrendered rows still in xterm's local buffer
  // (instant, zero network), then fetch older pages on demand from tmux via /history.
  maybeLoadOlder() {
    if (this.loadingMore || this.hidden || this.holding || this.rows <= 0) return;
    if (this.start > 0) {
      this.loadLocalOlder();
      return;
    }
    if (!this.hasMore || !this.fetchHistory) return;
    this.loadOlder();
  }

  loadLocalOlder() {
    if (this.marker && !this.marker.isDisposed) {
      const trimmed = this.markerLine - this.marker.line;
      if (trimmed) { this.start = Math.max(0, this.start - trimmed); this.end = Math.max(0, this.end - trimmed); this.fillTo = Math.max(0, this.fillTo - trimmed); this.markerLine = this.marker.line; }
    }
    const to = this.start;
    const from = Math.max(0, to - IDLE_BATCH);
    if (to <= from) {
      this.fillTo = 0;
      if (this.hasMore && this.fetchHistory) this.loadOlder();
      return;
    }
    const n = to - from;
    const wasPinned = this.pinned && this.atBottom;
    this.prependRows(this.html(from, to), n);
    this.start = from;
    this.fillTo = from;
    if (wasPinned) this.toBottom();
    else if (this.ch) this.scroller.scrollTop += n * this.ch;
    if (!this.pinned && this.scroller.scrollTop < 120) {
      requestAnimationFrame(() => this.maybeLoadOlder());
    }
  }

  async loadOlder() {
    const gen = this.loadGen;
    const before = this.rows;
    this.loadingMore = true;
    let showTimer = setTimeout(() => {
      if (gen === this.loadGen && this.loadingMore) this.moreEl.hidden = false;
    }, 150);
    let page = null;
    try {
      page = await this.fetchHistory(before, PAGE_SIZE);
    } catch {
      page = null;
    } finally {
      clearTimeout(showTimer);
      if (gen === this.loadGen) {
        this.loadingMore = false;
        this.moreEl.hidden = true;
      }
    }
    if (gen !== this.loadGen) return;
    if (!page) {
      // Transient error: retry shortly if the user is still near the top of scrollback.
      setTimeout(() => {
        if (gen === this.loadGen && !this.pinned && this.hasMore && this.scroller.scrollTop < 120) {
          this.maybeLoadOlder();
        }
      }, 1500);
      return;
    }
    if (!Array.isArray(page.lines) || page.lines.length === 0) {
      if (page.hasMore === false) this.hasMore = false;
      return;
    }
    const htmls = page.lines.map((line) => ansiLineHTML(line, this.palette, this.fg, this.bg));
    const n = htmls.length;
    const wasPinned = this.pinned && this.atBottom;
    this.prependRows(htmls, n);
    this.remoteRows += n;
    this.hasMore = !!page.hasMore;
    if (wasPinned) this.toBottom();
    else if (this.ch) this.scroller.scrollTop += n * this.ch;
    // If the user is still right at the top and more history exists, keep going smoothly.
    if (!this.pinned && this.hasMore && this.scroller.scrollTop < 120) {
      requestAnimationFrame(() => this.maybeLoadOlder());
    }
  }

  // Older rows arrive in idle time when restoring a scrolled-up anchor after leaving alt-screen.
  backfill(gen) {
    idle(() => {
      if (gen !== this.fillGen) return;
      if (!this.restoreTo) return;
      if (this.term.buffer.active !== this.term.buffer.normal) { this.backfill(gen); return; }
      // Account for trimming since the last step.
      if (this.marker && !this.marker.isDisposed) {
        const trimmed = this.markerLine - this.marker.line;
        if (trimmed) { this.start -= trimmed; this.end -= trimmed; this.fillTo -= trimmed; this.markerLine = this.marker.line; }
      }
      const to = Math.max(0, Math.min(this.fillTo, this.start));
      const from = Math.max(0, to - IDLE_BATCH);
      if (to > from) {
        const wasPinned = this.pinned && this.atBottom;
        this.prependRows(this.html(from, to), to - from);
        this.start = from;
        this.fillTo = from;
        if (this.restoreTo) { if (this.restore(this.restoreTo)) this.restoreTo = null; }
        else if (wasPinned) this.toBottom();
        else this.scroller.scrollTop += (to - from) * this.ch;
      }
      this.fillTo = from;
      if (from > 0 && this.restoreTo) this.backfill(gen);
    });
  }

  // ---------------------------------------------------------------- DOM rows

  newChunk() {
    const el = document.createElement('div');
    el.className = 'hchunk';
    return { el, n: 0 };
  }

  setChunkSize(c) { c.el.style.height = `calc(var(--ch) * ${c.n})`; }

  appendRows(htmls, n) {
    let i = 0;
    while (i < n) {
      let c = this.chunks[this.chunks.length - 1];
      if (!c || c.n >= CHUNK) { c = this.newChunk(); this.chunks.push(c); this.el.append(c.el); }
      const take = Math.min(CHUNK - c.n, n - i);
      c.el.insertAdjacentHTML('beforeend', htmls.slice(i, i + take).join(''));
      c.n += take;
      this.setChunkSize(c);
      i += take;
    }
    this.rows += n;
  }

  prependRows(htmls, n) {
    const first = this.chunks[0]?.el || null;
    const frag = document.createDocumentFragment();
    const made = [];
    for (let i = 0; i < n; i += CHUNK) {
      const c = this.newChunk();
      const take = Math.min(CHUNK, n - i);
      c.el.innerHTML = htmls.slice(i, i + take).join('');
      c.n = take;
      this.setChunkSize(c);
      made.push(c);
      frag.append(c.el);
    }
    this.el.insertBefore(frag, first);
    this.chunks.unshift(...made);
    this.rows += n;
  }

  removeTop(n) {
    while (n > 0 && this.chunks.length) {
      const c = this.chunks[0];
      if (c.n <= n) { c.el.remove(); this.chunks.shift(); n -= c.n; this.rows -= c.n; continue; }
      for (let i = 0; i < n; i++) c.el.firstElementChild.remove();
      c.n -= n; this.rows -= n; this.setChunkSize(c); n = 0;
    }
  }

  removeBottom(n) {
    while (n > 0 && this.chunks.length) {
      const c = this.chunks[this.chunks.length - 1];
      if (c.n <= n) { c.el.remove(); this.chunks.pop(); n -= c.n; this.rows -= c.n; continue; }
      for (let i = 0; i < n; i++) c.el.lastElementChild.remove();
      c.n -= n; this.rows -= n; this.setChunkSize(c); n = 0;
    }
  }

  // ---------------------------------------------------------------- cells -> HTML

  colour(mode, value) {
    // mode: 0 default, 1 palette, 2 rgb
    if (mode === 0) return null;
    if (mode === 1) return this.palette[value] || null;
    return `#${value.toString(16).padStart(6, '0')}`;
  }

  html(from, to) {
    const buf = this.term.buffer.normal;
    const out = new Array(to - from);
    for (let y = from; y < to; y++) {
      const line = buf.getLine(y);
      out[y - from] = line ? this.lineHTML(line, buf.getLine(y + 1)) : '<div class="hr"></div>';
    }
    return out;
  }

  // `next` is the buffer line after this one. A row that a soft wrap continues keeps its
  // trailing blanks (they are part of the logical line), and a row that continues the one
  // before is marked "w", so copying can join them back into one line.
  lineHTML(line, next) {
    const cols = line.length;
    const open = line.isWrapped ? '<div class="hr w">' : '<div class="hr">';
    let cell = this.cell;
    // Find the last cell worth drawing (text or a background colour).
    let last = -1;
    if (next?.isWrapped) last = cols - 1;
    else for (let x = cols - 1; x >= 0; x--) {
      cell = line.getCell(x, cell);
      if ((cell.getChars() && cell.getChars() !== ' ') || !cell.isBgDefault() || cell.isInverse()) { last = x; break; }
    }
    this.cell = cell;
    if (last < 0) return open + '</div>';
    let s = open;
    let runKey = null, runStyle = '', runText = '', runLink = 0;
    const flush = () => {
      if (!runText) return;
      // A link behind words carries only xterm's number for it, never the address itself.
      const attr = runLink ? ` data-u="${runLink}"` : '';
      s += runStyle || attr ? `<span${attr}${runStyle ? ` style="${runStyle}"` : ''}>${esc(runText)}</span>` : esc(runText);
      runText = '';
    };
    for (let x = 0; x <= last; x++) {
      cell = line.getCell(x, cell);
      const w = cell.getWidth();
      if (w === 0) continue; // second half of a wide character
      let chars = cell.getChars() || ' ';
      const fm = cell.isFgDefault() ? 0 : cell.isFgPalette() ? 1 : 2;
      const bm = cell.isBgDefault() ? 0 : cell.isBgPalette() ? 1 : 2;
      const fv = cell.getFgColor(), bv = cell.getBgColor();
      const inv = cell.isInverse(), bold = cell.isBold(), dim = cell.isDim(), ital = cell.isItalic();
      const und = cell.isUnderline(), strike = cell.isStrikethrough(), invis = cell.isInvisible();
      // An icon (private use area: Nerd Font glyphs) gets a cell of its own, as a wide
      // character gets two, so a font whose advance is not quite the cell's never shifts the
      // text after it.
      // Box drawing and blocks go in runs of their own, stretched to the row's height so
      // lines join the rows above and below (--bsy), as the canvas draws them.
      const fill = CELL_FILLING.test(chars);
      const own = w === 2 || PRIVATE_USE.test(chars);
      const link = this.linkId(cell);
      const key = `${fm}${fv}|${bm}${bv}|${inv}${bold}${dim}${ital}${und}${strike}${invis}|${w}|${fill}|${link}`;
      if (key !== runKey || own) {
        flush();
        runKey = key;
        runLink = link;
        let fg = this.colour(fm, fv), bg = this.colour(bm, bv);
        if (inv) { const f = fg || this.fg, b = bg || this.bg; fg = b; bg = f; }
        let st = '';
        if (fg) st += `color:${fg};`;
        if (bg) st += `background:${bg};`;
        if (bold) st += 'font-weight:var(--term-bold,700);';
        if (dim) st += 'opacity:.5;';
        if (ital) st += 'font-style:italic;';
        if (und || strike) st += `text-decoration:${und ? 'underline ' : ''}${strike ? 'line-through' : ''};`;
        if (invis) st += 'color:transparent;';
        if (w === 2) st += 'display:inline-block;width:calc(var(--cw) * 2);letter-spacing:0;';
        else if (own) st += 'display:inline-block;width:var(--cw);letter-spacing:0;';
        if (fill && !own) st += 'display:inline-block;transform:scaleY(var(--bsy,1));';
        runStyle = st;
      }
      runText += chars;
      if (own) { flush(); runKey = null; }
    }
    flush();
    return s + '</div>';
  }

  // ---------------------------------------------------------------- links

  // The link id of a cell worth marking in a row: one whose address can do something (a web
  // page, or a file on this machine), remembered in this.links. 0 for none.
  linkId(cell) {
    const id = cellLinkId(cell);
    if (!id) return 0;
    let uri = this.links.get(id);
    if (uri === undefined) {
      const u = linkUri(this.term, id);
      uri = u && classifyLink(u) ? u : null;
      this.links.set(id, uri);
      if (this.links.size > 4000) for (const k of [...this.links.keys()].slice(0, 2000)) this.links.delete(k);
    }
    return uri ? id : 0;
  }

  // The link behind words under x in a row (scrollback or live screen): { id, uri, words,
  // parts } (see occurrence), or null.
  namedAt(rowEl, x) {
    const cw = parseFloat(getComputedStyle(rowEl).getPropertyValue('--cw')) || 8;
    const runs = rowRuns(rowEl);
    const i = indexAtColumn(runs, Math.floor(x / cw));
    if (i < 0) return null;
    let at = 0, node = null;
    for (const r of runs) { if (i < at + r.text.length) { node = r.node; break; } at += r.text.length; }
    return node?.nodeType === 1 && node.dataset.u ? this.namedSpan(node) : null;
  }

  // { id, uri, words, parts } for the showing of a link a span is part of, or null.
  namedSpan(span) {
    const id = +span?.dataset?.u || 0;
    const uri = id ? this.links.get(id) || linkUri(this.term, id) : null;
    return uri ? { id, uri, ...History.occurrence(span) } : null;
  }

  // The words of one showing of a link, from one of its spans (xterm gives a repeat of the
  // same id and address the same number, so the id alone would join every repeat): the
  // spans with its id next to each other in the row, carried onto the row before or after
  // only where they reach that edge of a soft wrap. { words, parts }: parts are each row's
  // piece and each span (one look) on its own.
  static occurrence(span) {
    const id = span.dataset.u;
    const same = (n) => n?.nodeType === 1 && n.dataset?.u === id;
    const prevRow = prevHistoryRow;
    const nextRow = nextHistoryRow;
    const nodes = (r) => [...r.childNodes].filter((n) => n.textContent);
    const looks = [];
    const piece = (list) => { for (const n of list) looks.push(n.textContent); return list.map((n) => n.textContent).join(''); };
    let row = span.closest('.hr');
    let ns = nodes(row);
    let a = ns.indexOf(span), b = a;
    while (a > 0 && same(ns[a - 1])) a--;
    while (b < ns.length - 1 && same(ns[b + 1])) b++;
    const parts = [piece(ns.slice(a, b + 1))];
    // Back over soft wraps while the run starts the row.
    for (let r = row, k = 0, first = a; k < 50 && first === 0 && r.classList.contains('w'); k++) {
      const p = prevRow(r);
      if (!p) break;
      const pn = nodes(p);
      let x = pn.length - 1;
      if (!same(pn[x])) break;
      while (x > 0 && same(pn[x - 1])) x--;
      parts.unshift(piece(pn.slice(x)));
      r = p; first = x;
    }
    // On over soft wraps while it ends the row.
    for (let r = row, k = 0, last = b, rn = ns; k < 50 && last === rn.length - 1; k++) {
      const q = nextRow(r);
      if (!q || !q.classList.contains('w')) break;
      const qn = nodes(q);
      if (!same(qn[0])) break;
      let x = 0;
      while (x < qn.length - 1 && same(qn[x + 1])) x++;
      parts.push(piece(qn.slice(0, x + 1)));
      r = q; last = x; rn = qn;
    }
    return { words: parts.join(''), parts: [...new Set([...parts, ...looks])] };
  }

  // Underline every part of link `id` in the scrollback (0: none).
  markLink(id) {
    if (id === this.marked) return;
    for (const n of this.el.querySelectorAll('.ol-on')) n.classList.remove('ol-on');
    this.marked = id;
    if (id) for (const n of this.el.querySelectorAll(`[data-u="${id}"]`)) n.classList.add('ol-on');
  }

  // The row's text and the index in it of the character under x (px from the row's left),
  // counted in cells: wide and astral characters before it don't shift it.
  static textAt(rowEl, x) {
    const cw = parseFloat(getComputedStyle(rowEl).getPropertyValue('--cw')) || 8;
    const runs = rowRuns(rowEl);
    return { text: runs.map((r) => r.text).join(''), i: indexAtColumn(runs, Math.floor(x / cw)) };
  }

  // Resolve a plain URL or file path under `x` (px from `rowEl`'s left) in scrollback,
  // joining both soft-wrapped (`.hr.w`) and hard-wrapped rows.
  resolveLink(rowEl, x, { pathKnown = () => undefined, anyPath = false } = {}) {
    if (!rowEl) return null;
    const cw = parseFloat(getComputedStyle(rowEl).getPropertyValue('--cw')) || this.cw || 8;
    const col = Math.floor(x / cw);
    if (col < 0) return null;
    const cols = this.cols || this.term.cols || 80;
    const rowEls = new Map([[0, rowEl]]);
    let cur = rowEl;
    for (let i = -1; i >= -20; i--) {
      cur = prevHistoryRow(cur);
      if (!cur) break;
      rowEls.set(i, cur);
    }
    cur = rowEl;
    for (let i = 1; i <= 20; i++) {
      cur = nextHistoryRow(cur);
      if (!cur) break;
      rowEls.set(i, cur);
    }
    const getRow = (y) => {
      const el = rowEls.get(y);
      if (!el) return null;
      return { row: y, cells: domRowCells(el, y), isWrapped: el.classList.contains('w'), cols };
    };
    const { url, joinedPath, singlePath } = findWrappedLinks(getRow, 0, col);
    if (url) return { ...url, rowEls, cw };
    const jKnown = joinedPath ? pathKnown(joinedPath.path) : null;
    const sKnown = singlePath ? pathKnown(singlePath.path) : null;
    if (jKnown) return { ...joinedPath, rowEls, cw };
    if (sKnown) return { ...singlePath, rowEls, cw };
    if (!anyPath) return null;
    if (joinedPath && jKnown === undefined) {
      const fallback = singlePath && singlePath.path !== joinedPath.path && sKnown !== null ? singlePath : null;
      return fallback ? { ...joinedPath, fallback, rowEls, cw } : { ...joinedPath, rowEls, cw };
    }
    return singlePath && sKnown === undefined ? { ...singlePath, rowEls, cw } : null;
  }

  // Underline every wrapped segment of a hovered URL/path in the scrollback (null clears).
  setHover(link) {
    const key = link
      ? `${link.url || link.path}:${link.segments.map((s) => `${s.row}:${s.x0}-${s.x1}`).join(',')}`
      : '';
    if (key === this.hoverKey) return;
    this.hoverKey = key;
    this.el.classList.toggle('on-link', !!link);
    this.ul.textContent = '';
    if (!link) return;
    const base = this.el.getBoundingClientRect();
    const cw = link.cw || this.cw || 8;
    for (const { row, x0, x1 } of link.segments) {
      const rEl = link.rowEls?.get(row);
      if (!rEl) continue;
      const rr = rEl.getBoundingClientRect();
      const u = document.createElement('div');
      u.style.cssText = `left:${rr.left - base.left + x0 * cw}px;width:${(x1 - x0) * cw}px;top:${rr.bottom - base.top - 1}px`;
      this.ul.append(u);
    }
  }

  // The URL in a history row under x, or null (for link taps).
  static linkAt(rowEl, x, cols = 80) {
    const cw = parseFloat(getComputedStyle(rowEl).getPropertyValue('--cw')) || 8;
    const col = Math.floor(x / cw);
    if (col < 0) return null;
    const rowEls = new Map([[0, rowEl]]);
    let cur = rowEl;
    for (let i = -1; i >= -20; i--) { cur = prevHistoryRow(cur); if (!cur) break; rowEls.set(i, cur); }
    cur = rowEl;
    for (let i = 1; i <= 20; i++) { cur = nextHistoryRow(cur); if (!cur) break; rowEls.set(i, cur); }
    const { url } = findWrappedLinks((y) => {
      const el = rowEls.get(y);
      return el ? { row: y, cells: domRowCells(el, y), isWrapped: el.classList.contains('w'), cols } : null;
    }, 0, col);
    return url ? url.url : null;
  }

  // A file path candidate in a history row under x: { path, line, col } or null.
  static pathAt(rowEl, x, cols = 80) {
    const cw = parseFloat(getComputedStyle(rowEl).getPropertyValue('--cw')) || 8;
    const col = Math.floor(x / cw);
    if (col < 0) return null;
    const rowEls = new Map([[0, rowEl]]);
    let cur = rowEl;
    for (let i = -1; i >= -20; i--) { cur = prevHistoryRow(cur); if (!cur) break; rowEls.set(i, cur); }
    cur = rowEl;
    for (let i = 1; i <= 20; i++) { cur = nextHistoryRow(cur); if (!cur) break; rowEls.set(i, cur); }
    const { joinedPath, singlePath } = findWrappedLinks((y) => {
      const el = rowEls.get(y);
      return el ? { row: y, cells: domRowCells(el, y), isWrapped: el.classList.contains('w'), cols } : null;
    }, 0, col);
    if (!joinedPath) return singlePath;
    const fallback = singlePath && singlePath.path !== joinedPath.path ? singlePath : null;
    return fallback ? { ...joinedPath, fallback } : joinedPath;
  }
}
