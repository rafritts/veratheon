// Wrapped URL and file path detection across soft-wrapped AND hard-wrapped terminal rows.
// Pure: runs in the browser and under Node.
//
// Terminals break long URLs and file paths across rows in two ways:
//   1. Soft wraps (`isWrapped` / `.hr.w`), where the terminal emulator itself wrapped at `cols`.
//   2. Hard wraps (`isWrapped === false`), where a TUI (Ink / Claude Code / Antigravity CLI /
//      box layouts) or a tmux `capture-pane` reseed broke a long URL/path with an explicit
//      newline or cursor positioning.
//
// Both live.js (xterm buffer), history.js (scrollback DOM rows), and files.js (on-screen path
// pre-checker) share these rules so hovering, clicking, and Ctrl+clicking work consistently on
// any part of a wrapped URL or file path.

import { findPaths, pathAt } from './paths.js';
import { URL_RE } from './term-util.js';

const BOX_VERT = /^[│┃║▏▎▍▌▋▊▉▕]$/;
const PREV_BAD_END = /[\s,;)\]}>"'`!]/;
const NEXT_BAD_START = /^[\s<>"'`(\[{]/;
const BULLET_PREFIX = /^(?:[•◦▪▸▹‣⁃]|[-*+]|\d+[.)])\s+/;
const NEW_ITEM_START = /^(?:[a-z][a-z0-9+.-]*:\/\/|~\/|\.{1,2}\/|[•◦▪▸▹‣⁃]|[-*+]\s|\d+[.)]\s)/i;
const TRAIL_URL_PUNCT = /[.,;:!?]+$/;
const LOOKS_LINKISH = /^(?:https?:\/\/|~\/|\.{0,2}\/)/i;

// Build a cell list from a plain string on row `row` (helper for tests & simple callers).
export function cellsFromString(str, row = 0) {
  const cells = [];
  let col = 0;
  for (const ch of str) {
    cells.push({ ch, row, col, w: 1 });
    col++;
  }
  return cells;
}

// Compute inner content bounds (stripping outer spaces and matching vertical box borders)
// and single-token wrap metadata for one terminal row.
export function rowMetrics(cells, cols) {
  let n = cells.length;
  let a = 0;
  while (a < n && !cells[a].ch.trim()) a++;
  let b = n;
  while (b > a && !cells[b - 1].ch.trim()) b--;
  if (a >= b) {
    return {
      cells, cols, innerStart: -1, innerEnd: 0, startCol: -1, endCol: 0,
      boxLeftCol: -1, boxRightCol: -1, content: '', tokenStartCol: -1,
      token: '', singleToken: false,
    };
  }
  let boxLeftCol = -1;
  let boxRightCol = -1;
  if (BOX_VERT.test(cells[a].ch)) {
    boxLeftCol = cells[a].col;
    a++;
    while (a < b && !cells[a].ch.trim()) a++;
  }
  if (b > a && BOX_VERT.test(cells[b - 1].ch)) {
    boxRightCol = cells[b - 1].col;
    b--;
    while (b > a && !cells[b - 1].ch.trim()) b--;
  }
  if (a >= b) {
    return {
      cells, cols, innerStart: -1, innerEnd: 0, startCol: -1, endCol: 0,
      boxLeftCol, boxRightCol, content: '', tokenStartCol: -1,
      token: '', singleToken: false,
    };
  }
  let content = '';
  for (let i = a; i < b; i++) content += cells[i].ch;
  const startCol = cells[a].col;
  const endCol = cells[b - 1].col + cells[b - 1].w;

  // Check if the row (after an optional bullet prefix like "• " or "- ") is one unbroken token,
  // and record its trailing non-whitespace token (for "See https://..." wrapped mid-URL).
  const bm = BULLET_PREFIX.exec(content);
  const body = bm ? content.slice(bm[0].length) : content;
  const singleToken = body.length > 0 && !/\s/.test(body);
  const lastWs = content.search(/\s\S*$/);
  const tailToken = lastWs >= 0 ? content.slice(lastWs + 1) : content;
  let tokenStartCol = startCol;
  if (bm) {
    let seen = 0;
    for (let i = a; i < b; i++) {
      if (seen >= bm[0].length) { tokenStartCol = cells[i].col; break; }
      seen += cells[i].ch.length;
    }
  }
  return {
    cells, cols, innerStart: a, innerEnd: b, startCol, endCol,
    boxLeftCol, boxRightCol, content, tokenStartCol, token: body, tailToken, singleToken,
  };
}

