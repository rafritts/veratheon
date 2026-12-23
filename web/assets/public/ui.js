// Small page helpers shared by the client modules: element lookup and creation, local
// storage, layout queries, showing and hiding with motion, the toast and the notice over
// the terminal.

import { show, hide, shown, duration, easing, stop } from './motion.js';
import { crossfade } from './flip.js';

export const $ = (sel) => document.querySelector(sel);

export function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}

export const setText = (node, text) => { if (node.textContent !== text) node.textContent = text; };

export const store = {
  get(k, d) { try { const v = localStorage.getItem('veratheon.' + k); return v == null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem('veratheon.' + k, JSON.stringify(v)); } catch {} },
  rawGet(k) { try { return localStorage.getItem('veratheon.' + k); } catch { return null; } },
  rawSet(k, v) { try { if (v == null) localStorage.removeItem('veratheon.' + k); else localStorage.setItem('veratheon.' + k, String(v)); } catch {} },
};

export const narrowMq = window.matchMedia('(max-width: 899px)');
export const isNarrow = () => narrowMq.matches;
export const isTouch = () => window.matchMedia('(pointer: coarse)').matches;

// Show or hide something the app toggles with `hidden`, moving as it should (motion.js show
// and hide), from its own pose. Asked again and again, it heads for the latest state once.
// While it leaves it no longer takes the pointer, so nothing under it waits for it to go.
export function reveal(el, on, opts) {
  if (!el) return;
  if (on) { el.style.pointerEvents = ''; show(el, opts); }
  else if (shown(el)) { el.style.pointerEvents = 'none'; hide(el, { ...opts, onDone: () => { el.style.pointerEvents = ''; opts?.onDone?.(); } }); }
}

// A toast rises from the bottom edge it sits on, holds, and goes. A new one while one shows
// replaces it by cross-fade, in place, and its hold starts again: toasts never stack.
const TOAST_POSE = { from: { y: 10, scale: 1, opacity: 0 } };
// Its words sit in a span of their own, so the change of words fades through inside the toast
// while the toast itself stays.
export function toastIn(t, text, ms) {
  let words = t.querySelector(':scope > .toast-text');
  if (!words) { words = el('span', 'toast-text'); t.textContent = ''; t.append(words); }
  if (shown(t) && !t.hidden && words.textContent !== text) {
    crossfade(words, () => { words.textContent = text; });
  } else {
    words.textContent = text;
    reveal(t, true, TOAST_POSE);
  }
  clearTimeout(t.toastTimer);
  t.toastTimer = setTimeout(() => reveal(t, false, TOAST_POSE), ms);
}

export function toast(text, ms = 3500) { toastIn($('#toast'), text, ms); }

// The notice over the terminal: a line of text and one or two [label, action] buttons. It
// fades in over the terminal while its words settle up into place. A notice that says the
// view lost its session (`delay`) waits a moment first, so a reconnect that succeeds at once
// never flashes it; hiding it, or another notice, in that moment cancels it. A notice
// replaced while it shows keeps its backdrop and cross-fades its words.
export const NOTICE_DELAY = 1000;
let noticeTimer = 0;
export function showNotice(text, primary, secondary, { delay = 0 } = {}) {
  clearTimeout(noticeTimer);
  if (delay) { noticeTimer = setTimeout(() => showNotice(text, primary, secondary), delay); return; }
  const n = $('#notice'), body = $('#notice-body');
  const was = shown(n) && !n.hidden;
  const same = was && $('#notice-text').textContent === text && $('#notice-primary').textContent === primary[0];
  const fill = () => {
    $('#notice-text').textContent = text;
    const p = $('#notice-primary'), s = $('#notice-secondary');
    p.textContent = primary[0];
    p.onclick = primary[1];
    s.hidden = !secondary;
    if (secondary) { s.textContent = secondary[0]; s.onclick = secondary[1]; }
  };
  if (was && !same) crossfade(body, fill); else fill();
  if (was) return;
  reveal(n, true, { from: { scale: 1, opacity: 0 } });
  const ms = duration('medium');
  if (ms > 0 && n.hidden === false && typeof body.animate === 'function') {
    body.animate([{ transform: 'translateY(10px)' }, { transform: 'none' }], { duration: ms, easing: easing('spring') });
  }
}
export function hideNotice() {
  clearTimeout(noticeTimer);
  reveal($('#notice'), false, { from: { scale: 1, opacity: 0 } });
}

// A state dot's gentle pulse (the connection dot while reconnecting): a ring that breathes
// out from it, a loop that plays once at Reduced and not at all at Off. Told to stop, it
// finishes the breath it is in and rests, so it never vanishes mid-breath.
const pulses = new WeakMap();
const episodes = new WeakSet(); // dots that have pulsed since they were last told to stop
export function pulseDot(dot, on) {
  const run = pulses.get(dot);
  const live = run?.playState === 'running';
  if (!on) {
    episodes.delete(dot);
    if (live) run.effect.updateTiming({ iterations: Math.floor(run.effect.getComputedTiming().currentIteration || 0) + 1 });
    return;
  }
  if (live) { run.effect.updateTiming({ iterations: stop() === 'reduced' ? 1 : Infinity }); return; }
  if (stop() === 'reduced' && episodes.has(dot)) return; // once, then rest
  episodes.add(dot);
  const ms = duration('slow') * 4;
  const halo = dot.querySelector('.dot-halo');
  if (ms <= 0 || !halo?.animate) return;
  pulses.set(dot, halo.animate([
    { transform: 'scale(1)', opacity: 0 },
    { transform: 'scale(1.4)', opacity: 0.55, offset: 0.2 },
    { transform: 'scale(2.8)', opacity: 0 },
  ], { duration: ms, easing: easing('arrive'), iterations: stop() === 'reduced' ? 1 : Infinity }));
}
