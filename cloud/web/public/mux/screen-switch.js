// Switching session in the terminal area (SPEC-0013, pass 10): the old screen gives way to
// the new one by a very short cross-fade, so the switch reads as a change of place and not
// as a glitch. Output is never held back for it.
//
// How: one xterm draws whichever session is on screen, so two live screens never exist. The
// old screen stays in the terminal until the new session's seed is written (the seed starts
// with a full reset). Just before that write, the old screen is copied once, as plain rows of
// text in the scrollback's own cell layout (history.js lineHTML: the same colours and cells),
// into a still layer over the terminal. The seed is then written at once, underneath, and the
// layer fades out on the compositor. The live terminal is never covered by anything that
// waits: the copy starts fading in the same frame the new screen is first drawn.
//
// Nothing is copied on the switch path itself (the tap): the copy is made only when the new
// screen arrives, from the buffer, with no canvas read back. Rapid switching keeps at most two
// layers (the newest under the one still fading) and never queues anything; a switch away
// from a session that has ended, or at Off, has no fade.

import { duration, easing } from './motion.js';

// The switch takes its own duration token, --motion-switch (90 ms designed, so under the
// spec's 120 ms at Full; halved at Reduced: TASTE-0075). Its curve is the arriving one: the
// new screen shows through almost at once and the old one's last trace goes softly.
export const switchDuration = () => duration('switch');
// The most the bitmap of the live screen may hold the switch up, in ms, before the text copy
// is used instead.
const PICTURE_BUDGET = 4;

// The copy of the old screen fading away over the new one, then gone.
export function fadeAway(copy, onGone = () => copy.remove()) {
  const a = copy.animate([{ opacity: 1 }, { opacity: 0 }], { duration: switchDuration(), easing: easing('arrive'), fill: 'forwards' });
  a.finished.then(onGone, onGone);
  return a;
}

// A new copy of the old screen laid over the terminal and faded away: beneath any copy still
// fading (the newest goes under), never more than two at once; drop(g) takes one away.
export function layCopy(ghosts, g, anchor, drop) {
  while (ghosts.length >= 2) drop(ghosts[0]);
  const above = ghosts[ghosts.length - 1];
  if (above) above.before(g); else anchor.after(g);
  ghosts.push(g);
  fadeAway(g, () => drop(g));
}

