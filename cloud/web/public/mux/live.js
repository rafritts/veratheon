// Selectable live screen.
//
// xterm draws the live screen on a canvas, which the platform cannot select. This layer
// lies exactly over it: one transparent DOM row per screen row, in the same cell geometry
// as the scrollback rows (history.js), so long-press on a phone and drag on a desktop
// select the live screen the same way they select the scrollback, with native handles and
// the native Copy menu, and a selection can run from one into the other.
//
// While the page has a selection that touches the layer, the layer stops following the
// screen, so the selection is not pulled out from under the user; it catches up when the
// selection goes away.
//
// The layer takes the mouse from xterm, so it also does what xterm's link addon did there:
// a pointer and an underline over a URL (a soft-wrapped one included), and the URL for a click.
// File paths get the same treatment once the files panel knows they exist (`pathKnown`); a
// tap on one that hasn't been checked yet is still reported, so it can be checked then.
// A link behind words (OSC 8, links.js) comes first: read from the cell's link id, and
// underlined on every screen row that shows the same link.

import { pathAt } from './paths.js';
import { cellLinkId, linkUri, classifyLink } from './links.js';
import { URL_RE, cellSize, applyCellMetrics } from './term-util.js';

const ROW_RE = /^<div class="(hr[^"]*)">([\s\S]*)<\/div>$/;

// Rows of selected terminal text -> the text to copy. A row marked `cont` continues the row
// before it (a soft wrap), so it joins that line instead of starting a new one. Trailing
// blanks, which pad rows out to the terminal's width, are dropped from each line.
export function joinRows(rows) {
  const lines = [];
  for (const { text, cont } of rows) {
    if (cont && lines.length) lines[lines.length - 1] += text;
    else lines.push(text);
  }
  return lines.map((l) => l.replace(/[ \t ]+$/, '')).join('\n');
}

// The URL in a logical line covering cell (row, col). `cells` lists the line's characters in
// order as { ch, row, col, w }; rows may be negative (lines above the screen).
export function urlAt(cells, row, col) {
  let s = '';
  const at = []; // UTF-16 index -> cell
  for (const c of cells) { for (let i = 0; i < c.ch.length; i++) at.push(c); s += c.ch; }
  for (const m of s.matchAll(URL_RE)) {
    const span = at.slice(m.index, m.index + m[0].length);
    if (!span.some((c) => c.row === row && col >= c.col && col < c.col + c.w)) continue;
    const segs = new Map(); // row -> [x0, x1)
    for (const c of span) {
      const g = segs.get(c.row);
      if (!g) segs.set(c.row, [c.col, c.col + c.w]);
      else { g[0] = Math.min(g[0], c.col); g[1] = Math.max(g[1], c.col + c.w); }
    }
    return { url: m[0], segments: [...segs].map(([r, [x0, x1]]) => ({ row: r, x0, x1 })) };
  }
  return null;
}

export class LiveText {
  constructor({ term, history, el, pathKnown, onHover }) {
    this.term = term;
    this.onHover = onHover || (() => {}); // the link under the pointer changed (or null)
    this.pathKnown = pathKnown || (() => undefined);
    this.history = history; // for lineHTML (same colours and cell layout as the scrollback)
    this.el = el;
    this.rows = [];
    this.dirty = new Set();
    this.all = true;
    this.frozen = false;
    this._raf = 0;
    this.key = '';
    this.cw = 0;
    this.ch = 0;
    this.hoverPoint = null;
    this.hoverKey = '';
    this.ul = document.createElement('div');
    this.ul.className = 'link-hover';
    el.append(this.ul);

    term.onRender(({ start, end }) => { for (let y = start; y <= end; y++) this.dirty.add(y); this.schedule(); });
    term.onResize(() => { this.all = true; this.schedule(); });
    term.buffer.onBufferChange(() => { this.all = true; this.schedule(); });
    document.addEventListener('selectionchange', () => {
      const sel = document.getSelection();
      const frozen = !!sel && !sel.isCollapsed && sel.rangeCount > 0 && sel.getRangeAt(0).intersectsNode(this.el);
      if (frozen === this.frozen) return;
      this.frozen = frozen;
      if (!frozen) { this.all = true; this.schedule(); }
    });
    if (term.element) new ResizeObserver(() => { this.all = true; this.schedule(); }).observe(term.element);

    // Desktop: pointer and underline over links, as xterm's link addon draws them.
    let hoverRaf = 0;
    el.addEventListener('mousemove', (e) => {
      if (e.buttons) { this.setHover(null); return; } // selecting, not pointing
      this.hoverPoint = [e.clientX, e.clientY];
      if (!hoverRaf) hoverRaf = requestAnimationFrame(() => { hoverRaf = 0; this.updateHover(); });
    });
    el.addEventListener('mouseleave', () => { this.hoverPoint = null; this.setHover(null); });
  }

