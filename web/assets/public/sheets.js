// Sheets (SPEC-0013, pass 2): how the new-session and settings sheets, the paste chip and the
// files panel on a phone arrive, leave and follow a finger. This module owns their motion
// only; what is in them, and what opening and closing them means, stays with their modules.
//
// A sheet has a form, chosen by the screen:
//   bottom  (a phone) it rises from the bottom edge with the scrim fading in, drops back out
//           faster, and can be dragged down to dismiss, the scrim's darkness tied to where it
//           is. Pulled up past its place it gives on a rubber band. Released, it is judged by
//           where the flick was heading, and settles on the spring with the finger's speed.
//   centre  (a wide screen) a dialog: it scales and fades in, a little from the side of the
//           control that opened it, and out again faster. No drag.
//   none    no motion of its own (the files panel beside the terminal on a wide screen).
//
// Everything moves on the compositor (motion.springTrack), so it holds its frames while the
// terminal is printing. Nothing here changes the terminal's room: a sheet lies over the app.
// When the on-screen keyboard comes or goes while a sheet is up, the sheet's place changes
// with the visible area; it is carried from where it was to its new place on the spring
// instead of jumping.

import * as motion from './motion.js';
import { letGo, dropClickAt } from './press.js';

const SLOP = 8;              // px before a drag is told from a tap and given a direction
const NO_DRAG = 'input, textarea, select, .stop-slider, [data-no-sheet-drag]';

