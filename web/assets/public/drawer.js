// The phone drawer (SPEC-0013, pass 3): the sidebar on a narrow screen follows the finger. It
// comes from the left, or from the right with the sessions set there (places.js), and
// everything below is mirrored for that side. It can be dragged open from its edge and
// dragged or flicked closed, the scrim's darkness
// tied to where it is; let go part-way, it is judged by where the flick was heading and
// settles on the spring with the finger's speed. A tap on the title still opens it and a tap
// on the scrim still closes it, on the same spring. On a wide screen it is not a drawer and
// nothing here touches it.
//
// Telling a drag for the drawer from everything else a finger does there:
//   - Opening starts only from a touch in the edge zone (EDGE px in from the app's own edge on
//     the drawer's side, inside the safe area), and only once the finger has moved SLOP px and
//     more sideways (away from that edge) than up or down. Anything else (a vertical scroll of the
//     terminal or the list, a tap, a long press that becomes a text selection) is left
//     alone, and the drawer never moves for it.
//   - The very edge of the screen belongs to the browser where it has a back swipe. Whoever
//     gets a touch first keeps it: if the browser takes it, the drawer gets a cancel and goes
//     back to where it was.
//   - A long press is not a drag: a finger that has not moved after HOLD ms never opens it.
//     Nor does a touch while text is selected (the selection's handles are near the edge).
//   - The key bar's own sideways scroll, and anything over the app (sheets, the menu, the
//     files panel, the text view), are never an edge.
//   - Closing starts from a sideways drag anywhere on the open drawer or the scrim. The
//     session list keeps its own vertical scroll: the drawer is touch-action pan-y, so a
//     sideways drag never scrolls it and a vertical one never moves the drawer.
// All listeners are passive pointer listeners on the document, and none does any work while
// the terminal scrolls: the browser takes a vertical pan for itself and cancels the pointer.

import * as motion from './motion.js';
import { letGo, dropClickAt } from './press.js';

export const EDGE = 24;       // px: the edge zone a drag opens the drawer from
const SLOP = 10;              // px before a drag has a direction
const HOLD = 400;             // ms: a finger still for this long is a long press, not a drag
const HIDE_SHADOW = 16;       // px past its width when closed, so its shadow is out of sight
const NOT_AN_EDGE = '#keybar, .sheet-wrap, #menu, #files, #textview, #paste-chip, #notice button';