  schedule() {
    if (this._raf) return;
    this._raf = requestAnimationFrame(() => { this._raf = 0; this.sync(); });
  }

  // Cell geometry, matching xterm's: one row per cell height, one cell per character.
  measure() {
    const t = this.term;
    const cell = cellSize(t);
    const screen = t.element?.querySelector('.xterm-screen');
    if (!cell?.width || !cell?.height || !screen) return false;
    const o = t.options;
    const key = `${cell.width}x${cell.height}|${o.fontSize}|${o.fontFamily}|${t.cols}x${t.rows}|${screen.offsetLeft},${screen.offsetTop},${t.element.offsetLeft},${t.element.offsetTop}`;
    if (key === this.key) return true;
    this.key = key;
    const s = this.el.style;
    this.cw = cell.width;
    this.ch = applyCellMetrics(this.el, t, cell.width, cell.height);
    s.left = `${t.element.offsetLeft + screen.offsetLeft}px`;
    s.top = `${t.element.offsetTop + screen.offsetTop}px`;
    s.width = `${t.cols * cell.width}px`;
    s.height = `${t.rows * cell.height}px`;
    this.all = true;
    return true;
  }

  sync() {
    if (this.frozen) return;
    if (!this.measure()) return;
    const t = this.term;
    const n = t.rows;
    while (this.rows.length < n) {
      const r = document.createElement('div');
      r.className = 'hr';
      this.el.append(r);
      this.rows.push(r);
    }
    while (this.rows.length > n) this.rows.pop().remove();
    const buf = t.buffer.active;
    const update = (y) => {
      const row = this.rows[y];
      if (!row) return;
      const line = buf.getLine(buf.viewportY + y);
      const m = line ? ROW_RE.exec(this.history.lineHTML(line, buf.getLine(buf.viewportY + y + 1))) : null;
      const cls = m ? m[1] : 'hr', inner = m ? m[2] : '';
      if (row.className !== cls) row.className = cls;
      if (row._html !== inner) { row._html = inner; row.innerHTML = inner; }
    };
    if (this.all) for (let y = 0; y < n; y++) update(y);
    else {
      // A row's last blanks depend on whether the next row continues it.
      const ys = new Set();
      for (const y of this.dirty) { ys.add(y); if (y > 0) ys.add(y - 1); }
      for (const y of ys) if (y < n) update(y);
    }
    this.all = false;
    this.dirty.clear();
    if (this.hoverPoint) this.updateHover();
  }

  // Screen cell under a client point, or null.
  cellAt(clientX, clientY) {
    if (!this.cw || !this.ch) return null;
    const r = this.el.getBoundingClientRect();
    const col = Math.floor((clientX - r.left) / this.cw);
    const row = Math.floor((clientY - r.top) / this.ch);
    if (col < 0 || row < 0 || col >= this.term.cols || row >= this.term.rows) return null;
    return { row, col };
  }

  // The link under a screen cell, read from xterm's buffer (soft-wrapped URLs included):
  // { url, segments } or { path, line, col, segments }. Paths count only when known to exist,
  // unless `anyPath` (a tap: unknown paths are checked then).
  linkAt(row, col, { anyPath = false } = {}) {
    const buf = this.term.buffer.active;
    const base = buf.viewportY;
    const line = (y) => buf.getLine(base + y);
    if (!line(row)) return null;
    const named = this.namedAt(row, col);
    if (named !== undefined) return named;
    let top = row, bottom = row;
    while (row - top < 20 && base + top > 0 && line(top)?.isWrapped) top--;
    while (bottom - row < 20 && line(bottom + 1)?.isWrapped) bottom++;
    const cells = [];
    let cell;
    for (let y = top; y <= bottom; y++) {
      const l = line(y);
      for (let x = 0; x < l.length; x++) {
        cell = l.getCell(x, cell);
        const w = cell.getWidth();
        if (w === 0) continue;
        cells.push({ ch: cell.getChars() || ' ', row: y, col: x, w });
      }
    }
    const url = urlAt(cells, row, col);
    if (url) return url;
    const p = pathAt(cells, row, col);
    if (!p) return null;
    const known = this.pathKnown(p.path);
    return known || (anyPath && known === undefined) ? p : null;
  }

