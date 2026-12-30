// Renders the session's own status line (its expanded status-format) as a one-row strip,
// laid out the way tmux lays it out (a port of tmux's format-draw.c): left, centre, right
// and absolute-centre sections, the window list with its focus kept visible and its
// left/right overflow markers, fill, and the same trimming order when space runs out.
// Handles the #[...] style markup: fg/bg (names, colourN, #rrggbb), the attributes,
// default/none, push-default/pop-default, ignore, align, list, fill and range=window|N
// (tappable to switch window).
//
// layoutStatus() is pure (no DOM) and returns one entry per terminal cell.

import { xterm256, ZERO_WIDTH } from './term-util.js';

const NAMES = ['black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white'];

// tmux's theme colours (themeblack, themegreen, ...: tmux 3.6 and later, and its own default
// status-style) follow the device's theme. The greys are tokens of their own (style.css
// --tmux-*): a terminal's black and white on dark, as tmux draws them there, and on light the
// near-white black and near-black white tmux itself picks, so its default strip stays light
// text on green. The colours are the terminal's.
const THEME_GREYS = Object.assign(Object.create(null), { black: 'var(--tmux-black)', white: 'var(--tmux-white)', lightgrey: 'var(--tmux-lightgrey)', darkgrey: 'var(--tmux-darkgrey)' });
const HEX_COLOUR = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;

function colour(v, theme) {
  if (!v || v === 'default' || v === 'terminal') return null;
  if (v.startsWith('#')) return HEX_COLOUR.test(v) ? v : null;
  const lower = v.toLowerCase();
  if (lower.startsWith('theme') && THEME_GREYS[lower.slice(5)]) return THEME_GREYS[lower.slice(5)];
  let name = lower.replace(/^theme/, '');
  let m = /^colou?r(\d+)$/.exec(name);
  if (m) {
    const n = +m[1];
    if (n < 8) name = NAMES[n];
    else if (n < 16) name = 'bright' + NAMES[n - 8];
    else return xterm256(n);
  }
  m = /^bright(\w+)$/.exec(name);
  if (m && NAMES.includes(m[1])) return theme['bright' + m[1][0].toUpperCase() + m[1].slice(1)];
  if (NAMES.includes(name)) return theme[name];
  return null;
}

// ---------------------------------------------------------------- styles (tmux style.c)

const ATTRS = Object.assign(Object.create(null), {
  bright: 'bold', bold: 'bold', dim: 'dim', italics: 'italics', reverse: 'reverse',
  underscore: 'underscore', 'double-underscore': 'underscore', 'curly-underscore': 'underscore',
  'dotted-underscore': 'underscore', 'dashed-underscore': 'underscore',
  strikethrough: 'strikethrough', overline: 'overline', blink: 'blink', hidden: 'hidden',
});
const ALIGN = Object.assign(Object.create(null), { left: 'left', centre: 'centre', right: 'right', 'absolute-centre': 'abs' });
const LIST_MODES = Object.assign(Object.create(null), { on: 'on', focus: 'focus', 'left-marker': 'left', 'right-marker': 'right' });

const gcOf = (st) => ({ fg: st.fg, bg: st.bg, attrs: st.attrs });

// Applies a style spec to st in place; on an invalid spec st is left as it was (as tmux does).
function parseStyle(st, spec, def) {
  const saved = { ...st, attrs: new Set(st.attrs) };
  const fail = () => { Object.assign(st, saved); return false; };
  for (const tok of spec.split(/[\s,]+/).filter(Boolean)) {
    const t = tok.toLowerCase();
    const eq = t.indexOf('=');
    const k = eq === -1 ? t : t.slice(0, eq);
    const v = eq === -1 ? '' : tok.slice(eq + 1);
    if (t === 'default') Object.assign(st, gcOf(def), { attrs: new Set(def.attrs) });
    else if (t === 'ignore') st.ignore = true;
    else if (t === 'noignore') st.ignore = false;
    else if (t === 'push-default') st.defaultType = 'push';
    else if (t === 'pop-default') st.defaultType = 'pop';
    else if (t === 'nolist') st.list = 'off';
    else if (k === 'list') {
      const l = LIST_MODES[v.toLowerCase()];
      if (!l) return fail();
      st.list = l;
    } else if (t === 'norange') st.range = null;
    else if (k === 'range' && v) {
      const [type, arg] = v.split('|');
      st.range = type.toLowerCase() === 'window' && /^\d+$/.test(arg || '') ? 'window:' + arg : (type ? 'other:' + v : null);
    } else if (t === 'noalign') st.align = 'default';
    else if (k === 'align' && v) {
      if (!ALIGN[v.toLowerCase()]) return fail();
      st.align = ALIGN[v.toLowerCase()];
    } else if (k === 'fill' && v) st.fill = v;
    else if ((k === 'fg' || k === 'bg') && v) {
      const c = v.toLowerCase() === 'default' ? def[k] : v;
      st[k] = c;
    } else if (k === 'us') { /* underline colour: not drawn */ }
    else if (t === 'none') st.attrs = new Set();
    else if (t.startsWith('no') && ATTRS[t.slice(2)]) st.attrs.delete(ATTRS[t.slice(2)]);
    else if (ATTRS[t]) st.attrs.add(ATTRS[t]);
    else if (t === 'acs' || t === 'noacs') { /* line drawing set: not drawn */ }
    else return fail();
  }
  return true;
}

