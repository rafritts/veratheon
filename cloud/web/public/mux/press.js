// Pressing things (SPEC-0013): one mechanism for the pressed state of every button in the
// app, the haptic tick, and the sliding highlight of segmented choices. (The stepper's
// number ticks with flip.js tick, like every other count.)
//
// The pressed state. A pointer that goes down on something pressable puts .pressed on it in
// the same event, so the next frame shows it: the stylesheet gives it a pressed surface at
// once and a slight scale down (style.css, "Pressed"), and springs it back when the class
// goes. Sliding the finger off cancels the same way, and the click that would have followed
// is dropped; sliding back on presses again. Nothing here waits, prevents a default, or
// takes focus: the listeners are passive, and the click still comes from the browser. The
// key bar draws its own .pressed (it repeats held keys), so it is left alone here, as is
// anything inside [data-press="own"].

import * as settings from './settings.js';
import { glide } from './motion.js';

const PRESSABLE = 'button, a[href], [role="button"], .sess, .choices label, .sb-win';
// How far outside its box a finger may wander and still be pressing it.
const SLOP = 12;

let pressed = null; // { el, id, rect, inside }
let dropClick = null; // { el, until } or, after a drag, { x, y, until }

function target(e) {
  if (e.button > 0) return null;
  const el = e.target.closest?.(PRESSABLE);
  if (!el || el.disabled || el.getAttribute('aria-disabled') === 'true') return null;
  if (el.closest('[data-press="own"], [data-press="none"]')) return null;
  if (el.matches('.choices label') && el.querySelector('input:disabled')) return null;
  return el;
}

const set = (el, on) => el.classList.toggle('pressed', on);

function onDown(e) {
  if (pressed) end(false);
  const el = target(e);
  if (!el) return;
  dropClick = null;
  pressed = { el, id: e.pointerId, rect: el.getBoundingClientRect(), inside: true };
  set(el, true);
  addEventListener('pointermove', onMove, { passive: true, capture: true });
}

const within = (r, x, y) => x >= r.left - SLOP && x <= r.right + SLOP && y >= r.top - SLOP && y <= r.bottom + SLOP;

function onMove(e) {
  if (!pressed || e.pointerId !== pressed.id) return;
  const inside = within(pressed.rect, e.clientX, e.clientY);
  if (inside === pressed.inside) return;
  pressed.inside = inside;
  set(pressed.el, inside);
}

function onUp(e) {
  if (!pressed || e.pointerId !== pressed.id) return;
  const inside = within(pressed.rect, e.clientX, e.clientY);
  // Let go outside: no action. (A mouse's click already goes elsewhere; a finger's, held by
  // the button, would not.)
  if (!inside) dropClick = { el: pressed.el, until: performance.now() + 600 };
  end();
}

function end() {
  if (!pressed) return;
  set(pressed.el, false);
  pressed = null;
  removeEventListener('pointermove', onMove, { capture: true });
}

function onClick(e) {
  if (!dropClick) return;
  const d = dropClick;
  dropClick = null;
  if (performance.now() > d.until) return;
  if (d.el ? !d.el.contains(e.target) : Math.hypot(e.clientX - d.x, e.clientY - d.y) > 6) return;
  e.preventDefault();
  e.stopImmediatePropagation();
}

// A drag that has taken the pointer (a sheet, the drawer: sheets.js, drawer.js). When it
// starts, whatever the finger went down on is no longer being pressed, and springs back
// (`letGo`). When the finger lifts, the browser may call that a click on whatever is under
// it; it is not a tap, so a click right there, straight after, is dropped (`dropClickAt`,
// with the pointerup). Both go through the one press state above, so nothing is left
// pressed and only that one click is dropped.
export function letGo() { end(); }
export function dropClickAt(up) {
  dropClick = { x: up.clientX, y: up.clientY, until: performance.now() + 100 };
}

let started = false;
export function initPress() {
  if (started) return;
  started = true;
  addEventListener('pointerdown', onDown, { passive: true, capture: true });
  addEventListener('pointerup', onUp, { passive: true, capture: true });
  addEventListener('pointercancel', () => end(), { passive: true, capture: true });
  addEventListener('click', onClick, true);
  // A switch ticks under the finger as it changes.
  addEventListener('click', (e) => { if (e.isTrusted && e.target.closest?.('[role="switch"]')) haptic(); }, { passive: true });
  // The page hidden mid-press (app switch): let go.
  document.addEventListener('visibilitychange', () => end());
}

