// Converts one ANSI-escaped tmux capture-pane line into the same `<div class="hr">...</div>`
// HTML format that History.lineHTML produces from xterm.js cells, so lazily-paginated older
// scrollback rows look identical to live rows without feeding thousands of lines into xterm.

import { PRIVATE_USE, CELL_FILLING } from './term-util.js';

const esc = (s) => s.replace(/[&<>]/g, (c) => (c === '&' ? '&amp;' : c === '<' ? '&lt;' : '&gt;'));
const hex2 = (n) => Math.max(0, Math.min(255, n | 0)).toString(16).padStart(2, '0');

function isWideCodePoint(cp) {
  return (
    cp >= 0x1100 &&
    (cp <= 0x115f ||
      cp === 0x2329 ||
      cp === 0x232a ||
      (cp >= 0x2e80 && cp <= 0x3247 && cp !== 0x303f) ||
      (cp >= 0x3250 && cp <= 0x4dbf) ||
      (cp >= 0x4e00 && cp <= 0xa4c6) ||
      (cp >= 0xa960 && cp <= 0xa97c) ||
      (cp >= 0xac00 && cp <= 0xd7a3) ||
      (cp >= 0xf900 && cp <= 0xfaff) ||
      (cp >= 0xfe10 && cp <= 0xfe19) ||
      (cp >= 0xfe30 && cp <= 0xfe6b) ||
      (cp >= 0xff01 && cp <= 0xff60) ||
      (cp >= 0xffe0 && cp <= 0xffe6) ||
      (cp >= 0x1f300 && cp <= 0x1f64f) ||
      (cp >= 0x1f900 && cp <= 0x1f9ff) ||
      (cp >= 0x20000 && cp <= 0x3fffd))
  );
}

function applySgr(st, raw) {
  if (!raw) {
    resetState(st);
    return;
  }
  const parts = raw.split(';');
  for (let i = 0; i < parts.length; i++) {
    const seg = parts[i];
    if (seg.includes(':')) {
      const sub = seg.split(':').map((x) => (x === '' ? 0 : parseInt(x, 10) || 0));
      if ((sub[0] === 38 || sub[0] === 48) && sub[1] === 2) {
        const off = sub.length >= 6 ? 3 : 2;
        const rgb = `#${hex2(sub[off])}${hex2(sub[off + 1])}${hex2(sub[off + 2])}`;
        if (sub[0] === 38) { st.fm = 2; st.fv = rgb; } else { st.bm = 2; st.bv = rgb; }
      } else if ((sub[0] === 38 || sub[0] === 48) && sub[1] === 5) {
        if (sub[0] === 38) { st.fm = 1; st.fv = sub[2] & 255; } else { st.bm = 1; st.bv = sub[2] & 255; }
      }
      continue;
    }
    const p = seg === '' ? 0 : parseInt(seg, 10);
    if (Number.isNaN(p)) continue;
    if (p === 0) resetState(st);
    else if (p === 1) st.bold = 1;
    else if (p === 2) st.dim = 1;
    else if (p === 3) st.ital = 1;
    else if (p === 4) st.und = 1;
    else if (p === 7) st.inv = 1;
    else if (p === 8) st.invis = 1;
    else if (p === 9) st.strike = 1;
    else if (p === 22) { st.bold = 0; st.dim = 0; }
    else if (p === 23) st.ital = 0;
    else if (p === 24) st.und = 0;
    else if (p === 27) st.inv = 0;
    else if (p === 28) st.invis = 0;
    else if (p === 29) st.strike = 0;
    else if (p >= 30 && p <= 37) { st.fm = 1; st.fv = p - 30; }
    else if (p === 39) { st.fm = 0; st.fv = 0; }
    else if (p >= 40 && p <= 47) { st.bm = 1; st.bv = p - 40; }
    else if (p === 49) { st.bm = 0; st.bv = 0; }
    else if (p >= 90 && p <= 97) { st.fm = 1; st.fv = p - 90 + 8; }
    else if (p >= 100 && p <= 107) { st.bm = 1; st.bv = p - 100 + 8; }
    else if (p === 38 || p === 48) {
      const kind = parseInt(parts[i + 1], 10);
      if (kind === 5 && i + 2 < parts.length) {
        const idx = (parseInt(parts[i + 2], 10) || 0) & 255;
        if (p === 38) { st.fm = 1; st.fv = idx; } else { st.bm = 1; st.bv = idx; }
        i += 2;
      } else if (kind === 2 && i + 4 < parts.length) {
        const rgb = `#${hex2(parseInt(parts[i + 2], 10))}${hex2(parseInt(parts[i + 3], 10))}${hex2(parseInt(parts[i + 4], 10))}`;
        if (p === 38) { st.fm = 2; st.fv = rgb; } else { st.bm = 2; st.bv = rgb; }
        i += 4;
      }
    }
  }
}