// ---------------------------------------------------------------- cell widths

const WIDE = /[ᄀ-ᅟ⌚⌛〈〉⏩-⏬⏰⏳◽◾☔☕♈-♓♿⚓⚡⚪⚫⚽⚾⛄⛅⛎⛔⛪⛲⛳⛵⛺⛽✅✊✋✨❌❎❓-❕❗➕-➗➰➿⬛⬜⭐⭕⺀-〾ぁ-㏿㐀-䶿一-鿿ꀀ-꓏ꥠ-꥿가-힣豈-﫿︐-︙︰-﹯＀-｠￠-￦\u{1F004}\u{1F0CF}\u{1F18E}\u{1F191}-\u{1F19A}\u{1F200}-\u{1F251}\u{1F300}-\u{1F320}\u{1F32D}-\u{1F335}\u{1F337}-\u{1F37C}\u{1F37E}-\u{1F393}\u{1F3A0}-\u{1F3CA}\u{1F3CF}-\u{1F3D3}\u{1F3E0}-\u{1F3F0}\u{1F3F4}\u{1F3F8}-\u{1F43E}\u{1F440}\u{1F442}-\u{1F4FC}\u{1F4FF}-\u{1F53D}\u{1F54B}-\u{1F54E}\u{1F550}-\u{1F567}\u{1F57A}\u{1F595}\u{1F596}\u{1F5A4}\u{1F5FB}-\u{1F64F}\u{1F680}-\u{1F6C5}\u{1F6CC}\u{1F6D0}-\u{1F6D2}\u{1F6D5}-\u{1F6D7}\u{1F6EB}\u{1F6EC}\u{1F6F4}-\u{1F6FC}\u{1F7E0}-\u{1F7EB}\u{1F90C}-\u{1F93A}\u{1F93C}-\u{1F945}\u{1F947}-\u{1F9FF}\u{1FA70}-\u{1FAFF}\u{20000}-\u{3FFFD}]/u;
const charWidth = (ch) => (ZERO_WIDTH.test(ch) ? 0 : WIDE.test(ch) ? 2 : 1);

// ---------------------------------------------------------------- layout (tmux format-draw.c)

// A section is an array of columns: { ch, gc, range }, with a wide character's second
// column marked { cont: true }.
function put(out, sec, offset, start, width) {
  for (let i = 0; i < width; i++) {
    const x = offset + i;
    if (x < 0 || x >= out.length) continue;
    let c = sec[start + i];
    if (!c) continue;
    // A cut through a wide character leaves a space, as on a terminal.
    if ((c.cont && i === 0) || (!c.cont && i === width - 1 && sec[start + i + 1]?.cont)) c = { ch: ' ', gc: c.gc, range: c.range };
    out[x] = c;
  }
}

function putList(out, offset, width, list, left, right, focusStart, focusEnd) {
  if (width >= list.length) { put(out, list, offset, 0, width); return; }
  const focusCentre = focusStart + Math.floor((focusEnd - focusStart) / 2);
  let start = focusCentre < Math.floor(width / 2) ? 0 : focusCentre - Math.floor(width / 2);
  if (start + width > list.length) start = list.length - width;
  if (start !== 0 && width > left.length) {
    put(out, left, offset, 0, left.length);
    offset += left.length;
    start += left.length;
    width -= left.length;
  }
  if (start + width < list.length && width > right.length) {
    put(out, right, offset + width - right.length, 0, right.length);
    width -= right.length;
  }
  put(out, list, offset, start, width);
}