// opts:
//   wrap      the element shown and hidden with `hidden` (holds the scrim and the sheet, or is
//             the sheet itself)
//   sheet     the element that moves
//   scrim     the dimming behind it (optional), faded with it
//   form()    'bottom' | 'centre' | 'none', asked each time it opens and on each layout change
//   scroller  the element inside that scrolls, if any: a dismiss drag starts only when it is
//             scrolled to the top
//   dragFrom  where a drag may start: an element or several (default: the whole sheet). Its
//             touchmove listener is not passive, so it should not hold a large scroller that
//             could do without it
//   handle    where a mouse may drag it from (the grab handle)
//   noDrag    a selector inside dragFrom where a drag never starts (fields, the slider)
//   extent()  how far down it goes to be out of sight (default: from its top to the bottom of
//             what holds it)
//   requestClose({ velocity })  dragged away or flicked: the owner closes it (and calls close)
//   modal()   whether Tab is kept inside it while it is open (default: yes, unless its form is
//             'none'). A sheet that leaves the app usable beside it says no.
//
// Keyboard (GAP-0015): while a modal sheet is open, Tab and Shift+Tab go round its own
// controls and never reach what is behind it (nor the terminal, where Tab would complete).
// When it closes, focus goes back to the control that had it when it opened, if a keyboard
// had put it there (:focus-visible) and it is not a text field: never the terminal or a
// field, which would bring a phone's keyboard up. An owner that places the focus itself
// after hide() (app.js restoreFocus) has the last word.
export function createSheet(opts) {
  const { wrap, sheet, scrim = null, scroller = null, form = () => 'bottom' } = opts;
  const dragFrom = [].concat(opts.dragFrom || sheet);
  const noDrag = opts.noDrag ?? NO_DRAG;
  const modal = opts.modal || (() => shape !== 'none');
  const extentOf = opts.extent || (() => {
    const parent = sheet.offsetParent;
    return parent ? parent.clientHeight - sheet.offsetTop : sheet.offsetHeight;
  });

  let shape = 'none';        // the form it is drawn in now
  let open = false;          // where it is heading
  let extent = 1;            // bottom: px from its place to out of sight
  let origin = null;         // centre: where it grows from
  let lastTop = null;        // bottom: its place on the page, to follow keyboard changes
  let returnTo = null;       // where the focus goes back to when it closes (see above)
  const me = { sheet, trapping: () => open && !wrap.hidden && modal() };
  const scrimSeparate = scrim && !wrap.contains(scrim);

  // value: bottom, px down from its place (0 in place, extent gone); centre, 0 in place and
  // 100 gone.
  const render = (v) => {
    const out = [];
    if (shape === 'bottom') {
      out.push([sheet, { transform: v ? `translate3d(0, ${v.toFixed(2)}px, 0)` : 'none' }]);
      if (scrim) out.push([scrim, { opacity: Math.min(1, Math.max(0, 1 - v / extent)).toFixed(3) }]);
    } else if (shape === 'centre') {
      const p = Math.min(1, Math.max(0, 1 - v / 100)); // 1 shown
      const q = 1 - v / 100;                             // may pass 1 a little on the spring
      out.push([sheet, {
        transform: v ? `translateY(${((1 - q) * 8).toFixed(2)}px) scale(${(0.96 + 0.04 * q).toFixed(4)})` : 'none',
        opacity: p.toFixed(3),
      }]);
      if (scrim) out.push([scrim, { opacity: p.toFixed(3) }]);
    }
    return out;
  };
  const track = motion.springTrack({ value: 0, render });
  const gone = () => (shape === 'bottom' ? extent : 100);

  function clearLook() {
    track.set(0);
    sheet.style.transform = sheet.style.opacity = sheet.style.transformOrigin = '';
    if (scrim) scrim.style.opacity = '';
  }

  function layTop() {
    const r = (sheet.offsetParent || document.body).getBoundingClientRect();
    return r.top + sheet.offsetTop;
  }

  // Shown: the sheet starts out of sight (or, already moving, from where it is).
  function show({ from } = {}) {
    const wasGone = wrap.hidden;
    if (!open) {
      open = true;
      wrap.classList.remove('leaving');
      wrap.inert = false;
      raise(me);
    }
    if (wasGone) {
      returnTo = focusReturnFrom(document.activeElement, wrap);
      wrap.hidden = false;
      raise(me);
      if (scrimSeparate) { scrim.hidden = false; scrim.classList.remove('leaving'); }
      shape = form();
      if (shape === 'bottom') { extent = Math.max(1, extentOf()); lastTop = layTop(); }
      if (shape === 'centre') {
        origin = originFrom(from);
        sheet.style.transformOrigin = origin || '';
      }
      if (shape === 'none') { clearLook(); return; }
      track.set(gone());
    } else if (scrimSeparate) {
      scrim.hidden = false;
      scrim.classList.remove('leaving');
    }
    track.to(0, { onRest: settled });
    // Opened from the keyboard: the focus goes in, to its first control (an owner that
    // focuses a field of its own after show() moves it on from there).
    if (returnTo && modal() && !sheet.contains(document.activeElement)) tabStops(sheet)[0]?.focus({ preventScroll: true });
  }

  // Hidden: drops out (faster), carrying a finger's speed if it was flicked away.
  function hide({ velocity } = {}) {
    if (!open && wrap.hidden) return;
    open = false;
    wrap.classList.add('leaving');
    if (scrimSeparate) scrim.classList.add('leaving');
    lower(me);
    const hadFocus = wrap.contains(document.activeElement);
    if (hadFocus) document.activeElement.blur();
    wrap.inert = true;
    const back = returnTo;
    returnTo = null;
    const a = document.activeElement;
    if (back && (hadFocus || !a || a === document.body)) {
      const give = () => { if (back.isConnected && !back.closest('[inert], [hidden]')) back.focus({ preventScroll: true }); };
      give();
      // A control busy with what it asked (disabled until the answer) takes it a moment later.
      if (document.activeElement !== back) setTimeout(() => { const now = document.activeElement; if (!now || now === document.body) give(); });
    }
    if (shape === 'none' || wrap.hidden) { finish(); return; }
    if (shape === 'bottom') extent = Math.max(1, extentOf());
    track.to(gone(), { velocity, config: motion.springConfig({ leaving: true }), onRest: finish });
  }
  function finish() {
    if (open) return;
    wrap.hidden = true;
    if (scrimSeparate) scrim.hidden = true;
    wrap.classList.remove('leaving');
    if (scrimSeparate) scrim.classList.remove('leaving');
    clearLook();
    opts.onHidden?.();
  }
  function settled() { if (open && shape === 'bottom') lastTop = layTop(); }

  // Where a centred dialog grows from: a little from the side of what opened it.
  function originFrom(el) {
    if (!el?.getBoundingClientRect) return null;
    const r = el.getBoundingClientRect();
    const s = { left: sheet.offsetLeft + (sheet.offsetParent?.getBoundingClientRect().left || 0), top: sheet.offsetTop + (sheet.offsetParent?.getBoundingClientRect().top || 0) };
    return `${Math.round(r.left + r.width / 2 - s.left)}px ${Math.round(r.top + r.height / 2 - s.top)}px`;
  }

  // ---- the page changed under it (the keyboard, a turn of the phone)

  function relayout() {
    if (wrap.hidden) return;
    const now = form();
    if (now !== shape) {
      // Another form: in place at once, in the new one.
      clearLook();
      shape = now;
      if (shape === 'bottom') { extent = Math.max(1, extentOf()); lastTop = layTop(); }
      if (!open) { finish(); return; }
      track.set(0);
      return;
    }
    if (shape !== 'bottom') return;
    const top = layTop();
    const moved = lastTop == null ? 0 : top - lastTop;
    lastTop = top;
    extent = Math.max(1, extentOf());
    if (Math.abs(moved) < 0.5 || drag?.on) return;
    // Stay where it was on the screen, then go to the new place from there, at its speed.
    const v = track.velocity, at = track.value - moved;
    track.set(at);
    if (open) track.to(0, { velocity: v, onRest: settled });
    else track.to(gone(), { velocity: v, config: motion.springConfig({ leaving: true }), onRest: finish });
  }
  let relayoutRaf = 0;
  const relayoutSoon = () => { if (!relayoutRaf) relayoutRaf = requestAnimationFrame(() => { relayoutRaf = 0; relayout(); }); };
  window.visualViewport?.addEventListener('resize', relayoutSoon);
  window.addEventListener('resize', relayoutSoon);

  // ---- dragging it down

  const vt = new motion.VelocityTracker();
  let drag = null; // { y0, x0, base, lockY, on, dir, atTop, caught }
  const canDrag = () => shape === 'bottom' && open;

  function begin(x, y, t, target) {
    if (!canDrag() || (noDrag && target.closest?.(noDrag))) return false;
    const caught = track.running;
    if (caught) track.stop();      // a moving sheet stops under the finger
    drag = { x0: x, y0: y, base: track.value, lockY: y, on: false, dir: null, atTop: !scroller || scroller.scrollTop <= 0, caught };
    vt.reset();
    vt.add(t, drag.base);
    return true;
  }
  // Returns true while the sheet has the drag (so the caller stops the page scrolling).
  function move(x, y, t, draw = true) {
    if (!drag || drag.dir === 'none') return false;
    if (!drag.dir) {
      const dx = x - drag.x0, dy = y - drag.y0;
      if (Math.hypot(dx, dy) < SLOP) return false;
      const scrollable = scroller && scroller.scrollHeight > scroller.clientHeight + 1;
      if (Math.abs(dy) > Math.abs(dx) && ((dy > 0 && drag.atTop) || (dy < 0 && !scrollable))) {
        drag.dir = 'y';
        drag.on = true;
        drag.lockY = y;
        wrap.classList.add('dragging');
        letGo();
      } else {
        drag.dir = 'none';
        if (drag.caught) { drag.caught = false; track.to(open ? 0 : gone(), { onRest: open ? settled : finish }); }
        return false;
      }
    }
    let v = drag.base + (y - drag.lockY);
    if (v < 0) v = motion.rubberband(v, extent);
    if (draw) track.set(v);
    vt.add(t, v);
    return true;
  }
  function end(t, cancelled = false) {
    const d = drag;
    drag = null;
    if (!d) return false;
    wrap.classList.remove('dragging');
    if (!d.on) {
      if (d.caught) track.to(open ? 0 : gone(), { onRest: open ? settled : finish });
      return false;
    }
    const velocity = cancelled ? 0 : vt.velocity(t);
    const at = track.value;
    // Judged by where it was heading, not only where the finger let go.
    const away = at + motion.project(velocity) > extent * 0.5 && (velocity > -50 || at > extent * 0.5);
    if (away && !cancelled) { opts.requestClose?.({ velocity }); if (open) track.to(0, { velocity, onRest: settled }); }
    else track.to(0, { velocity, onRest: settled });
    return true;
  }

  // A finger anywhere on it (a mouse or pen by its handle only), followed by pointer events
  // on the sheet alone, never on the terminal. Once the sheet has the drag, the page must not
  // also scroll or bounce under it: touchmove, which comes after the pointer move, is
  // cancelled then. That one listener is not passive; it does nothing else.
  //
  // CSS cannot do this alone. Pulled down at its top, a scroller with overscroll-behavior:
  // contain and touch-action: pan-y still takes the gesture (the browser cancels the pointer
  // and the sheet stops under the finger), and touch-action is fixed when the finger goes
  // down, so it cannot change once the direction is known. touch-action: pan-down at the
  // top would do it in Chromium, but WebKit has no one-way pan values, and none at the top
  // would stop the content scrolling up from there. Measured in Chromium with real touch.
  let pid = null;
  const handle = opts.handle;
  const onDown = (e) => {
    if (pid != null || !e.isPrimary) return;
    if (e.pointerType !== 'touch' && (e.button !== 0 || !handle?.contains(e.target))) return;
    if (!begin(e.clientX, e.clientY, e.timeStamp, e.target)) return;
    pid = e.pointerId;
    if (e.pointerType !== 'touch') e.target.setPointerCapture?.(e.pointerId);
  };
  const onMove = (e) => {
    if (e.pointerId !== pid) return;
    // Every point the finger passed feeds the speed; only the last is drawn.
    const co = e.getCoalescedEvents?.();
    const evs = co?.length ? co : [e];
    evs.forEach((ev, i) => move(ev.clientX, ev.clientY, ev.timeStamp, i === evs.length - 1));
  };
  const onUp = (e) => {
    if (e.pointerId !== pid) return;
    pid = null;
    if (end(e.timeStamp, e.type === 'pointercancel')) dropClickAt(e);
  };
  const areas = handle && !dragFrom.some((a) => a.contains(handle)) ? [...dragFrom, handle] : dragFrom;
  for (const area of areas) {
    area.addEventListener('pointerdown', onDown, { passive: true });
    area.addEventListener('pointermove', onMove, { passive: true });
    area.addEventListener('pointerup', onUp, { passive: true });
    area.addEventListener('pointercancel', onUp, { passive: true });
    area.addEventListener('touchmove', (e) => { if (drag?.on && e.cancelable) e.preventDefault(); }, { passive: false });
  }

  return {
    show, hide,
    get open() { return open; },
    get form() { return shape; },
    get value() { return track.value; },
    get extent() { return extent; },
    relayout,
    track,
  };
}