// Whether a non-soft-wrapped row `prev` appears to hard-wrap a URL or file path onto `next`.
// `alreadyContinued` is true when `prev` is itself a continuation of an earlier wrapped row.
export function hardWrapContinues(prev, next, cols, { localMax = 0, alreadyContinued = false } = {}) {
  if (prev.innerStart < 0 || next.innerStart < 0) return false;
  if (prev.boxLeftCol !== next.boxLeftCol || prev.boxRightCol !== next.boxRightCol) return false;

  const prevLast = prev.content[prev.content.length - 1];
  if (!prevLast || PREV_BAD_END.test(prevLast)) return false;
  if (NEXT_BAD_START.test(next.content)) return false;
  if (NEW_ITEM_START.test(next.content)) return false;

  const leftEdge = prev.boxLeftCol >= 0 ? prev.boxLeftCol + 1 : 0;
  const rightEdge = prev.boxRightCol >= 0 ? prev.boxRightCol : cols;
  const innerWidth = Math.max(1, rightEdge - leftEdge);
  const prevLen = prev.endCol - leftEdge;

  // Rule A: full-width terminal/box hard wrap (e.g., tmux reseed, capture-pane, raw stdout).
  const fullEdgeTol = prev.boxRightCol >= 0 ? 2 : 1;
  const atFullEdge = prev.endCol >= rightEdge - fullEdgeTol;
  const atLeftEdge = next.startCol <= (prev.boxLeftCol >= 0 ? leftEdge + 1 : 0);
  if (atFullEdge && (prev.singleToken ? next.startCol <= Math.max(prev.tokenStartCol + 2, leftEdge + 4) : atLeftEdge)) {
    return true;
  }

  // Rule B: TUI word-wrap (Ink / Claude Code / Antigravity CLI) at an inner margin (e.g., 96 cols
  // in a 100-col pane or 80 cols on an ultrawide screen). Matches when the row is a single unbroken
  // URL/path token, or ends with a long URL/path token that fills at least half the line.
  const nearRight = prev.endCol >= rightEdge - 8;
  const nearLocal = localMax > 0 && prev.endCol >= localMax - 3;
  if (!nearRight && !nearLocal) return false;
  if (next.startCol > Math.max(prev.tokenStartCol + 2, leftEdge + 4)) return false;

  if (prev.singleToken) {
    const looksLink = alreadyContinued || LOOKS_LINKISH.test(prev.token) || prev.token.includes('/');
    if (!looksLink) return false;
    const minWrapLen = Math.min(Math.max(16, innerWidth - 8), 40);
    return prevLen >= minWrapLen;
  }

  // Row has a short prefix before a long URL/path ("Open https://..." or "Saved ~/...").
  const tail = prev.tailToken;
  const tailLooksLink = LOOKS_LINKISH.test(tail) || tail.includes('/');
  const minTail = Math.min(Math.max(20, Math.floor(innerWidth * 0.5)), 45);
  return tailLooksLink && tail.length >= minTail && prev.endCol >= rightEdge - 6;
}

