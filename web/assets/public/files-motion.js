// How the files panel moves (SPEC-0013, pass 9). files.js decides what the panel shows; this
// module only moves it: the panel sliding in beside the terminal on a wide screen (the
// terminal's grid resized once), folders opening and closing in place, going from a list
// into a file and back, a conflict covering the editor, and the save button. Cross-fades,
// keyed lists and counts are flip.js's, as in the session list.
//
// Every motion here is a progress value driven on a spring and handed to the browser as
// keyframes (transform and opacity only), so it runs on the compositor and holds its frames
// while the page is busy with terminal output. Where a motion is and how fast it is going are
// read off its own model at any moment, so turned round part-way it carries on from there at
// the speed it has. Durations come from the tokens (motion.js duration()); at Off everything
// lands at once.

import { duration, easing, springTrack, springFor, timeStretch } from './motion.js';
const canAnimate = (el) => typeof el?.animate === 'function';

// ---------------------------------------------------------------- a progress track

// A value (usually 0 to 1) on motion.springTrack, sent somewhere over a duration token rather
// than on the app's spring: to(target, { dur, bounce }) fits a spring to that duration (with
// the app's little bounce only when asked, at Full). finish() lands it at once and runs what
// was waiting for it to arrive. render(value) returns [[element, { transform, translate,
// opacity }], ...].
export function progressTrack({ value = 0, render, precision = 0.0005 }) {
  const t = springTrack({ value, render, precision });
  let rest = null; // what runs when the current run arrives
  const track = {
    get value() { return t.value; },
    get velocity() { return t.velocity; },
    get target() { return t.target; },
    get running() { return t.running; },
    set(v) { rest = null; t.set(v); return track; },
    to(target, { dur = 'medium', bounce = false, velocity, onRest } = {}) {
      const ms = duration(dur);
      const mine = onRest || null;
      rest = mine;
      t.to(target, {
        velocity,
        config: springFor(ms / timeStretch(), { bounce }),
        onRest: () => { if (rest !== mine) return; rest = null; mine?.(); },
      });
      return track;
    },
    finish() {
      if (!t.running) return track;
      const f = rest;
      rest = null;
      t.to(t.target, { config: null });
      f?.();
      return track;
    },
    stop() { rest = null; t.stop(); return track; },
  };
  return track;
}

// ---------------------------------------------------------------- the panel beside the terminal