// opts:
//   panel, scrim     the drawer and the dimming beside it
//   active()         whether it is a drawer now (a narrow screen)
//   onActiveChange   (fn) => subscribe to active() changing
//   left()           the x of the app's left edge on screen (default 0)
//   right()          the x of the app's right edge on screen (default the window's width)
//   side()           'left' or 'right': the edge it comes from (default left)
//   requestOpen({ velocity }), requestClose({ velocity }): a drag has decided; the owner
//                    opens or closes it (and calls open or close here)
//   onDragStart()    a drag to open it has begun (the owner may refresh what it shows)
export function createDrawer(opts) {
  const { panel, scrim, active } = opts;
  const leftOf = opts.left || (() => 0);
  const rightOf = opts.right || (() => window.innerWidth);
  // +1 when it comes from the left (closed is to the left, at a negative x), -1 from the right.
  let sign = 1;
  const readSide = () => { sign = opts.side?.() === 'right' ? -1 : 1; };
  readSide();
  let isOpen = false;
  let width = 300;
  let drag = null; // a finger on it: { id, x0, y0, t0, from: 'edge' | 'drawer', on, base, lockX }

  const closedAt = () => -sign * (width + HIDE_SHADOW);
  const render = (x) => [
    [panel, { transform: `translate3d(${x.toFixed(2)}px, 0, 0)` }],
    [scrim, { opacity: Math.min(1, Math.max(0, 1 - x / closedAt())).toFixed(3) }],
  ];
  const measure = () => { width = panel.offsetWidth || width; };
  measure();
  const track = motion.springTrack({ value: closedAt(), render: (x) => (active() ? render(x) : []) });

  function restClosed() {
    if (isOpen || drag?.on) return;
    scrim.hidden = true;
    scrim.classList.remove('leaving');
  }
  // Closed, or on its way out, the drawer takes no focus and is not read out: Tab never
  // lands on a button off the screen.
  const setInert = (on) => { if (panel.inert !== on) panel.inert = on; };
  function open({ velocity } = {}) {
    if (!active()) { isOpen = true; return; }
    isOpen = true;
    setInert(false);
    measure();
    scrim.hidden = false;
    scrim.classList.remove('leaving');
    track.to(0, { velocity });
  }
  function close({ velocity } = {}) {
    isOpen = false;
    if (!active()) return;
    setInert(true);
    measure();
    scrim.classList.add('leaving');   // taps go through to the app at once
    track.to(closedAt(), { velocity, config: motion.springConfig({ leaving: true }), onRest: restClosed });
  }

  // Crossing the breakpoint: no motion. On a wide screen the sidebar is in the layout, as
  // the stylesheet says; back on a narrow one it is where its state says, at once.
  function sync() {
    drag = null;
    readSide();
    if (active()) {
      measure();
      track.set(isOpen ? 0 : closedAt());
      scrim.hidden = !isOpen;
      setInert(!isOpen);
    } else {
      setInert(false);
      track.set(0);
      panel.style.transform = '';
      scrim.style.opacity = '';
      scrim.hidden = true;
    }
  }
  opts.onActiveChange?.(sync);
  sync();

  // ---- the finger

  const vt = new motion.VelocityTracker();

  document.addEventListener('pointerdown', (e) => {
    if (!active() || drag || !e.isPrimary) return;
    if (e.pointerType === 'mouse') return;
    const t = e.target;
    let from = null;
    if (isOpen || track.running) {
      if (panel.contains(t) || t === scrim) from = 'drawer';
    }
    if (!from && !isOpen) {
      const inZone = sign > 0 ? e.clientX - leftOf() <= EDGE : rightOf() - e.clientX <= EDGE;
      const sel = window.getSelection?.();
      if (inZone && !t.closest?.(NOT_AN_EDGE) && !(sel && !sel.isCollapsed)) from = 'edge';
    }
    if (!from) return;
    // A finger on the drawer while it moves stops it there, as a hand would.
    const caught = from === 'drawer' && track.running;
    if (caught) track.stop();
    drag = { id: e.pointerId, x0: e.clientX, y0: e.clientY, t0: e.timeStamp, from, on: false, caught };
  }, { passive: true, capture: true });

  document.addEventListener('pointermove', (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    if (!drag.on) {
      const dx = e.clientX - drag.x0, dy = e.clientY - drag.y0;
      if (Math.hypot(dx, dy) < SLOP) {
        if (drag.from === 'edge' && e.timeStamp - drag.t0 > HOLD) drag = null; // a long press
        return;
      }
      const sideways = Math.abs(dx) > Math.abs(dy);
      if (!sideways || (drag.from === 'edge' && (dx * sign < 0 || e.timeStamp - drag.t0 > HOLD))) { resume(drag); drag = null; return; }
      measure();
      drag.on = true;
      drag.lockX = e.clientX;
      drag.base = track.value;
      track.set(drag.base);           // caught, even mid-flight
      scrim.hidden = false;
      scrim.classList.remove('leaving');
      panel.classList.add('dragging');
      setInert(false);
      vt.reset();
      vt.add(e.timeStamp, drag.base);
      // Opening, the owner may freshen what the drawer will show (the session list, which it
      // draws anew). Never while a finger is on that list: the row under it would be
      // replaced, and with it the target of the finger's events, so the drawer itself keeps
      // the pointer for the rest of the drag.
      if (drag.from === 'edge') opts.onDragStart?.();
      else { try { panel.setPointerCapture(e.pointerId); } catch {} }
      letGo();
    }
    // Every point the finger passed feeds the speed; only the last is drawn.
    const co = e.getCoalescedEvents?.();
    let x = 0;
    for (const ev of co?.length ? co : [e]) {
      // In the drawer's own direction: positive is further open.
      let o = sign * (drag.base + (ev.clientX - drag.lockX));
      if (o > 0) o = motion.rubberband(o, width);          // past fully open, it gives
      o = Math.max(-(width + HIDE_SHADOW), o);
      x = sign * o;
      vt.add(ev.timeStamp, x);
    }
    track.set(x);
  }, { passive: true, capture: true });

  const release = (e) => {
    if (!drag || e.pointerId !== drag.id) return;
    const d = drag;
    drag = null;
    if (!d.on) { resume(d); return; }
    panel.classList.remove('dragging');
    dropClickAt(e);
    const cancelled = e.type === 'pointercancel';
    const velocity = cancelled ? 0 : vt.velocity(e.timeStamp);
    const x = track.value;
    // Judged by where the flick was heading: the side nearer to where it would have stopped.
    const wantOpen = sign * (x + motion.project(velocity)) > -(width + HIDE_SHADOW) / 2;
    if (wantOpen) {
      if (isOpen) open({ velocity }); else opts.requestOpen?.({ velocity });
    } else if (isOpen) {
      opts.requestClose?.({ velocity });
    } else {
      close({ velocity });
    }
  };
  // Caught, then let go without a drag (a tap, or a scroll of the list): it carries on.
  function resume(d) { if (d?.caught) { if (isOpen) open(); else close(); } }
  document.addEventListener('pointerup', release, { passive: true, capture: true });
  document.addEventListener('pointercancel', release, { passive: true, capture: true });

  return {
    open, close, sync,
    get open_() { return isOpen; },
    // On screen at all: open, or still moving (closing), or under a finger.
    get visible() { return active() && (isOpen || track.running || !!drag?.on); },
    get value() { return track.value; },
    get closedAt() { return closedAt(); },
    get dragging() { return !!drag?.on; },
    track,
  };
}
