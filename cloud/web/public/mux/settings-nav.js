// The settings sheet's jump list (#settings-nav): a button per section of the sheet (each
// drawn group of settings, then Hosts and Agents when they are shown). On a phone it is a row
// pinned under the title that scrolls sideways; on a wide screen a list down the sheet's left
// side (style.css). Either way the sheet stays one scrolling column under or beside it.
//
// It marks the section in view: the last whose heading has passed the top of what can be
// seen, the line moving down to the bottom over the last screenful, so the last section is
// marked at the end. Pressed, it marks that section at once and scrolls to it (smoothly with
// motion, at once with Motion off), and the focus goes to the section's heading. A bar slides
// from the old mark to the new (motion.glide: Off puts it there at once).
//
// Keyboard: one Tab stop (the marked section); the arrow keys, Home and End move between the
// sections; Enter or Space jumps.

import * as motion from './motion.js';
import { $, el } from './ui.js';

let nav, scroller, top, main, bar;
let active = null;       // the marked section's id
let pinned = null;       // a section jumped to: marked until the sheet is scrolled away from it
let pinnedAt = 0;        // the scroll position the jump went to
let jump = null;         // the jump's own scroll under way: { to, timer }
let placedOnce = false;  // the bar has a place to slide from

const HOST_SECTIONS = ['hosts-section', 'agents-section'];

// The sections, in order, as they are now: { id, el, head, name }.
function sections() {
  const out = [];
  for (const g of $('#settings-list').querySelectorAll(':scope > .set-group')) {
    const head = g.querySelector('.set-group-head');
    out.push({ id: g.id, el: g, head, name: head.textContent });
  }
  for (const id of HOST_SECTIONS) {
    const s = $(`#${id}`);
    if (!s || s.hidden) continue;
    const head = s.querySelector('.set-group-head');
    out.push({ id, el: s, head, name: head.textContent });
  }
  return out;
}

const buttons = () => [...nav.querySelectorAll('.set-nav-item')];

export function initSettingsNav() {
  nav = $('#settings-nav');
  scroller = $('#settings-sheet .sheet-body');
  top = $('#settings-sheet .settings-top');
  main = $('#settings-sheet .settings-main');
  bar = el('i', 'set-nav-bar');
  bar.setAttribute('aria-hidden', 'true');

  // From the keyboard (Enter, Space: a click with no pointer) the focus goes on to the
  // section's heading; a tap leaves it where it is, so no ring is drawn there.
  nav.addEventListener('click', (e) => {
    const b = e.target.closest('.set-nav-item');
    if (b) jumpTo(b.dataset.target, { focus: e.detail === 0 });
  });
  nav.addEventListener('keydown', (e) => {
    const list = buttons();
    const i = list.indexOf(document.activeElement);
    if (i < 0) return;
    const to = { ArrowRight: i + 1, ArrowDown: i + 1, ArrowLeft: i - 1, ArrowUp: i - 1, Home: 0, End: list.length - 1 }[e.key];
    if (to == null) return;
    e.preventDefault();
    const b = list[Math.max(0, Math.min(list.length - 1, to))];
    for (const x of list) x.tabIndex = x === b ? 0 : -1;
    b.focus();
    keepInView(b, false);
  });

  // The jump's own scroll keeps the mark where the press put it until it arrives; any other
  // scroll (or a hand on the sheet during the jump) lets the mark follow the view again.
  let queued = false;
  scroller.addEventListener('scroll', () => {
    if (jump) {
      if (Math.abs(scroller.scrollTop - jump.to) < 2) jumpDone();
      return;
    }
    if (pinned && Math.abs(scroller.scrollTop - pinnedAt) < 2) return;
    pinned = null;
    if (queued) return;
    queued = true;
    requestAnimationFrame(() => { queued = false; follow(); });
  }, { passive: true });
  // Ended where it was going (a scrollend from the scroll before this jump can come late).
  scroller.addEventListener('scrollend', () => { if (jump && Math.abs(scroller.scrollTop - jump.to) < 2) jumpDone(); });
  for (const type of ['wheel', 'touchstart', 'pointerdown', 'keydown']) {
    scroller.addEventListener(type, (e) => { if (jump && !nav.contains(e.target)) jumpDone(); }, { passive: true });
  }

  // Agents comes and goes as the hosts answer; the bar keeps to its section when the sheet's
  // shape changes (a phone turned, a window resized).
  const agents = $('#agents-section');
  if (agents) new MutationObserver(() => renderNav()).observe(agents, { attributes: true, attributeFilter: ['hidden'] });
  const navEdges = () => {
    const more = nav.scrollWidth > nav.clientWidth + 1;
    nav.classList.toggle('more-start', more && nav.scrollLeft > 1);
    nav.classList.toggle('more-end', more && nav.scrollLeft + nav.clientWidth < nav.scrollWidth - 1);
  };
  nav.addEventListener('scroll', navEdges, { passive: true });
  new ResizeObserver(() => { if (active) place(false); navEdges(); }).observe(nav);
}

function jumpDone() {
  if (jump) clearTimeout(jump.timer);
  jump = null;
}