// On a wide screen the panel sits in the layout beside the terminal. Opening, it slides in
// from the right over the terminal while the terminal's own layout stays as it is, so the grid
// is not resized while it moves; the things anchored to the terminal's right edge (the top
// bar's buttons, the chips, the jump button) move with the panel's edge. Once it has settled,
// the real layout is applied (the panel takes its room) and the room changes once. Closing,
// the real layout is applied first (the terminal gets its room back at once, and its grid is
// resized once, while the panel still covers the new room) and the panel slides away over it.
// Turned round part-way, it carries on from where it is: an open turned back into a close
// never changes the layout at all.
//
//   root          the panel
//   followers()   the elements that ride the terminal's edge (those whose place does not
//                 change between the two layouts are left alone)
//   onRoomChange  the terminal's room changed (resize it now)
//   wide()        whether the panel is beside the terminal (else it is not moved here)
//   side          the edge it slides in from: 'right' or 'left' (or a function saying which, for
//                 a panel that can be on either side: places.js)
//   present(), setPresent(on)
//                 whether it is in the layout at all, and putting it in or taking it out
//                 (default: its hidden attribute)
export function panelSlide({
  root, followers = () => [], onRoomChange = () => {}, wide = () => true, onHidden = () => {}, side = 'right',
  present = () => !root.hidden, setPresent = (on) => { root.hidden = !on; },
}) {
  let W = 0;            // the panel's width
  let shifts = [];      // [[element, px]]: where each follower is in the open layout, from the closed one
  let open = present();
  const sideNow = () => (typeof side === 'function' ? side() : side);
  let dir = sideNow() === 'left' ? -1 : 1;
  const track = progressTrack({
    value: open ? 1 : 0,
    render: (p) => [
      [root, { transform: p >= 1 || !W ? 'none' : `translate3d(${(dir * (1 - p) * W).toFixed(2)}px, 0, 0)` }],
      ...shifts.map(([el, dx]) => [el, { translate: p <= 0 ? 'none' : `${(dx * p).toFixed(2)}px 0` }]),
    ],
  });

  // Where the followers are in the open layout, compared with the closed one (the panel out of
  // the layout). Read with the layout switched for a moment, before anything is drawn.
  function measure() {
    dir = sideNow() === 'left' ? -1 : 1;
    const els = [...followers()].filter((el) => el && el.isConnected && el.offsetParent);
    const sliding = root.classList.contains('sliding');
    root.classList.add('sliding');
    const closed = els.map((el) => el.getBoundingClientRect().left);
    root.classList.remove('sliding');
    const opened = els.map((el) => el.getBoundingClientRect().left);
    if (sliding) root.classList.add('sliding');
    W = root.offsetWidth;
    shifts = els.map((el, i) => [el, opened[i] - closed[i]]).filter(([, dx]) => Math.abs(dx) >= 0.5);
  }

  function clear() {
    root.style.transform = '';
    for (const [el] of shifts) el.style.translate = '';
  }

  function settledOpen() {
    clear();
    shifts = [];
    root.classList.remove('sliding');
    onRoomChange();
  }
  function settledClosed() {
    clear();
    shifts = [];
    setPresent(false);
    root.classList.remove('sliding', 'leaving');
    root.inert = false;
    onHidden();
  }

  function show() {
    if (open && !track.running) return;
    open = true;
    root.inert = false;
    root.classList.remove('leaving');
    if (!wide() || duration('slow') <= 0) {
      track.finish();
      track.set(1);
      setPresent(true);
      settledOpen();
      return;
    }
    if (!present()) {
      setPresent(true);
      root.classList.add('sliding');
      measure();
      track.set(0);
    }
    track.to(1, { dur: 'slow', onRest: settledOpen });
  }

  function hide() {
    if (!open && (!present() || track.running)) return;
    open = false;
    root.inert = true;
    root.classList.add('leaving');
    if (!wide() || duration('medium') <= 0 || !present()) {
      track.finish();
      const was = present() && !root.classList.contains('sliding');
      track.set(0);
      settledClosed();
      if (was) onRoomChange();
      return;
    }
    if (!track.running) {
      // At rest, open: the terminal takes its room back now, under the panel.
      measure();
      root.classList.add('sliding');
      track.set(1);
      onRoomChange();
    }
    track.to(0, { dur: 'medium', onRest: settledClosed });
  }

  // The window crossed the breakpoint mid-slide: wherever it was going, at once.
  function settle() { if (track.running) track.finish(); }

  return {
    show, hide, settle, track,
    get open() { return open; },
    get moving() { return track.running; },
  };
}

// ---------------------------------------------------------------- folders opening and closing

// A folder's children are a list (li.fsub > ul) after its row. Opening, they slide out from
// under the folder's row and fade in while the rows below move down by the same amount;
// closing, they slide back under it and the rows below close up. Nothing is redrawn: the list
// is inserted or taken out once, and everything moves by transform from where it was drawn.
//
// The motion covers only what can be seen. A folder with hundreds of children moves by the
// height of the view, not by its own: its children that land below the view are not drawn
// while it moves, and the rows below that are pushed out of view go only as far as its edge.
//
// One progress value per folder, p (0 closed, 1 open). With D the distance moved (the
// children's height, or the room below the folder if that is less) and h the children's
// height, the children's list is drawn at -D(1 - p) inside its own box (clipped at the top, by
// the folder's row), and the rows below at D·p from their place without the children (or
// D·p - h from their place with them).

const folders = new WeakMap(); // li.fsub -> state

