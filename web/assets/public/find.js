// Terminal scrollback + live screen search (Cmd+F on macOS, Ctrl+Shift+F elsewhere).
// Searches both #history (.hchunk > .hr) and #live-text (.hr) without touching xterm's canvas
// or breaking native text selection. Highlights only matches near the viewport so thousands
// of scrollback rows stay instant.

import { icon } from './icon.js';

const DEBOUNCE_MS = 60;
const REFRESH_MS = 280;
const VIEW_PAD = 180;

function textRange(rowEl, start, end) {
  const walker = document.createTreeWalker(rowEl, NodeFilter.SHOW_TEXT);
  let pos = 0;
  let startNode = null, startOff = 0;
  let endNode = null, endOff = 0;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const len = node.nodeValue.length;
    if (!startNode && pos + len > start) {
      startNode = node;
      startOff = start - pos;
    }
    if (pos + len >= end) {
      endNode = node;
      endOff = end - pos;
      break;
    }
    pos += len;
  }
  if (!startNode || !endNode) return null;
  const r = document.createRange();
  r.setStart(startNode, startOff);
  r.setEnd(endNode, endOff);
  return r;
}

export function createTerminalFind({
  termWrap,
  scroller,
  historyEl,
  liveEl,
  scrollback,
  term,
  onClose = () => {},
}) {
  const layer = document.createElement('div');
  layer.id = 'find-layer';
  layer.className = 'find-layer';
  layer.setAttribute('aria-hidden', 'true');
  scroller.append(layer);

  const bar = document.createElement('div');
  bar.id = 'find-bar';
  bar.className = 'find-bar';
  bar.setAttribute('role', 'search');
  bar.setAttribute('aria-label', 'Find in terminal');
  bar.hidden = true;

  const input = document.createElement('input');
  input.type = 'search';
  input.className = 'find-input';
  input.placeholder = 'Find in terminal…';
  input.setAttribute('aria-label', 'Find in terminal');
  input.setAttribute('autocomplete', 'off');
  input.setAttribute('autocorrect', 'off');
  input.setAttribute('autocapitalize', 'off');
  input.spellcheck = false;

  const countEl = document.createElement('span');
  countEl.className = 'find-count';
  countEl.setAttribute('aria-live', 'polite');

  const caseBtn = document.createElement('button');
  caseBtn.type = 'button';
  caseBtn.className = 'find-btn find-case';
  caseBtn.textContent = 'Aa';
  caseBtn.title = 'Match case';
  caseBtn.setAttribute('aria-label', 'Match case');
  caseBtn.setAttribute('aria-pressed', 'false');

  const prevBtn = document.createElement('button');
  prevBtn.type = 'button';
  prevBtn.className = 'find-btn';
  prevBtn.title = 'Previous match (Shift+Enter)';
  prevBtn.setAttribute('aria-label', 'Previous match');
  prevBtn.append(icon('folder-up', { size: 15 }));

  const nextBtn = document.createElement('button');
  nextBtn.type = 'button';
  nextBtn.className = 'find-btn';
  nextBtn.title = 'Next match (Enter)';
  nextBtn.setAttribute('aria-label', 'Next match');
  nextBtn.append(icon('jump-latest', { size: 15 }));

  const closeBtn = document.createElement('button');
  closeBtn.type = 'button';
  closeBtn.className = 'find-btn';
  closeBtn.title = 'Close (Esc)';
  closeBtn.setAttribute('aria-label', 'Close find');
  closeBtn.append(icon('close', { size: 15 }));

  bar.append(input, countEl, caseBtn, prevBtn, nextBtn, closeBtn);
  termWrap.append(bar);

  let opened = false;
  let matchCase = false;
  let matches = [];
  let active = -1;
  let searchTimer = 0;
  let refreshTimer = 0;
  let paintRaf = 0;

  function clearMarks() {
    layer.textContent = '';
  }

  function updateCount() {
    const q = input.value;
    if (!q) {
      countEl.textContent = '';
      countEl.classList.remove('empty');
      prevBtn.disabled = true;
      nextBtn.disabled = true;
      return;
    }
    if (!matches.length) {
      countEl.textContent = '0 / 0';
      countEl.classList.add('empty');
      prevBtn.disabled = true;
      nextBtn.disabled = true;
      return;
    }
    countEl.textContent = `${active + 1} / ${matches.length}`;
    countEl.classList.remove('empty');
    prevBtn.disabled = false;
    nextBtn.disabled = false;
  }

  function collectRows() {
    const rows = [];
    const ch = scrollback.ch || 18;
    if (!scrollback.hidden) {
      const hTop = historyEl.offsetTop;
      for (const child of historyEl.children) {
        if (child.classList.contains('hchunk')) {
          const cTop = hTop + child.offsetTop;
          let idx = 0;
          for (const row of child.children) {
            if (!row.classList.contains('hr')) continue;
            rows.push({ el: row, isLive: false, approxTop: cTop + idx * ch });
            idx++;
          }
        } else if (child.classList.contains('hr')) {
          rows.push({ el: child, isLive: false, approxTop: hTop + child.offsetTop });
        }
      }
    }
    const termEl = liveEl.parentElement;
    const liveTop = (termEl?.offsetTop || 0) + (liveEl.offsetTop || 0);
    let li = 0;
    for (const row of liveEl.children) {
      if (!row.classList.contains('hr')) continue;
      rows.push({ el: row, isLive: true, approxTop: liveTop + li * ch });
      li++;
    }
    return rows;
  }

  function paintVisible() {
    paintRaf = 0;
    clearMarks();
    if (!opened || !matches.length) return;
    const topBound = scroller.scrollTop - VIEW_PAD;
    const botBound = scroller.scrollTop + scroller.clientHeight + VIEW_PAD;
    const scRect = scroller.getBoundingClientRect();
    const ox = scroller.scrollLeft - scRect.left;
    const oy = scroller.scrollTop - scRect.top;
    const frag = document.createDocumentFragment();
    let painted = 0;
    for (let i = 0; i < matches.length && painted < 400; i++) {
      const m = matches[i];
      if (i !== active && (m.approxTop < topBound || m.approxTop > botBound)) continue;
      if (!m.el.isConnected) continue;
      const range = textRange(m.el, m.start, m.end);
      if (!range) continue;
      const rects = range.getClientRects();
      for (const rect of rects) {
        if (rect.width <= 0 || rect.height <= 0) continue;
        const div = document.createElement('div');
        div.className = i === active ? 'find-mark current' : 'find-mark';
        div.style.left = `${rect.left + ox}px`;
        div.style.top = `${rect.top + oy}px`;
        div.style.width = `${rect.width}px`;
        div.style.height = `${rect.height}px`;
        frag.append(div);
        painted++;
      }
    }
    layer.append(frag);
  }

  function schedulePaint() {
    if (!opened || paintRaf) return;
    paintRaf = requestAnimationFrame(paintVisible);
  }

  function scrollToActive() {
    if (active < 0 || active >= matches.length) {
      clearMarks();
      return;
    }
    const m = matches[active];
    if (m.isLive) {
      scrollback.toBottom();
    } else {
      const targetTop = Math.max(0, m.approxTop - scroller.clientHeight * 0.35);
      scroller.scrollTop = targetTop;
      scrollback.setPinned(false);
    }
    // Paint after the browser lays out the newly visible chunk (content-visibility: auto).
    schedulePaint();
    requestAnimationFrame(() => schedulePaint());
  }

  function runSearch({ jump = true, keepIndex = false } = {}) {
    clearTimeout(searchTimer);
    searchTimer = 0;
    const raw = input.value;
    matches = [];
    if (!opened || !raw) {
      active = -1;
      updateCount();
      clearMarks();
      return;
    }
    const needle = matchCase ? raw : raw.toLowerCase();
    const nLen = needle.length;
    for (const row of collectRows()) {
      const text = row.el.textContent || '';
      if (!text) continue;
      const hay = matchCase ? text : text.toLowerCase();
      let from = 0;
      while (from <= hay.length - nLen) {
        const idx = hay.indexOf(needle, from);
        if (idx < 0) break;
        matches.push({ el: row.el, start: idx, end: idx + nLen, isLive: row.isLive, approxTop: row.approxTop });
        from = idx + nLen;
        if (matches.length >= 4000) break;
      }
      if (matches.length >= 4000) break;
    }
    if (!matches.length) {
      active = -1;
    } else if (keepIndex && active >= 0) {
      active = Math.min(active, matches.length - 1);
    } else {
      // Start at the newest match (bottom-most in terminal output).
      active = matches.length - 1;
    }
    updateCount();
    if (jump && active >= 0) scrollToActive();
    else schedulePaint();
  }

  function step(delta) {
    if (!opened) return;
    if (!matches.length) {
      runSearch({ jump: true });
      return;
    }
    active = (active + delta + matches.length) % matches.length;
    updateCount();
    scrollToActive();
  }

  function open(prefill = '') {
    const wasOpen = opened;
    opened = true;
    bar.hidden = false;
    if (prefill && !prefill.includes('\n') && prefill.length <= 160) {
      input.value = prefill;
    }
    input.focus();
    input.select();
    if (!wasOpen || prefill) runSearch({ jump: true });
  }

  function close({ refocus = true } = {}) {
    if (!opened) return;
    opened = false;
    clearTimeout(searchTimer);
    clearTimeout(refreshTimer);
    if (paintRaf) { cancelAnimationFrame(paintRaf); paintRaf = 0; }
    bar.hidden = true;
    matches = [];
    active = -1;
    clearMarks();
    if (refocus) onClose();
  }

  function reset() {
    if (!opened) return;
    matches = [];
    active = -1;
    clearMarks();
    updateCount();
    if (input.value) {
      clearTimeout(refreshTimer);
      refreshTimer = setTimeout(() => runSearch({ jump: false }), 160);
    }
  }

  input.addEventListener('input', () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => runSearch({ jump: true }), DEBOUNCE_MS);
  });
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      close({ refocus: true });
      return;
    }
    if (e.key === 'Enter') {
      e.preventDefault();
      step(e.shiftKey ? -1 : 1);
    }
  });
  caseBtn.addEventListener('click', () => {
    matchCase = !matchCase;
    caseBtn.setAttribute('aria-pressed', String(matchCase));
    caseBtn.classList.toggle('on', matchCase);
    runSearch({ jump: true });
    input.focus();
  });
  prevBtn.addEventListener('click', () => { step(-1); input.focus(); });
  nextBtn.addEventListener('click', () => { step(1); input.focus(); });
  closeBtn.addEventListener('click', () => close({ refocus: true }));

  scroller.addEventListener('scroll', () => {
    if (opened && matches.length) schedulePaint();
  }, { passive: true });
  window.addEventListener('resize', () => {
    if (opened && matches.length) schedulePaint();
  });
  term.onWriteParsed(() => {
    if (!opened || !input.value) return;
    clearTimeout(refreshTimer);
    refreshTimer = setTimeout(() => runSearch({ jump: false, keepIndex: true }), REFRESH_MS);
  });

  return {
    open,
    close,
    reset,
    step,
    isOpen: () => opened,
  };
}