  // The link behind words at a cell: { url, named: true, id, words, segments }, null for one
  // whose address may do nothing, undefined when the cell has none.
  namedAt(row, col) {
    const l = this.term.buffer.active.getLine(this.term.buffer.active.viewportY + row);
    const id = cellLinkId(l?.getCell(col));
    if (!id) return undefined;
    const uri = linkUri(this.term, id);
    if (!uri || !classifyLink(uri)) return null;
    return { url: uri, named: true, id, ...this.linkCells(id), ...this.occurrenceAt(row, col) };
  }

  // The words of the one showing of a link that covers a cell (xterm gives a repeat of the
  // same id and address the same number): the run of cells with its id around the cell,
  // carried onto the row before or after only where the run reaches that edge of a soft
  // wrap. { words, parts }: parts are the run's pieces, one per row. `row` may lie above the
  // screen (negative), in xterm's scrollback.
  occurrenceAt(row, col) {
    const buf = this.term.buffer.active;
    const at = (y) => buf.getLine(buf.viewportY + y);
    let cell;
    const idAt = (l, x) => { cell = l.getCell(x, cell); return cellLinkId(cell); };
    const l0 = at(row);
    const id = l0 ? idAt(l0, col) : 0;
    if (!id) return { words: '', parts: [] };
    // A row's piece of the run; its runs of one look (colour, weight) are pieces too.
    const looks = [];
    const rowText = (l, a, b) => {
      let t = '', run = '', key = null;
      for (let x = a; x < b; x++) {
        cell = l.getCell(x, cell);
        if (!cell.getWidth()) continue;
        const k = `${cell.isFgDefault()}${cell.getFgColor()}|${cell.isBgDefault()}${cell.getBgColor()}|${cell.isBold()}${cell.isDim()}${cell.isInverse()}${cell.isInvisible()}`;
        if (k !== key && run) { looks.push(run); run = ''; }
        key = k;
        const c = cell.getChars() || ' ';
        t += c; run += c;
      }
      if (run) looks.push(run);
      return t;
    };
    // Left edge of the run in this row, then back over wraps while it starts at column 0.
    let a = col, b = col + 1;
    while (a > 0 && idAt(l0, a - 1) === id) a--;
    while (b < l0.length && idAt(l0, b) === id) b++;
    const parts = [rowText(l0, a, b)];
    let y = row, start = a;
    for (let n = 0; n < 50 && start === 0 && at(y)?.isWrapped; n++) {
      const p = at(--y);
      if (!p || idAt(p, p.length - 1) !== id) break;
      let x = p.length - 1;
      while (x > 0 && idAt(p, x - 1) === id) x--;
      parts.unshift(rowText(p, x, p.length));
      start = x;
    }
    y = row;
    let end = b;
    for (let n = 0; n < 50 && end === at(y).length && at(y + 1)?.isWrapped; n++) {
      const q = at(++y);
      if (idAt(q, 0) !== id) break;
      let x = 1;
      while (x < q.length && idAt(q, x) === id) x++;
      parts.push(rowText(q, 0, x));
      end = x;
    }
    return { words: parts.join(''), parts: [...new Set([...parts, ...looks])] };
  }

  // Where link `id` shows on the screen: its words in order and one segment per run of cells.
  linkCells(id) {
    const buf = this.term.buffer.active;
    const segments = [];
    let words = '', cell;
    for (let y = 0; y < this.term.rows; y++) {
      const l = buf.getLine(buf.viewportY + y);
      if (!l) continue;
      let seg = null;
      for (let x = 0; x < l.length; x++) {
        cell = l.getCell(x, cell);
        const w = cell.getWidth();
        if (w === 0) continue;
        if (cellLinkId(cell) === id) {
          words += cell.getChars() || ' ';
          if (seg) seg.x1 = x + w;
          else { seg = { row: y, x0: x, x1: x + w }; segments.push(seg); }
        } else seg = null;
      }
    }
    return { words, segments };
  }

  linkAtPoint(clientX, clientY, opts) {
    const c = this.cellAt(clientX, clientY);
    return c ? this.linkAt(c.row, c.col, opts) : null;
  }

  updateHover() {
    if (!this.hoverPoint) return;
    this.setHover(this.linkAtPoint(...this.hoverPoint));
  }

  setHover(link) {
    const key = link ? JSON.stringify(link.segments) : '';
    if (key === this.hoverKey) return;
    this.hoverKey = key;
    this.onHover(link);
    this.el.classList.toggle('on-link', !!link);
    this.ul.textContent = '';
    if (!link) return;
    for (const { row, x0, x1 } of link.segments) {
      if (row < 0 || row >= this.term.rows) continue;
      const u = document.createElement('div');
      u.style.cssText = `left:${x0 * this.cw}px;width:${(x1 - x0) * this.cw}px;top:${(row + 1) * this.ch - 1}px`;
      this.ul.append(u);
    }
  }
}