export function folderMotion({ tree, scroller }) {
  // The li elements after el, in order down the tree, at every level up to the tree itself
  // (rows, open folders' lists as a whole, the notes after the list), while they are at or
  // above `limit` on the screen, given where they are laid out without any transform.
  function below(el, limit) {
    const out = [];
    const top0 = tree.getBoundingClientRect().top;
    const topOf = (e) => { let y = 0; for (let n = e; n && n !== tree; n = n.offsetParent) y += n.offsetTop; return top0 + y; };
    for (let n = el; n && n !== tree; n = n.parentElement) {
      for (let s = n.nextElementSibling; s; s = s.nextElementSibling) {
        if (s.classList.contains('leaving')) continue;
        if (topOf(s) >= limit) return out;
        out.push(s);
      }
    }
    return out;
  }
  const viewBottom = () => scroller.getBoundingClientRect().bottom;

  function render(st) {
    return (p) => {
      const looks = [[st.ul, { transform: p >= 1 ? 'none' : `translate3d(0, ${(-st.D * (1 - p)).toFixed(2)}px, 0)`, opacity: p >= 1 ? 1 : Math.max(0, Math.min(1, p)).toFixed(3) }]];
      const off = st.mode === 'open' ? -st.h : 0;
      for (const r of st.rows) looks.push([r, { transform: (st.mode === 'open' && p >= 1) || (st.mode === 'close' && p <= 0) ? 'none' : `translate3d(0, ${(st.D * p + off).toFixed(2)}px, 0)` }]);
      return looks;
    };
  }

  // Everything else still moving: there at once (only one folder moves at a time).
  function finishOthers(except) {
    for (const s of tree.querySelectorAll('.fsub.moving')) {
      const st = folders.get(s);
      if (st && s !== except) st.track.finish();
    }
  }

  // How far the children move: their height, or, when that is more than the room below the
  // folder, down to the first child that lands out of view. That child and those after it are
  // not drawn while it moves (they arrive out of view), so the children move as a block that
  // ends exactly where the rows below begin.
  function reach(ul, h, room) {
    if (h <= room) return [h, null];
    const kids = ul.children;
    let lo = 0, hi = kids.length;
    while (lo < hi) { const m = (lo + hi) >> 1; if (kids[m].offsetTop >= room) hi = m; else lo = m + 1; }
    return lo < kids.length ? [kids[lo].offsetTop, kids[lo]] : [h, null];
  }
  function cut(st, first) {
    st.ul.querySelector(':scope > .fcut')?.classList.remove('fcut');
    first?.classList.add('fcut');
  }

  function cleanOpen(st) {
    st.sub.classList.remove('moving');
    st.ul.querySelector(':scope > .fcut')?.classList.remove('fcut');
    for (const r of st.rows) r.style.transform = '';
    st.ul.style.transform = st.ul.style.opacity = '';
    st.rows = [];
    st.onRest?.();
  }
  function cleanClose(st) {
    for (const r of st.rows) r.style.transform = '';
    st.rows = [];
    st.sub.remove();
    folders.delete(st.sub);
  }

  // The folder's list `sub` has just been put in the layout after its row (or it was already
  // there: brought back before it had gone, or its "Loading…" replaced by the children). It
  // carries on from what is showing of it, at the speed it has.
  function open(row, sub, { onRest } = {}) {
    finishOthers(sub);
    const ul = sub.firstElementChild;
    const st = folders.get(sub) || { sub, row, rows: [] };
    const h = sub.offsetHeight;
    const [D, first] = reach(ul, h, Math.max(0, viewBottom() - row.getBoundingClientRect().bottom));
    let p = 0, v = 0;
    if (st.track) {
      // Shown so far: D·p of the old motion; the same height of the new one.
      p = st.track.value; v = st.track.running ? st.track.velocity : 0;
      st.track.stop();
      if (st.D && D) { p = (st.D * p) / D; v = (st.D * v) / D; } else p = 1;
      for (const r of st.rows) r.style.transform = '';
    }
    Object.assign(st, { ul, h, D, mode: 'open', onRest });
    folders.set(sub, st);
    if (D < 1 || p >= 1 || duration('medium') <= 0 || !canAnimate(sub)) {
      st.track = progressTrack({ value: 1, render: () => [] });
      cleanOpen(st);
      return st;
    }
    st.rows = below(sub, viewBottom() + h - D * p + 1);
    sub.classList.add('moving');
    cut(st, first);
    st.track = progressTrack({ value: p, render: render(st) });
    st.track.to(1, { dur: 'medium', bounce: true, velocity: v, onRest: () => cleanOpen(st) });
    return st;
  }

  // The folder's list `sub` goes: out of the layout at once, the rows below closing up while
  // its children slide back under the row.
  function close(row, sub) {
    if (!sub || sub.classList.contains('leaving')) return;
    finishOthers(sub);
    const st = folders.get(sub) || { sub, ul: sub.firstElementChild, row };
    const running = st.track?.running;
    const p = running ? st.track.value : 1;
    const v = running ? st.track.velocity : 0;
    st.track?.stop();
    if (!running) {
      st.h = sub.offsetHeight;
      st.D = reach(st.ul, st.h, Math.max(0, viewBottom() - row.getBoundingClientRect().bottom))[0];
    }
    for (const r of st.rows || []) r.style.transform = '';
    if (st.D < 1 || duration('medium') <= 0 || !canAnimate(sub)) { st.track?.stop(); sub.remove(); folders.delete(sub); return; }
    // Out of the layout, drawn where it was: a box as high as what can be seen of it.
    const top = sub.offsetTop, left = sub.offsetLeft, width = sub.offsetWidth;
    sub.classList.add('leaving', 'moving');
    sub.inert = true;
    sub.setAttribute('aria-hidden', 'true');
    Object.assign(sub.style, { position: 'absolute', top: `${top}px`, left: `${left}px`, width: `${width}px`, height: `${st.D}px` });
    cut(st, null);
    st.mode = 'close';
    st.rows = below(sub, viewBottom() + 1);
    const track = progressTrack({ value: p, render: render(st) });
    st.track = track;
    folders.set(sub, st);
    track.to(0, { dur: 'fast', velocity: v, onRest: () => cleanClose(st) });
  }

  // A list on its way out, brought back before it had gone (the folder opened again).
  function revive(sub) {
    const st = folders.get(sub);
    if (!st || !sub.classList.contains('leaving')) return null;
    sub.classList.remove('leaving');
    sub.inert = false;
    sub.removeAttribute('aria-hidden');
    for (const k of ['position', 'top', 'left', 'width', 'height']) sub.style[k] = '';
    for (const r of st.rows) r.style.transform = '';
    st.rows = [];
    return st;
  }

  const stateOf = (sub) => folders.get(sub) || null;
  return { open, close, revive, stateOf, finishAll: () => finishOthers(null) };
}