const half = (n) => Math.floor(n / 2);

function drawNone(out, avail, L, C, R, A) {
  let wl = L.length, wc = C.length, wr = R.length, wa = A.length;
  while (wl + wc + wr > avail) {
    if (wc > 0) wc--; else if (wr > 0) wr--; else wl--;
  }
  put(out, L, 0, 0, wl);
  put(out, R, avail - wr, R.length - wr, wr);
  put(out, C, wl + half((avail - wr) - wl) - half(wc), half(C.length) - half(wc), wc);
  if (wa > avail) wa = avail;
  put(out, A, half(avail - wa), 0, wa);
}

function drawWithList(out, avail, align, S, focusStart, focusEnd) {
  const { L, C, R, A, list, ll, lr, after } = S;
  let wl = L.length, wc = C.length, wr = R.length, wa = A.length, wli = list.length, waf = after.length;
  const over = () => wl + wc + wr + wli + waf > avail;
  if (align === 'abs') {
    while (wl + wc + wr > avail) { if (wc > 0) wc--; else if (wr > 0) wr--; else wl--; }
    while (wli + waf + wa > avail) { if (wli > 0) wli--; else if (waf > 0) waf--; else wa--; }
    put(out, L, 0, 0, wl);
    put(out, R, avail - wr, R.length - wr, wr);
    const middle = wl + half((avail - wr) - wl);
    put(out, C, middle - wc, 0, wc);
    if (focusStart === -1 || focusEnd === -1) focusStart = focusEnd = half(list.length);
    let off = half(avail - wli - wa);
    put(out, A, off, 0, wa);
    off += wa;
    putList(out, off, wli, list, ll, lr, focusStart, focusEnd);
    off += wli;
    put(out, after, off, 0, waf);
    return;
  }
  if (align === 'centre') {
    while (over()) {
      if (wli > 0) wli--; else if (waf > 0) waf--; else if (wc > 0) wc--; else if (wr > 0) wr--; else wl--;
    }
  } else {
    while (over()) {
      if (wc > 0) wc--; else if (wli > 0) wli--; else if (wr > 0) wr--; else if (waf > 0) waf--; else wl--;
    }
  }
  if (wli === 0) {
    // No room for the list. tmux then copies what follows the list into the list's
    // section without moving that section's cursor, so it is never drawn; neither is it here.
    drawNone(out, avail, L, C, R, A);
    return;
  }
  put(out, L, 0, 0, wl);
  if (align === 'left') {
    put(out, R, avail - wr, R.length - wr, wr);
    put(out, after, wl + wli, 0, waf);
    const from = wl + wli + waf;
    put(out, C, from + half((avail - wr) - from) - half(wc), half(C.length) - half(wc), wc);
    if (focusStart === -1 || focusEnd === -1) focusStart = focusEnd = 0;
    putList(out, wl, wli, list, ll, lr, focusStart, focusEnd);
  } else if (align === 'centre') {
    put(out, R, avail - wr, R.length - wr, wr);
    const middle = wl + half((avail - wr) - wl);
    put(out, C, middle - half(wli) - wc, 0, wc);
    put(out, after, middle - half(wli) + wli, 0, waf);
    if (focusStart === -1 || focusEnd === -1) focusStart = focusEnd = half(list.length);
    putList(out, middle - half(wli), wli, list, ll, lr, focusStart, focusEnd);
  } else {
    put(out, after, avail - waf, after.length - waf, waf);
    put(out, R, avail - wr - wli - waf, 0, wr);
    const to = avail - wr - wli - waf;
    put(out, C, wl + half(to - wl) - half(wc), half(C.length) - half(wc), wc);
    if (focusStart === -1 || focusEnd === -1) focusStart = focusEnd = 0;
    putList(out, avail - wli - waf, wli, list, ll, lr, focusStart, focusEnd);
  }
  if (wa > avail) wa = avail;
  put(out, A, half(avail - wa), 0, wa);
}

