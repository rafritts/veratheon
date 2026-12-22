// Helpers shared by the terminal text layers (history.js, live.js, status.js).
// Nothing here touches the DOM when the module loads, so the pure parts run under Node.

// A URL in terminal text.
export const URL_RE = /\bhttps?:\/\/[^\s<>"'`)\]]+/g;

// Characters that take no cell of their own: combining marks, zero-width spaces and joiners,
// variation selectors. On a terminal they ride on the character before them.
export const ZERO_WIDTH = /[\p{Mn}\p{Me}​-‏⁠︀-️\u{E0100}-\u{E01EF}]/u;

// A character from a private use area, where icon fonts (Nerd Fonts) put their glyphs.
export const PRIVATE_USE = /^[\u{E000}-\u{F8FF}\u{F0000}-\u{10FFFD}]/u;

// Characters drawn to fill their whole cell, so they join the rows above and below: box
// drawing, blocks, Powerline separators, legacy computing.
export const CELL_FILLING = /^[\u2500-\u259F\uE0B0-\uE0BF\u{1FB00}-\u{1FBFF}]/u;

// CSS colour for xterm-256 palette entry n (16-255); null for the 16 theme colours.
export function xterm256(n) {
  if (n < 16) return null;
  if (n >= 232) { const v = 8 + (n - 232) * 10; return `rgb(${v},${v},${v})`; }
  n -= 16;
  const c = (x) => (x ? 55 + x * 40 : 0);
  return `rgb(${c(Math.floor(n / 36))},${c(Math.floor(n / 6) % 6)},${c(n % 6)})`;
}

// xterm's cell size in CSS pixels, { width, height }, or null before it has rendered.
// This is a private field: an xterm upgrade that moves it breaks here and nowhere else.
export function cellSize(term) {
  return term._core?._renderService?.dimensions?.css?.cell || null;
}

// Gives a container of terminal rows (`.hr`) xterm's cell geometry: one row per cell height
// and, through letter-spacing, one cell per character advance. Sets --cw, --ch, --fs, --ls and
// the font, and --bsy: how much a cell-filling character (CELL_FILLING) is stretched upright
// to fill the row, as the canvas draws it. Such a glyph spans the font's ascender to
// descender (its text box), and a row is taller than that by the line height. Returns the row height used: layout works in 1/64 px, so it is rounded to that,
// which keeps row positions, chunk heights and scroll compensation in agreement.
const probes = new WeakMap();
export function applyCellMetrics(el, term, cw, ch) {
  const o = term.options;
  const s = el.style;
  ch = Math.round(ch * 64) / 64;
  s.setProperty('--ch', `${ch}px`);
  s.setProperty('--fs', `${o.fontSize}px`);
  s.setProperty('--cw', `${cw}px`);
  s.fontFamily = o.fontFamily;
  let probe = probes.get(el);
  if (!probe) {
    probe = document.createElement('span');
    probe.className = 'hprobe';
    // Measured by an inline span inside: its box is the font's text box (ascender to
    // descender), whatever the line height.
    const text = document.createElement('span');
    text.textContent = 'W'.repeat(100);
    probe.append(text);
    el.append(probe);
    probes.set(el, probe);
  }
  s.setProperty('--ls', '0px');
  const box = probe.firstChild.getBoundingClientRect();
  const adv = box.width / 100;
  s.setProperty('--ls', `${cw - adv}px`);
  // A little over, so the glyph's soft edges fall outside the row (which clips them) and no
  // seam shows between rows at fractional pixel ratios.
  s.setProperty('--bsy', String(box.height > 0 ? Math.max(1, ch / box.height) * 1.04 : 1));
  return ch;
}

// The UTF-16 index in a row's text of the character drawn at column `col`, or -1 past the
// end. A row is a list of runs { text, width }: in a width-1 run every character takes one
// column (zero-width ones none); a width-2 run is one wide character taking two. Indexing by
// UTF-16 position instead goes wrong after a wide (CJK) or astral (emoji) character.
export function indexAtColumn(runs, col) {
  if (col < 0) return -1;
  let x = 0, i = 0;
  for (const { text, width } of runs) {
    if (width === 2) {
      if (col < x + 2) return i;
      x += 2;
      i += text.length;
      continue;
    }
    let first = true; // a run starts on a cell boundary, so its first character has a column
    for (const ch of text) {
      if (first || !ZERO_WIDTH.test(ch)) {
        if (x === col) return i;
        x++;
      }
      first = false;
      i += ch.length;
    }
  }
  return -1;
}

// The runs of a scrollback or live-screen row as lineHTML (history.js) draws it: text and
// styled spans one column per character, and each wide character (two columns) or icon (one)
// in its own inline-block span.
export function rowRuns(rowEl) {
  const runs = [];
  for (const n of rowEl.childNodes) {
    const text = n.textContent;
    // A wide character's span is two cells wide (history.js lineHTML); a run of box drawing
    // is an inline block too, of ordinary width-1 characters.
    const wide = n.nodeType === 1 && n.style.display === 'inline-block' && /\* 2\)/.test(n.style.width);
    if (text) runs.push({ text, width: wide && !PRIVATE_USE.test(text) ? 2 : 1, node: n });
  }
  return runs;
}