// ---------------------------------------------------------------- haptics

// A light tick, where the device offers one and the Haptics setting is on: a short
// vibration where the browser has it, and on iOS the tick a switch control gives when it
// flips (a switch that is never shown, so nothing on the page moves or takes focus).
const iosSwitch = typeof document !== 'undefined' && 'switch' in document.createElement('input');
const coarse = () => typeof matchMedia === 'function' && matchMedia('(pointer: coarse)').matches;
export const hapticsSupported = () => coarse() && (typeof navigator.vibrate === 'function' || iosSwitch);

export function haptic() {
  if (!settings.get('haptics') || !hapticsSupported()) return;
  if (typeof navigator.vibrate === 'function') {
    try { navigator.vibrate(8); } catch {}
    return;
  }
  const label = document.createElement('label');
  label.setAttribute('aria-hidden', 'true');
  label.style.display = 'none';
  const input = document.createElement('input');
  input.type = 'checkbox';
  input.setAttribute('switch', '');
  label.append(input);
  document.head.append(label);
  label.click();
  label.remove();
}

// ---------------------------------------------------------------- segmented choices

// A segmented control's highlight is one element that slides from the old choice to the
// new, rather than each choice lighting on its own. The choice is still marked .on, and the
// control keeps working without this; once the highlight is placed, .seg-ready hands the
// look of .on to it. It follows .on wherever it moves, and the control's size. `from` (a
// rect from segmentedRect, taken before a control was replaced by a new one in the same
// place) starts it where the old one's highlight was, so the highlight keeps its identity
// across a redraw.

const gliders = new WeakMap(); // box -> glider
// Which choices a control offers (their words, less any count): a highlight is handed on
// only to a control with the same choices.
const choicesOf = (box) => [...box.children].filter((c) => c.tagName === 'BUTTON').map((c) => c.textContent.replace(/\d+/g, '').trim()).join('|');

function placeOf(box) {
  const on = [...box.children].find((c) => c.classList.contains('on'));
  if (!on || !box.offsetWidth) return null;
  return { x: on.offsetLeft, y: on.offsetTop, sx: on.offsetWidth / 100, sy: on.offsetHeight / 100 };
}

export function segmented(box, { from } = {}) {
  if (gliders.has(box)) return box;
  const g = document.createElement('i');
  g.className = 'seg-glider';
  g.setAttribute('aria-hidden', 'true');
  box.prepend(g);
  gliders.set(box, g);
  let placed = false;
  const move = (animate) => {
    const to = placeOf(box);
    if (!to) return;
    if (!placed) {
      placed = true;
      box.classList.add('seg-ready');
      // Where the control it replaces had its highlight, or straight on the choice.
      if (from && from.choices === choicesOf(box)) glide(g, to, { from: { x: from.x, y: from.y, sx: from.w / 100, sy: from.h / 100 } });
      else glide(g, to, { arrive: null });
      return;
    }
    glide(g, to, animate ? {} : { arrive: null });
  };
  new MutationObserver(() => move(true)).observe(box, { subtree: true, attributes: true, attributeFilter: ['class'] });
  // The control resized (or laid out for the first time): put the highlight on its choice.
  let size = '';
  new ResizeObserver(() => {
    const now = `${box.offsetWidth}x${box.offsetHeight}`;
    if (now === size) return;
    const first = !size;
    size = now;
    if (!first || !placed) move(false);
  }).observe(box);
  // Already in the page: placed now, not a frame later, so a control replaced again at once
  // hands on a highlight that is where it should be.
  if (box.isConnected && box.offsetWidth) { size = `${box.offsetWidth}x${box.offsetHeight}`; move(false); }
  return box;
}

// Where a control's highlight is now (as drawn, mid-slide included), relative to its box:
// for handing it on to the control that replaces it.
export function segmentedRect(container) {
  const g = container.querySelector('.seg-glider');
  const box = g?.parentElement;
  if (!box || !box.offsetWidth) return null;
  const r = g.getBoundingClientRect(), b = box.getBoundingClientRect();
  return { x: r.left - b.left - box.clientLeft, y: r.top - b.top - box.clientTop, w: r.width, h: r.height, choices: choicesOf(box) };
}