// Draw the list again if the sections have changed; then mark the one in view. reset: the
// sheet has just opened, at its top; the mark is placed there without moving.
export function renderNav({ reset = false } = {}) {
  if (!nav) return;
  if (reset) { pinned = null; jumpDone(); placedOnce = false; }
  const secs = sections();
  const ids = secs.map((s) => s.id).join(' ');
  if (nav.dataset.ids !== ids) {
    const focused = nav.contains(document.activeElement) ? document.activeElement.dataset.target : null;
    nav.dataset.ids = ids;
    nav.textContent = '';
    nav.append(bar);
    for (const s of secs) {
      const b = el('button', 'set-nav-item', s.name);
      b.type = 'button';
      b.dataset.target = s.id;
      b.setAttribute('aria-controls', s.id);
      b.tabIndex = -1;
      nav.append(b);
    }
    if (!secs.some((s) => s.id === active)) { active = null; placedOnce = false; }
    if (focused) nav.querySelector(`[data-target="${focused}"]`)?.focus({ preventScroll: true });
  }
  if (pinned && !secs.some((s) => s.id === pinned)) pinned = null;
  follow(true);
}

// How much of the scroller's top the pinned title covers (a phone), in px.
function cover() {
  const t = top.getBoundingClientRect(), m = main.getBoundingClientRect();
  if (t.right <= m.left + 1) return 0; // beside the settings, not over them
  return Math.max(0, t.bottom - scroller.getBoundingClientRect().top);
}

// The section in view (see the top of this file).
function inView() {
  const secs = sections();
  if (!secs.length) return null;
  const c = cover();
  const view = scroller.clientHeight - c;
  const max = scroller.scrollHeight - scroller.clientHeight;
  const left = max - scroller.scrollTop;
  const span = Math.min(view, max);
  const extra = span > 0 ? view * Math.max(0, 1 - left / span) : 0;
  const line = scroller.getBoundingClientRect().top + c + 12 + extra;
  let cur = secs[0];
  for (const s of secs) if (s.el.getBoundingClientRect().top <= line) cur = s;
  return cur.id;
}

function follow(now = false) {
  if (!nav || !nav.isConnected) return;
  mark(pinned || inView(), !now);
}

function mark(id, animate, { rowSmooth = animate } = {}) {
  const list = buttons();
  if (!list.length) return;
  if (!list.some((b) => b.dataset.target === id)) id = list[0].dataset.target;
  const changed = id !== active;
  active = id;
  const focusInNav = nav.contains(document.activeElement);
  for (const b of list) {
    const on = b.dataset.target === id;
    b.classList.toggle('on', on);
    if (on) b.setAttribute('aria-current', 'location'); else b.removeAttribute('aria-current');
    // The Tab stop follows the mark, unless the keyboard is moving through the list.
    if (!focusInNav) b.tabIndex = on ? 0 : -1;
  }
  if (changed || !placedOnce) place(animate && placedOnce);
  if (changed) keepInView(list.find((b) => b.dataset.target === id), rowSmooth);
}

// The bar on the marked section: along the list's side on a wide screen, under the name in
// a row on a phone. A box of 100 px (or 2 px across) scaled to the button.
function place(animate) {
  const b = nav.querySelector('.set-nav-item.on');
  if (!b || !b.offsetWidth) return;
  const across = getComputedStyle(nav).flexDirection !== 'column';
  const to = across
    ? { x: b.offsetLeft, y: 0, sx: b.offsetWidth / 100, sy: 1 }
    : { x: 0, y: b.offsetTop, sx: 1, sy: b.offsetHeight / 100 };
  const same = nav.dataset.across === String(across);
  nav.dataset.across = String(across);
  motion.glide(bar, to, animate && same ? {} : { arrive: null });
  placedOnce = true;
}

// A phone's row scrolls sideways: the marked or focused name is brought into it.
function keepInView(b, smooth = true) {
  if (!b || nav.scrollWidth <= nav.clientWidth + 1) return;
  const l = b.offsetLeft, r = l + b.offsetWidth;
  const pad = 24;
  let to = null;
  if (l - pad < nav.scrollLeft) to = l - pad;
  else if (r + pad > nav.scrollLeft + nav.clientWidth) to = r + pad - nav.clientWidth;
  if (to != null) nav.scrollTo({ left: Math.max(0, to), behavior: smooth && motion.duration('fast') > 0 ? 'smooth' : 'instant' });
}

// Scroll the sheet to a section and mark it; with focus, the focus goes to its heading.
export function jumpTo(id, { focus = true } = {}) {
  const s = sections().find((x) => x.id === id);
  if (!s) return;
  pinned = id;
  // The row is brought round at once: Chromium stops one smooth scroll when another starts
  // inside it.
  mark(id, true, { rowSmooth: false });
  const r = scroller.getBoundingClientRect();
  const first = sections()[0].id === id;
  const to = first ? 0 : Math.round(Math.max(0, Math.min(scroller.scrollHeight - scroller.clientHeight,
    s.el.getBoundingClientRect().top - r.top + scroller.scrollTop - cover() - 16)));
  if (focus) s.head.focus({ preventScroll: true });
  jumpDone();
  pinnedAt = to;
  if (Math.abs(to - scroller.scrollTop) < 2) return;
  // A browser that never says the scroll has ended: the mark is let go after a while anyway.
  jump = { to, timer: setTimeout(jumpDone, 2000) };
  scroller.scrollTo({ top: to, behavior: motion.duration('medium') > 0 ? 'smooth' : 'instant' });
}
