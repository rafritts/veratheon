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

// Floating tooltip card for elements carrying a structured hint (e.g. unreachable hosts).
// Rendered on document.body with position: fixed so sidebar/sheet scroll containers never clip it.
let tipEl = null;
let tipTarget = null;
let tipTimer = 0;
let tipShownAt = 0;
let tipPinned = false;
let tipInited = false;

function appendCodeText(parent, text) {
  const parts = String(text).split(/(`[^`]+`)/g);
  for (const part of parts) {
    if (part.length > 2 && part.startsWith('`') && part.endsWith('`')) {
      parent.append(el('code', 'vtip-code', part.slice(1, -1)));
    } else if (part) {
      parent.append(document.createTextNode(part));
    }
  }
}

function renderTip(tip) {
  tipEl.textContent = '';
  if (typeof tip === 'string') {
    const p = el('div', 'vtip-body');
    appendCodeText(p, tip);
    tipEl.append(p);
    return;
  }
  if (tip.title) tipEl.append(el('div', 'vtip-title', tip.title));
  if (tip.sub) tipEl.append(el('div', 'vtip-sub', tip.sub));
  if (tip.items?.length) {
    const ul = el('ul', 'vtip-list');
    for (const item of tip.items) {
      const li = el('li');
      appendCodeText(li, item);
      ul.append(li);
    }
    tipEl.append(ul);
  }
}

function placeTip(target) {
  const was = tipEl.hidden;
  tipEl.hidden = false;
  const r = target.getBoundingClientRect();
  const w = tipEl.offsetWidth, h = tipEl.offsetHeight;
  const below = r.bottom + 8 + h <= window.innerHeight - 8 || r.top - 8 - h < 8;
  const top = Math.max(8, Math.min(below ? r.bottom + 8 : r.top - h - 8, window.innerHeight - h - 8));
  const left = Math.max(8, Math.min(r.left, window.innerWidth - w - 8));
  Object.assign(tipEl.style, {
    top: `${Math.round(top)}px`,
    left: `${Math.round(left)}px`,
    transformOrigin: `${Math.round(Math.max(12, Math.min(w - 12, r.left + r.width / 2 - left)))}px ${below ? 0 : h}px`,
  });
  if (was) {
    tipEl.hidden = true;
    show(tipEl, { from: { y: below ? -4 : 4, scale: 0.98, opacity: 0 }, arrive: 'fast' });
  }
}

function showTip(target) {
  if (!tipEl || !target?.isConnected || !target.__tip) return;
  if (tipTarget && tipTarget !== target) tipTarget.removeAttribute('aria-describedby');
  tipTarget = target;
  target.setAttribute('aria-describedby', 'vtip');
  renderTip(target.__tip);
  placeTip(target);
  tipShownAt = performance.now();
}

function hideTip(instant = false) {
  clearTimeout(tipTimer);
  tipPinned = false;
  if (tipTarget) { tipTarget.removeAttribute('aria-describedby'); tipTarget = null; }
  if (tipEl && !tipEl.hidden) {
    tipShownAt = performance.now();
    hide(tipEl, instant ? { instant: true } : { leave: 'fast' });
  }
}

export function setTip(node, tip) {
  if (!node) return;
  const had = !!node.__tip;
  node.__tip = tip || null;
  if (tip) {
    node.dataset.hasTip = '1';
    node.classList.add('has-tip');
    if (node.title) node.removeAttribute('title');
    if (node.tagName !== 'BUTTON' && node.tagName !== 'A' && node.tabIndex < 0) node.tabIndex = 0;
    if (tipTarget === node && tipEl && !tipEl.hidden) { renderTip(tip); placeTip(node); }
  } else if (had || node.dataset.hasTip) {
    delete node.dataset.hasTip;
    node.classList.remove('has-tip');
    if (node.tagName !== 'BUTTON' && node.tagName !== 'A') node.removeAttribute('tabindex');
    if (tipTarget === node) hideTip(true);
  }
}

export function initTooltips() {
  if (tipInited) return;
  tipInited = true;
  tipEl = el('div', 'vtip');
  tipEl.id = 'vtip';
  tipEl.setAttribute('role', 'tooltip');
  tipEl.hidden = true;
  document.body.append(tipEl);

  document.addEventListener('pointerover', (e) => {
    if (e.pointerType !== 'mouse') return;
    const t = e.target?.closest?.('[data-has-tip]');
    if (!t || !t.__tip) return;
    if (e.relatedTarget && t.contains(e.relatedTarget)) return;
    clearTimeout(tipTimer);
    tipPinned = false;
    const warm = !tipEl.hidden || performance.now() - tipShownAt < 250;
    tipTimer = setTimeout(() => showTip(t), warm ? 0 : 160);
  });

  document.addEventListener('pointerout', (e) => {
    if (e.pointerType !== 'mouse' || tipPinned) return;
    const t = e.target?.closest?.('[data-has-tip]');
    if (!t) return;
    if (e.relatedTarget && t.contains(e.relatedTarget)) return;
    clearTimeout(tipTimer);
    tipTimer = setTimeout(() => hideTip(), 90);
  });

  document.addEventListener('focusin', (e) => {
    const t = e.target?.closest?.('[data-has-tip]');
    if (!t || !t.__tip) return;
    if (typeof t.matches === 'function' && !t.matches(':focus-visible')) return;
    clearTimeout(tipTimer);
    showTip(t);
  });

  document.addEventListener('focusout', (e) => {
    if (tipTarget && e.target?.closest?.('[data-has-tip]') === tipTarget) hideTip();
  });

  document.addEventListener('click', (e) => {
    const t = e.target?.closest?.('[data-has-tip]');
    if (t && t.__tip) {
      if (tipTarget === t && !tipEl.hidden && tipPinned) { hideTip(); return; }
      clearTimeout(tipTimer);
      tipPinned = true;
      showTip(t);
      return;
    }
    if (tipTarget) hideTip();
  });

  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && tipEl && !tipEl.hidden) hideTip(true);
  }, true);

  window.addEventListener('scroll', () => { if (tipEl && !tipEl.hidden) hideTip(true); }, true);
  window.addEventListener('resize', () => { if (tipEl && !tipEl.hidden) hideTip(true); });
}