function resetState(st) {
  st.fm = 0; st.fv = 0; st.bm = 0; st.bv = 0;
  st.bold = 0; st.dim = 0; st.ital = 0; st.und = 0; st.inv = 0; st.invis = 0; st.strike = 0;
}

function styleOf(st, palette, fgDef, bgDef, w, own, fill) {
  let fg = st.fm === 1 ? (palette[st.fv] || null) : st.fm === 2 ? st.fv : null;
  let bg = st.bm === 1 ? (palette[st.bv] || null) : st.bm === 2 ? st.bv : null;
  if (st.inv) {
    const f = fg || fgDef, b = bg || bgDef;
    fg = b; bg = f;
  }
  let s = '';
  if (fg) s += `color:${fg};`;
  if (bg) s += `background:${bg};`;
  if (st.bold) s += 'font-weight:var(--term-bold,700);';
  if (st.dim) s += 'opacity:.5;';
  if (st.ital) s += 'font-style:italic;';
  if (st.und || st.strike) s += `text-decoration:${st.und ? 'underline ' : ''}${st.strike ? 'line-through' : ''};`;
  if (st.invis) s += 'color:transparent;';
  if (w === 2) s += 'display:inline-block;width:calc(var(--cw) * 2);letter-spacing:0;';
  else if (own) s += 'display:inline-block;width:var(--cw);letter-spacing:0;';
  if (fill && !own) s += 'display:inline-block;transform:scaleY(var(--bsy,1));';
  return s;
}

export function ansiLineHTML(raw, palette, fgDef, bgDef) {
  if (!raw) return '<div class="hr"></div>';
  const st = { fm: 0, fv: 0, bm: 0, bv: 0, bold: 0, dim: 0, ital: 0, und: 0, inv: 0, invis: 0, strike: 0 };
  const runs = [];
  let runKey = null, runStyle = '', runText = '', runHasBg = false;
  const flush = () => {
    if (!runText) return;
    runs.push({ style: runStyle, text: runText, hasBg: runHasBg });
    runText = '';
  };

  let i = 0;
  const len = raw.length;
  while (i < len) {
    const code = raw.charCodeAt(i);
    if (code === 0x1b) {
      const next = raw.charCodeAt(i + 1);
      if (next === 0x5b) { // CSI: ESC [ ... final
        let j = i + 2;
        while (j < len && raw.charCodeAt(j) < 0x40) j++;
        if (j < len && raw.charCodeAt(j) === 0x6d) { // 'm' = SGR
          applySgr(st, raw.slice(i + 2, j));
        }
        i = j + 1;
        continue;
      }
      if (next === 0x5d) { // OSC: ESC ] ... BEL or ESC \
        let j = i + 2;
        while (j < len) {
          if (raw.charCodeAt(j) === 0x07) { j++; break; }
          if (raw.charCodeAt(j) === 0x1b && raw.charCodeAt(j + 1) === 0x5c) { j += 2; break; }
          j++;
        }
        i = j;
        continue;
      }
      i += 2;
      continue;
    }
    if (code === 0x0d) { i++; continue; }

    const cp = raw.codePointAt(i);
    const ch = String.fromCodePoint(cp);
    i += ch.length;

    const w = isWideCodePoint(cp) ? 2 : 1;
    const fill = CELL_FILLING.test(ch);
    const own = w === 2 || PRIVATE_USE.test(ch);
    const hasBg = st.bm !== 0 || st.inv !== 0;
    const key = `${st.fm}${st.fv}|${st.bm}${st.bv}|${st.inv}${st.bold}${st.dim}${st.ital}${st.und}${st.strike}${st.invis}|${w}|${fill}`;
    if (key !== runKey || own) {
      flush();
      runKey = key;
      runHasBg = hasBg;
      runStyle = styleOf(st, palette, fgDef, bgDef, w, own, fill);
    }
    runText += ch;
    if (own) { flush(); runKey = null; }
  }
  flush();

  // Trim trailing default-background spaces so empty padding never bloats the DOM.
  while (runs.length > 0) {
    const last = runs[runs.length - 1];
    if (last.hasBg) break;
    last.text = last.text.replace(/ +$/, '');
    if (last.text === '') runs.pop();
    else break;
  }
  if (!runs.length) return '<div class="hr"></div>';

  let out = '<div class="hr">';
  for (const r of runs) {
    out += r.style ? `<span style="${r.style}">${esc(r.text)}</span>` : esc(r.text);
  }
  return out + '</div>';
}