// ---------------------------------------------------------------- pages

// The panel's content as pages: going from a list into a file pushes a page in from the right
// while the list moves left and fades; back slides it away to the right and brings the list
// back from the left. A conflict covers the editor from below, and uncovers it going away.
// One value, the depth, runs continuously: a page at depth k is drawn by where it is from the
// depth now, so going back part-way through going forward turns round from where it is.
//
// The page that leaves keeps its own elements: they are moved (not copied) into a layer drawn
// where they were, and the new page is drawn into the panel's own tools and body.
export function pager({ root, parts }) {
  let ghost = null;      // the page that is leaving: { el, depth }
  let depth = 0;         // the page in the panel's own elements
  let kind = 'push';
  let track = null;

  const W = () => root.clientWidth || 1;
  const H = () => parts().reduce((h, p) => h + (p.hidden ? 0 : p.offsetHeight), 0) || 1;

  function look(k, d) {
    if (kind === 'push') {
      const x = k >= d ? (k - d) * W() : (k - d) * W() * 0.3;
      const o = k >= d ? 1 : Math.max(0, 1 - (d - k));
      return { transform: Math.abs(x) < 0.01 ? 'none' : `translate3d(${x.toFixed(2)}px, 0, 0)`, opacity: o >= 1 ? 1 : o.toFixed(3) };
    }
    // cover: the deeper page comes up from below over the shallower, which dims a little.
    const y = k >= d ? (k - d) * H() : 0;
    const o = k >= d ? 1 : Math.max(0.35, 1 - (d - k) * 0.65);
    return { transform: Math.abs(y) < 0.01 ? 'none' : `translate3d(0, ${y.toFixed(2)}px, 0)`, opacity: o >= 1 ? 1 : o.toFixed(3) };
  }
  const render = (d) => {
    const out = parts().map((p) => [p, look(depth, d)]);
    if (ghost) out.push([ghost.el, look(ghost.depth, d)]);
    return out;
  };

  function done() {
    ghost?.el.remove();
    ghost = null;
    root.classList.remove('paging', 'paging-push', 'paging-cover', 'paging-under');
    for (const p of parts()) { p.style.transform = ''; p.style.opacity = ''; }
    depth = 0;
    track = null;
  }

  // Before the panel draws the new page: the page on screen is set aside. dir +1 deeper
  // (forward, or a cover), -1 back up. Returns go(), to call once the new page is drawn (or
  // at once: content that arrives later appears in the moving page).
  function begin(how, dir) {
    if (duration('medium') <= 0 || !canAnimate(root)) { done(); return () => {}; }
    let d = 0, v = 0;
    if (track?.running) { d = track.value; v = track.velocity; track.stop(); }
    if (how !== kind && track) { done(); d = 0; v = 0; }
    kind = how;
    // The page in the panel's elements becomes the leaving page; a page that was already leaving
    // goes now (the new page is drawn in its place, or it was out of sight).
    const from = track ? depth : 0;
    if (!track) d = 0;
    ghost?.el.remove();
    ghost = { el: setAside(), depth: from };
    depth = from + dir;
    root.classList.add('paging', `paging-${how}`);
    root.classList.toggle('paging-under', dir < 0); // the leaving page is drawn over the new one
    track = progressTrack({ value: d, render });
    track.set(d);
    const mine = track;
    return () => {
      if (track !== mine) return;
      track.to(depth, { dur: dir > 0 ? 'medium' : (how === 'cover' ? 'fast' : 'medium'), velocity: v, onRest: () => { if (track === mine) done(); } });
    };
  }

  // The panel's tools and body as they are now, moved into a layer drawn exactly where they
  // were (scroll positions kept), which takes no pointer and is not read out.
  function setAside() {
    const layer = document.createElement('div');
    layer.className = 'files-ghost';
    layer.setAttribute('aria-hidden', 'true');
    layer.inert = true;
    const rr = root.getBoundingClientRect();
    let top = Infinity, bottom = 0;
    for (const p of parts()) {
      if (p.hidden) continue;
      const r = p.getBoundingClientRect();
      top = Math.min(top, r.top); bottom = Math.max(bottom, r.bottom);
    }
    if (top === Infinity) { top = rr.top; bottom = rr.bottom; }
    Object.assign(layer.style, { top: `${top - rr.top - root.clientTop}px`, height: `${bottom - top}px` });
    for (const p of parts()) {
      if (p.hidden) continue;
      const copy = document.createElement(p.tagName);
      copy.className = p.className;
      const sx = p.scrollLeft, sy = p.scrollTop;
      copy.append(...p.childNodes);
      layer.append(copy);
      copy._scroll = [sx, sy];
    }
    root.append(layer);
    for (const c of layer.children) { [c.scrollLeft, c.scrollTop] = c._scroll; }
    for (const p of parts()) for (const a of p.getAnimations()) a.cancel();
    return layer;
  }

  // moving: from begin() until the new page has arrived.
  return { begin, get moving() { return !!track; }, finish: () => { if (track?.running) track.finish(); else if (track) done(); } };
}