// The URL in a joined cell array covering (row, col), trimming sentence-ending punctuation.
export function urlAt(cells, row, col) {
  let s = '';
  const at = [];
  for (const c of cells) { for (let i = 0; i < c.ch.length; i++) at.push(c); s += c.ch; }
  for (const m of s.matchAll(URL_RE)) {
    let raw = m[0];
    raw = raw.replace(TRAIL_URL_PUNCT, '');
    if (!raw) continue;
    const span = at.slice(m.index, m.index + raw.length);
    if (!span.some((c) => c.row === row && col >= c.col && col < c.col + c.w)) continue;
    const segs = new Map();
    for (const c of span) {
      const g = segs.get(c.row);
      if (!g) segs.set(c.row, [c.col, c.col + c.w]);
      else { g[0] = Math.min(g[0], c.col); g[1] = Math.max(g[1], c.col + c.w); }
    }
    return { url: raw, segments: [...segs].map(([r, [x0, x1]]) => ({ row: r, x0, x1 })) };
  }
  return null;
}

// Concatenate soft-wrapped cells verbatim, or hard-wrapped cells trimmed to their inner bounds.
function joinCells(entries) {
  const out = [];
  for (let i = 0; i < entries.length; i++) {
    const e = entries[i];
    if (e.mode === 'soft') {
      for (const c of e.raw.cells) out.push(c);
      continue;
    }
    const start = e.mode === 'hard-cont' ? e.m.innerStart : 0;
    const end = e.hasHardNext || e.m.boxRightCol >= 0 ? e.m.innerEnd : e.raw.cells.length;
    for (let j = start; j < end; j++) out.push(e.raw.cells[j]);
  }
  return out;
}

// Resolve a URL or file path at `(targetRow, targetCol)` using a row provider `getRow(y)` that
// returns `{ row, cells, isWrapped, cols }` or null.
// Returns `{ url, joinedPath, singlePath }` (each null if absent).
export function findWrappedLinks(getRow, targetRow, targetCol, { maxSpan = 20 } = {}) {
  const center = getRow(targetRow);
  if (!center) return { url: null, joinedPath: null, singlePath: null };
  const cols = center.cols || center.cells.length;

  // 1. Soft-wrapped logical line around targetRow.
  let sTop = targetRow, sBot = targetRow;
  const cache = new Map([[targetRow, center]]);
  const rowOf = (y) => {
    if (!cache.has(y)) cache.set(y, getRow(y));
    return cache.get(y);
  };
  while (targetRow - sTop < maxSpan && rowOf(sTop)?.isWrapped && rowOf(sTop - 1)) sTop--;
  while (sBot - targetRow < maxSpan && rowOf(sBot + 1)?.isWrapped) sBot++;

  const softCells = [];
  for (let y = sTop; y <= sBot; y++) {
    for (const c of rowOf(y).cells) softCells.push(c);
  }
  const softUrl = urlAt(softCells, targetRow, targetCol);
  const singlePath = softUrl ? null : pathAt(softCells, targetRow, targetCol);

  // 2. Hard-wrapped expansion around targetRow (includes soft wraps too).
  const metrics = new Map();
  const metricOf = (y) => {
    if (!metrics.has(y)) {
      const r = rowOf(y);
      metrics.set(y, r ? rowMetrics(r.cells, r.cols || cols) : null);
    }
    return metrics.get(y);
  };

  let localMax = 0;
  for (let y = targetRow - 8; y <= targetRow + 8; y++) {
    const m = metricOf(y);
    if (m && m.endCol > localMax) localMax = m.endCol;
  }

  // Expand upwards from sTop across hard wraps (and any soft wraps above them).
  let hTop = sTop;
  const hardBreakBefore = new Set(); // rows joined to their previous row via hard wrap
  while (targetRow - hTop < maxSpan) {
    const cur = rowOf(hTop);
    const prev = rowOf(hTop - 1);
    if (!cur || !prev) break;
    if (cur.isWrapped) { hTop--; continue; }
    const pm = metricOf(hTop - 1);
    const cm = metricOf(hTop);
    const prevPrev = rowOf(hTop - 2);
    const already = !!(prev.isWrapped || (prevPrev && hardWrapContinues(metricOf(hTop - 2), pm, prevPrev.cols || cols, { localMax })));
    if (!hardWrapContinues(pm, cm, prev.cols || cols, { localMax, alreadyContinued: already })) break;
    hardBreakBefore.add(hTop);
    hTop--;
  }

  // Expand downwards from sBot across hard wraps (and any soft wraps below them).
  let hBot = sBot;
  while (hBot - targetRow < maxSpan) {
    const cur = rowOf(hBot);
    const next = rowOf(hBot + 1);
    if (!cur || !next) break;
    if (next.isWrapped) { hBot++; continue; }
    const cm = metricOf(hBot);
    const nm = metricOf(hBot + 1);
    const already = cur.isWrapped || hardBreakBefore.has(hBot);
    if (!hardWrapContinues(cm, nm, cur.cols || cols, { localMax, alreadyContinued: already })) break;
    hardBreakBefore.add(hBot + 1);
    hBot++;
  }

  if (hTop === sTop && hBot === sBot) {
    return { url: softUrl, joinedPath: singlePath, singlePath };
  }

  const entries = [];
  for (let y = hTop; y <= hBot; y++) {
    const raw = rowOf(y);
    const m = metricOf(y);
    const isHardCont = hardBreakBefore.has(y);
    const hasHardNext = hardBreakBefore.has(y + 1);
    const mode = isHardCont ? 'hard-cont' : (raw.isWrapped && !hasHardNext ? 'soft' : 'first');
    entries.push({ raw, m, mode, hasHardNext });
  }
  const joinedCells = joinCells(entries);
  const joinedUrl = urlAt(joinedCells, targetRow, targetCol);
  if (joinedUrl) {
    return { url: joinedUrl, joinedPath: null, singlePath: null };
  }
  const joinedPath = pathAt(joinedCells, targetRow, targetCol);
  return { url: softUrl, joinedPath: joinedPath || singlePath, singlePath };
}