// The open sheets, the last opened on top. Only the top modal one keeps Tab.
const stack = [];
const raise = (s) => { lower(s); stack.push(s); };
const lower = (s) => { const i = stack.indexOf(s); if (i >= 0) stack.splice(i, 1); };
// Capture on window: before the terminal (or anything behind) sees the key.
addEventListener('keydown', (e) => {
  if (e.key !== 'Tab' || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
  const top = [...stack].reverse().find((s) => s.trapping());
  if (!top) return;
  e.preventDefault();
  e.stopImmediatePropagation();
  const stops = tabStops(top.sheet);
  if (!stops.length) return;
  const a = document.activeElement;
  let i = stops.indexOf(a);
  // The focus on something inside that is not a stop (a heading the settings' jump list
  // moved it to): Tab goes on from where it is.
  if (i < 0 && a && a !== top.sheet && top.sheet.contains(a)) {
    const after = stops.findIndex((n) => a.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_FOLLOWING);
    const next = after < 0 ? stops.length : after;
    i = (e.shiftKey ? next : next - 1 + stops.length) % stops.length;
  }
  const to = i < 0 ? stops[e.shiftKey ? stops.length - 1 : 0] : stops[(i + (e.shiftKey ? -1 : 1) + stops.length) % stops.length];
  to.focus();
}, true);

// The controls Tab stops at inside el, in order: focusable, shown, not turned off. (No
// positive tabindex is used anywhere in the app.)
const FOCUSABLE = 'a[href], button, input:not([type="hidden"]), select, textarea, [tabindex], [contenteditable="true"]';
export function tabStops(el) {
  const out = [];
  for (const n of el.querySelectorAll(FOCUSABLE)) {
    if (n.disabled || n.tabIndex < 0 || n.closest('[inert], [hidden]')) continue;
    // A radio group is one stop: its checked choice, else its first.
    if (n.type === 'radio' && n.name) {
      const group = [...el.querySelectorAll(`input[type="radio"][name="${CSS.escape(n.name)}"]`)];
      if (n !== (group.find((r) => r.checked) || group[0])) continue;
    }
    if (!n.getClientRects().length || getComputedStyle(n).visibility === 'hidden') continue;
    out.push(n);
  }
  return out;
}

// What to give the focus back to when a sheet closes: a control a keyboard had put the
// focus on, outside the sheet, and not a text field (the terminal's included): focusing one
// of those again would bring up a phone's keyboard.
function focusReturnFrom(a, wrap) {
  if (!a || a === document.body || wrap.contains(a)) return null;
  if (a.matches('input, textarea, select, [contenteditable="true"], [contenteditable=""]')) return null;
  try { if (!a.matches(':focus-visible')) return null; } catch { return null; }
  return a;
}