/**
 * Lays out an expanded status format over `width` cells, as tmux draws it.
 * Returns { base, cells } where cells[i] = { ch, gc: { fg, bg, attrs:Set }, range } and a
 * wide character's second cell is { cont: true }.
 */
export function layoutStatus(line, styleSpec, width) {
  const blankGc = { fg: null, bg: null, attrs: new Set() };
  const baseSt = { ...blankGc, attrs: new Set() };
  parseStyle(baseSt, styleSpec || '', blankGc);
  const base = gcOf(baseSt);
  const avail = Math.max(0, width | 0);
  const out = Array.from({ length: avail }, () => ({ ch: ' ', gc: { fg: base.fg, bg: base.bg, attrs: new Set() }, range: null }));

  const S = { L: [], C: [], R: [], A: [], list: [], ll: [], lr: [], after: [] };
  const map = { default: 'L', left: 'L', centre: 'C', right: 'R', abs: 'A' };
  let current = 'L';
  let def = { ...base, attrs: new Set(base.attrs) };
  let st = { ...def, attrs: new Set(def.attrs), align: 'default', list: 'off', range: null, fill: null, ignore: false, defaultType: null };
  let focusStart = -1, focusEnd = -1, listState = -1, listAlign = null, fill = null;

  const cell = (ch) => {
    const w = charWidth(ch);
    const sec = S[current];
    if (w === 0) { if (sec.length) { const last = sec[sec.length - 1].cont ? sec[sec.length - 2] : sec[sec.length - 1]; if (last) last.ch += ch; } return; }
    const c = { ch, gc: { fg: st.fg, bg: st.bg, attrs: new Set(st.attrs) }, range: st.range };
    sec.push(c);
    if (w === 2) sec.push({ cont: true, gc: c.gc, range: c.range });
  };
  const many = (ch, n) => { for (let i = 0; i < n; i++) cell(ch); };

  const chars = Array.from(String(line || ''));
  let i = 0;
  while (i < chars.length) {
    const c0 = chars[i], c1 = chars[i + 1];
    if (c0 === '#' && c1 !== '[' && c1 !== undefined) {
      let n = 1;
      while (chars[i + n] === '#') n++;
      const even = n % 2 === 0;
      if (chars[i + n] !== '[') {
        i += n;
        many('#', even ? n / 2 : half(n) + 1);
        continue;
      }
      i += even ? n + 1 : n - 1;
      if (st.ignore) continue;
      many('#', half(n));
      if (even) cell('[');
      continue;
    }
    if (c0 !== '#' || c1 !== '[' || st.ignore) {
      const cp = c0.codePointAt(0);
      i++;
      if (cp < 0x20 || cp === 0x7f) continue;
      cell(c0);
      continue;
    }
    // A style: find the closing ] (tmux's format_skip also skips nested #[...]).
    let j = i + 2, depth = 0;
    for (; j < chars.length; j++) {
      if (chars[j] === '#' && chars[j + 1] === '[') { depth++; j++; continue; }
      if (chars[j] === ']') { if (depth === 0) break; depth--; }
    }
    if (j >= chars.length) return { base, cells: out }; // unterminated: tmux draws nothing
    const spec = chars.slice(i + 2, j).join('');
    i = j + 1;
    const saved = { ...st, attrs: new Set(st.attrs) };
    if (!parseStyle(st, spec, def)) continue;
    if (st.fill) fill = st.fill;
    if (st.defaultType === 'push') { def = gcOf(saved); def.attrs = new Set(saved.attrs); st.defaultType = null; }
    else if (st.defaultType === 'pop') { def = { ...base, attrs: new Set(base.attrs) }; st.defaultType = null; }
    switch (st.list) {
      case 'on':
        if (listState !== 0) { listState = 0; listAlign = st.align; }
        if (focusStart !== -1 && focusEnd === -1) focusEnd = S.list.length;
        current = 'list';
        break;
      case 'focus':
        if (listState !== 0) break;
        if (focusStart === -1) focusStart = S.list.length;
        break;
      case 'off':
        if (listState === 0) {
          if (focusStart !== -1 && focusEnd === -1) focusEnd = S.list.length;
          map[listAlign] = 'after';
          if (listAlign === 'left') map.default = 'after';
          listState = 1;
        }
        current = map[st.align];
        break;
      case 'left':
      case 'right': {
        const key = st.list === 'left' ? 'll' : 'lr';
        if (listState !== 0 || S[key].length) break;
        if (focusStart !== -1 && focusEnd === -1) focusStart = focusEnd = -1;
        current = key;
        break;
      }
    }
  }

  if (fill) for (const c of out) c.gc = { fg: null, bg: fill, attrs: new Set() };
  if (listAlign === null || listAlign === 'default') drawNone(out, avail, S.L, S.C, S.R, S.A);
  else drawWithList(out, avail, listAlign, S, focusStart, focusEnd);
  return { base, cells: out };
}