// Extract all candidate file paths across an array of visual rows (used by files.js watchTerminal).
// Scans BOTH soft-wrapped logical lines and hard-wrap-joined lines so wrapped TUI paths are
// pre-checked with the server as soon as they appear on screen.
export function scanScreenPaths(rows) {
  if (!rows.length) return [];
  const cols = rows[0].cols || rows[0].cells.length;
  const ms = rows.map((r) => rowMetrics(r.cells, r.cols || cols));
  let localMax = 0;
  for (const m of ms) if (m.endCol > localMax) localMax = m.endCol;

  const found = new Set();
  const addFromText = (t) => { for (const p of findPaths(t)) found.add(p.path); };

  // 1. Soft-wrapped logical lines (preserves exact per-line paths like `find` output).
  let soft = '';
  for (let i = 0; i < rows.length; i++) {
    if (!rows[i].isWrapped && soft) { addFromText(soft); soft = ''; }
    soft += rows[i].text;
  }
  if (soft) addFromText(soft);

  // 2. Hard-wrap-joined groups (discovers TUI/reseed-wrapped paths across lines).
  let cur = '';
  let cont = false;
  for (let i = 0; i < rows.length; i++) {
    if (i === 0) {
      cur = rows[i].text;
      cont = false;
      continue;
    }
    if (rows[i].isWrapped) {
      cur += rows[i].text;
      cont = true;
    } else if (hardWrapContinues(ms[i - 1], ms[i], rows[i - 1].cols || cols, { localMax, alreadyContinued: cont })) {
      cur = cur.replace(/\s*[│┃║▏▎▍▌▋▊▉▕]?\s*$/, '') + ms[i].content;
      cont = true;
    } else {
      if (cont) addFromText(cur);
      cur = rows[i].text;
      cont = false;
    }
  }
  if (cont && cur) addFromText(cur);

  return [...found];
}