export function createScreenSwitch({ term, history, wrap, scroller }) {
  let armed = false;
  const ghosts = [];
  let lastCost = 0;
  let kind = '';
  let pictures = true; // copy the live screen as a bitmap while that is cheap

  // A block of rows, placed at (x, y) in the layer.
  function block(x, y, style) {
    const b = document.createElement('div');
    b.className = 'sg-rows';
    b.style.cssText = style;
    b.style.transform = `translate(${x.toFixed(2)}px, ${y.toFixed(2)}px)`;
    return b;
  }

  // The live screen as the canvas draws it (box drawing, powerline and block glyphs drawn by
  // the renderer itself, wide glyphs, the cursor, background fills to the cell's edge). The
  // WebGL canvas keeps no drawing once it is on screen, so it is drawn again first, in this
  // same task, and a bitmap of it is taken straight after; the bitmap comes a moment later
  // (it is not read back on this path, which is costly where the GPU is emulated). Until it
  // comes, and wherever it can't be had (the DOM renderer, synchronized output holding rows
  // back, anything thrown), the rows copied as text stand in. Resolves to null then.
  function snapshot(screen, wr) {
    const gl = screen.querySelector('canvas:not(.xterm-link-layer)');
    const rs = term._core?._renderService;
    if (!gl || !gl.width || !gl.height || typeof rs?._renderRows !== 'function') return null;
    if (!pictures || term.modes?.synchronizedOutputMode || typeof createImageBitmap !== 'function') return null;
    try {
      rs._renderRows(0, term.rows - 1);
      const r = gl.getBoundingClientRect();
      const size = { w: r.width, h: r.height, x: r.left - wr.left, y: r.top - wr.top };
      const t0 = performance.now();
      const p = createImageBitmap(gl).then((bm) => ({ bm, ...size }), () => null);
      // Where taking it holds the switch up (a GPU emulated in software reads it back here),
      // the text copy is used from then on.
      if (performance.now() - t0 > PICTURE_BUDGET) pictures = false;
      return p;
    } catch {
      return null;
    }
  }
  // The bitmap in place of the rows copied as text, if the copy is still there.
  function showPicture(g, text, shot) {
    if (!shot || !g.isConnected || !text.isConnected) { shot?.bm.close?.(); return; }
    const c = document.createElement('canvas');
    c.width = shot.bm.width;
    c.height = shot.bm.height;
    const r = c.getContext('bitmaprenderer');
    if (r) r.transferFromImageBitmap(shot.bm);
    else { c.getContext('2d')?.drawImage(shot.bm, 0, 0); shot.bm.close?.(); }
    c.style.cssText = `display:block;width:${shot.w}px;height:${shot.h}px`;
    const b = document.createElement('div');
    b.className = 'sg-pic';
    b.style.transform = `translate(${shot.x}px, ${shot.y}px)`;
    b.style.height = `${Math.max(0, parseFloat(text.style.maxHeight) - (shot.y - text.dataset.y))}px`;
    b.append(c);
    text.replaceWith(b);
    kind = 'bitmap';
  }

  // The live screen's rows y0..y1 as scrollback rows.
  function rowsHTML(y0, y1) {
    const buf = term.buffer.active;
    let html = '';
    for (let y = y0; y < y1; y++) {
      const line = buf.getLine(buf.viewportY + y);
      html += line ? history.lineHTML(line, buf.getLine(buf.viewportY + y + 1)) : '<div class="hr"></div>';
    }
    return html;
  }

  // The old screen, as it is drawn now, over the terminal area.
  function copy() {
    const g = document.createElement('div');
    g.className = 'switch-ghost';
    g.setAttribute('aria-hidden', 'true');
    g.inert = true;
    const wr = wrap.getBoundingClientRect();
    const metrics = history.el.style.cssText;
    // Scrollback rows in view: copies of the rows themselves.
    if (!history.hidden && history.rows && history.ch) {
      const hr = history.el.getBoundingClientRect();
      const ch = history.ch;
      const r0 = Math.max(0, Math.floor((wr.top - hr.top) / ch));
      const r1 = Math.min(history.rows, Math.ceil((wr.bottom - hr.top) / ch));
      if (r1 > r0) {
        const b = block(hr.left - wr.left, hr.top + r0 * ch - wr.top, metrics);
        let r = 0;
        for (const c of history.chunks) {
          if (r + c.n <= r0) { r += c.n; continue; }
          if (r >= r1) break;
          const rows = c.el.children;
          for (let i = Math.max(0, r0 - r); i < c.n && r + i < r1; i++) if (rows[i]) b.append(rows[i].cloneNode(true));
          r += c.n;
        }
        g.append(b);
      }
    }
    // The live screen: its rows from the buffer, then a picture of the canvas (snapshot).
    const screen = term.element?.querySelector('.xterm-screen');
    const box = term.element?.parentElement;
    kind = 'text';
    if (screen && box && term.rows) {
      const sr = screen.getBoundingClientRect();
      const br = box.getBoundingClientRect();
      const ch = term._core?._renderService?.dimensions?.css?.cell?.height || sr.height / term.rows;
      const top = Math.max(wr.top, br.top), bottom = Math.min(wr.bottom, br.bottom);
      const shot = snapshot(screen, wr);
      if (shot) {
        // The whole screen as a block (the picture's place), its rows as text until it comes.
        const b = block(sr.left - wr.left, sr.top - wr.top, metrics);
        b.dataset.y = sr.top - wr.top;
        b.style.setProperty('--ch', `${ch}px`);
        b.style.maxHeight = `${Math.max(0, bottom - sr.top)}px`;
        b.style.overflow = 'hidden';
        b.innerHTML = rowsHTML(0, term.rows);
        g.append(b);
        shot.then((s) => showPicture(g, b, s));
        return g;
      }
      const y0 = Math.max(0, Math.floor((top - sr.top) / ch));
      const y1 = Math.min(term.rows, Math.ceil((bottom - sr.top) / ch));
      if (y1 > y0) {
        const html = rowsHTML(y0, y1);
        const b = block(sr.left - wr.left, sr.top + y0 * ch - wr.top, metrics);
        b.style.setProperty('--ch', `${ch}px`);
        // Clipped where the live screen is (the keyboard cuts it off below the cursor row).
        b.style.maxHeight = `${Math.max(0, bottom - (sr.top + y0 * ch))}px`;
        b.style.overflow = 'hidden';
        b.innerHTML = html;
        g.append(b);
      }
    }
    return g;
  }

  function drop(g) {
    const i = ghosts.indexOf(g);
    if (i >= 0) ghosts.splice(i, 1);
    g.remove();
    if (!ghosts.length) wrap.classList.remove('switching');
  }

  return {
    // The next seed replaces a screen worth fading from (or not).
    arm(on) { armed = !!on; },
    get armed() { return armed; },
    // How long the last copy took, in ms (the tests report it).
    get lastCost() { return lastCost; },
    // How the live screen was copied the last time: 'bitmap' or 'text'.
    get lastKind() { return kind; },
    // Whether the live screen is copied as a bitmap (turned off for good if that proves slow;
    // the tests turn it off to see the text copy).
    get pictures() { return pictures; },
    set pictures(on) { pictures = !!on; },
    get layers() { return ghosts.length; },
    // The new session's screen is about to be written: copy the old one over it, once, and
    // fade the copy away. Called before the write, so the copy is the old screen.
    beforeSeed() {
      if (!armed) return;
      armed = false;
      const ms = switchDuration();
      if (ms <= 0 || typeof wrap.animate !== 'function') return;
      const t0 = performance.now();
      const g = copy();
      wrap.classList.add('switching');
      layCopy(ghosts, g, scroller, drop);
      lastCost = performance.now() - t0;
    },
    // Gone at once (the page is going away, or a test).
    clear() { armed = false; for (const g of [...ghosts]) drop(g); },
  };
}