// ---------------------------------------------------------------- DOM

const state = new WeakMap(); // root -> { data, theme, onWindow, observer, cellPx }

function cellPx(root) {
  const probe = document.createElement('span');
  probe.textContent = '0'.repeat(20);
  probe.style.cssText = 'position:absolute;visibility:hidden;white-space:pre';
  root.append(probe);
  const w = probe.getBoundingClientRect().width / 20;
  probe.remove();
  return w || 7;
}

function draw(root) {
  const s = state.get(root);
  if (!s || !s.data || root.hidden) return;
  const { data, theme, onWindow } = s;
  // tmux's status option is off: nothing to show until it is back on.
  if (!data.enabled) {
    if (s.drawn === data) return;
    s.drawn = data;
    s.cols = -1;
    root.style.backgroundColor = root.style.color = '';
    root.replaceChildren();
    return;
  }
  const cs = getComputedStyle(root);
  const inner = root.clientWidth - parseFloat(cs.paddingLeft) - parseFloat(cs.paddingRight);
  const px = cellPx(root);
  const cols = Math.max(0, Math.floor(inner / px + 0.01));
  if (cols === s.cols && data === s.drawn) return;
  s.cols = cols;
  s.drawn = data;
  const { base, cells } = layoutStatus(data.line || '', data.style || '', cols);
  // With no style of its own, tmux's default: bg=themegreen,fg=themeblack.
  const bg = colour(base.bg, theme) || colour('themegreen', theme);
  const fg = colour(base.fg, theme) || colour('themeblack', theme);
  root.style.backgroundColor = bg;
  root.style.color = fg;

  const spans = [];
  let run = null;
  const keyOf = (c) => `${c.gc.fg}|${c.gc.bg}|${[...c.gc.attrs].sort()}|${c.range}`;
  for (const c of cells) {
    if (c.cont) { if (run) run.cols++; continue; }
    const k = keyOf(c);
    if (run && run.key === k) { run.text += c.ch; run.cols++; continue; }
    run = { key: k, c, text: c.ch, cols: 1 };
    spans.push(run);
  }
  root.replaceChildren(...spans.map(({ c, text, cols: n }) => {
    const span = document.createElement('span');
    span.textContent = text;
    span.style.cssText = `flex:none;display:inline-block;overflow:hidden;white-space:pre;width:${n}ch`;
    const a = c.gc.attrs;
    let f = colour(c.gc.fg, theme), b = colour(c.gc.bg, theme);
    if (a.has('reverse')) [f, b] = [b || bg, f || fg];
    if (f) span.style.color = f;
    if (b) span.style.backgroundColor = b;
    if (a.has('bold')) span.style.fontWeight = 'var(--term-bold, 700)';
    if (a.has('dim')) span.style.opacity = '0.6';
    if (a.has('italics')) span.style.fontStyle = 'italic';
    const lines = [a.has('underscore') && 'underline', a.has('strikethrough') && 'line-through', a.has('overline') && 'overline'].filter(Boolean);
    if (lines.length) span.style.textDecoration = lines.join(' ');
    if (a.has('hidden')) span.style.visibility = 'hidden';
    if (c.range && c.range.startsWith('window:')) {
      const idx = c.range.slice(7);
      span.className = 'sb-win';
      span.addEventListener('click', () => onWindow(idx));
    }
    return span;
  }));
}

// Draws (and keeps drawing on resize) the status line in data: { enabled, line, style }.
export function renderStatus(root, data, theme, onWindow) {
  let s = state.get(root);
  if (!s) {
    s = {};
    state.set(root, s);
    s.observer = new ResizeObserver(() => draw(root));
    s.observer.observe(root);
  }
  Object.assign(s, { data, theme, onWindow });
  draw(root);
}