// ---------------------------------------------------------------- the save button

// Progress on the button itself: a fill that grows from its left edge while the save is on its
// way (fast at first, then ever slower, never quite full), then fills, and the label turns
// into a tick. It goes back to how it was on failure.
export function saveProgress(btn) {
  const fill = document.createElement('span');
  fill.className = 'fsave-fill';
  fill.setAttribute('aria-hidden', 'true');
  btn.prepend(fill);
  btn.classList.add('saving');
  btn.setAttribute('aria-busy', 'true');
  const slow = duration('slow');
  let grow = null;
  if (slow > 0 && canAnimate(fill)) {
    grow = fill.animate([
      { transform: 'scaleX(0)' }, { transform: 'scaleX(0.6)', offset: 0.15 }, { transform: 'scaleX(0.85)', offset: 0.45 }, { transform: 'scaleX(0.92)' },
    ], { duration: slow * 12, easing: easing('arrive'), fill: 'forwards' });
  } else fill.style.transform = 'scaleX(0.6)';
  const label = btn.querySelector('.fsave-label');
  return {
    // Saved: full, and a tick in place of the word.
    done() {
      const from = getComputedStyle(fill).transform;
      grow?.cancel();
      fill.style.transform = 'none';
      if (duration('fast') > 0 && canAnimate(fill)) fill.animate([{ transform: from === 'none' ? 'scaleX(0)' : from }, { transform: 'none' }], { duration: duration('fast'), easing: easing('arrive') });
      btn.classList.add('saved');
      btn.removeAttribute('aria-busy');
      btn.setAttribute('aria-label', 'Saved');
      const tick = btn.querySelector('.fsave-tick');
      if (tick && duration('medium') > 0 && canAnimate(tick)) {
        tick.animate([{ opacity: 0, transform: 'scale(0.4)' }, { opacity: 1, transform: 'none' }], { duration: duration('medium'), easing: easing('spring') });
        label?.animate([{ opacity: 1 }, { opacity: 0 }], { duration: duration('fast'), easing: easing('leave'), fill: 'forwards' });
      }
    },
    // Not saved: as it was.
    fail() {
      grow?.cancel();
      btn.classList.remove('saving');
      btn.removeAttribute('aria-busy');
      if (duration('fast') > 0 && canAnimate(fill)) fill.animate([{ opacity: 1 }, { opacity: 0 }], { duration: duration('fast'), easing: easing('leave'), fill: 'forwards' }).finished.then(() => fill.remove(), () => fill.remove());
      else fill.remove();
    },
  };
}

// ---------------------------------------------------------------- the edit banner

// Slides down from under the tools and fades in; a change of kind cross-fades its colour.
export function bannerIn(b) {
  const ms = duration('medium');
  if (ms <= 0 || !canAnimate(b)) return;
  b.animate([{ transform: 'translate3d(0, -100%, 0)', opacity: 0 }, { transform: 'none', opacity: 1 }], { duration: ms, easing: easing('spring') });
}
