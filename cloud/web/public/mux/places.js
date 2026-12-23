// Where the sessions are (the Sessions setting, settings.js sessionsPosition): the side panel
// at the left (the default, as it always was) or mirrored at the right, or a strip of tabs
// (tabs.js) along the top or the bottom of the terminal. The place is an attribute on the
// root, data-sessions (absent for the left), that the stylesheet lays everything out by;
// motion-boot.js sets it before the first paint.
//
// With the sessions as tabs, the strip is the top bar itself (one bar, not two saying the same
// thing): the tabs take the place of the title, the new-session button, theme switch and
// settings join the bar's own buttons, and at the bottom the whole bar sits under the
// terminal. The strip can be collapsed (data-tabs="collapsed"): the bar then shows the session
// on screen, as beside a collapsed sidebar, with the toggle at its start to bring the tabs
// back. Remembered per device (tyrant.tabsCollapsed). On a phone the tabs are always shown,
// and the toggle at the bar's start opens the drawer with the full list.
//
// Changing the place is one piece of choreography. What must change edge leaves toward the
// edge it was on (the sidebar, the bar, the files panel beside the terminal); then the layout
// changes at once, and while what moved arrives from its new edge, everything else glides
// from where it was to where it now is. The bar's contents that differ between the two places
// fade out first and in after. The terminal keeps its grid all the while (holdingRoom) and is
// fitted once, at the end. At Reduced it is quicker; at Off it all happens at once.

import { duration, easing } from './motion.js';
import { $ } from './ui.js';

const root = document.documentElement;
export const PLACES = ['left', 'right', 'top', 'bottom'];
export const placeNow = () => root.dataset.sessions || 'left';
export const isStrip = (p = placeNow()) => p === 'top' || p === 'bottom';
// The side the side panel (and the phone drawer) is on: the right only when placed there.
export const panelSide = (p = placeNow()) => (p === 'right' ? 'right' : 'left');
// The files panel takes the terminal's other side from the sessions, so each keeps an outer
// edge of its own to slide from and an inner edge to be dragged by.
export const filesSide = (p = placeNow()) => (p === 'right' ? 'left' : 'right');
export const tabsCollapsed = () => root.dataset.tabs === 'collapsed';

const ls = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch {} },
};

function setPlaceAttr(p) {
  if (p === 'left') delete root.dataset.sessions; else root.dataset.sessions = p;
}
function setCollapsedAttr(on) {
  if (on) root.dataset.tabs = 'collapsed'; else delete root.dataset.tabs;
}

const shown = (el) => !!el && el.isConnected && el.getClientRects().length > 0;
const rectOf = (el) => el.getBoundingClientRect();
const canAnimate = (el) => typeof el?.animate === 'function';

// Where things are now: Map(el -> rect), for the ones on screen.
function snapshot(els) {
  const m = new Map();
  for (const el of els) if (shown(el)) m.set(el, rectOf(el));
  return m;
}
// Drawn where they were, they glide to where they are (translate only: the terminal keeps its
// grid, so its size is not animated). Returns the animations.
function glideFrom(before, dur) {
  const out = [];
  for (const [el, r0] of before) {
    if (!shown(el) || !canAnimate(el)) continue;
    const r = rectOf(el);
    const dx = r0.left - r.left, dy = r0.top - r.top;
    if (Math.abs(dx) < 0.5 && Math.abs(dy) < 0.5) continue;
    out.push(el.animate([{ translate: `${dx.toFixed(2)}px ${dy.toFixed(2)}px` }, { translate: '0px 0px' }], { duration: dur, easing: easing('spring') }));
  }
  return out;
}
// The way off screen past an edge, for an element of rect r.
function offEdge(edge, r) {
  switch (edge) {
    case 'left': return `${-Math.ceil(r.right)}px 0px`;
    case 'right': return `${Math.ceil(window.innerWidth - r.left)}px 0px`;
    case 'top': return `0px ${-Math.ceil(r.bottom)}px`;
    default: return `0px ${Math.ceil(window.innerHeight - r.top)}px`;
  }
}
const slideOut = (el, edge, dur) => el.animate([{ translate: '0px 0px' }, { translate: offEdge(edge, rectOf(el)) }], { duration: dur, easing: easing('leave'), fill: 'forwards' });
const slideIn = (el, edge, dur) => el.animate([{ translate: offEdge(edge, rectOf(el)) }, { translate: '0px 0px' }], { duration: dur, easing: easing('spring') });

// A copy of el fading out where it is, over its parent (el itself is about to be hidden).
function ghostOut(el, dur) {
  const g = el.cloneNode(true);
  for (const n of [g, ...g.querySelectorAll('[id]')]) n.removeAttribute('id');
  const op = el.offsetParent || el.parentElement;
  const pr = rectOf(op), r = rectOf(el);
  Object.assign(g.style, {
    position: 'absolute', left: `${r.left - pr.left - op.clientLeft}px`, top: `${r.top - pr.top - op.clientTop}px`,
    width: `${r.width}px`, height: `${r.height}px`, margin: '0', pointerEvents: 'none', zIndex: '5',
  });
  g.classList.add('xf-ghost');
  g.setAttribute('aria-hidden', 'true');
  g.inert = true;
  // Scrolled content keeps its place in the copy (the tabs).
  const scrolled = el.querySelectorAll('*');
  const copies = g.querySelectorAll('*');
  op.append(g);
  scrolled.forEach((n, i) => { if (n.scrollLeft) copies[i].scrollLeft = n.scrollLeft; });
  const a = g.animate([{ opacity: 1 }, { opacity: 0 }], { duration: dur, easing: easing('arrive'), fill: 'forwards' });
  a.finished.then(() => g.remove(), () => g.remove());
  return a;
}
// Arriving: fades in, drifting in from dx px.
const fadeIn = (el, dur, dx = 0) => el.animate(
  [{ opacity: 0, translate: `${dx}px 0px` }, { opacity: 1, translate: '0px 0px' }],
  { duration: dur, easing: easing('spring') },
);

// opts:
//   narrow          the phone media query
//   bar             #topbar
//   sidebarOpen()   whether the side panel is expanded (on a wide screen)
//   filesBeside()   whether the files panel is open beside the terminal
//   settle()        land any slide in progress (the sidebar's, the files panel's) first
//   apply(place)    the page follows a new place, at once: what each part needs besides the
//                   stylesheet (the bar's buttons moved, the drawer's side, widths)
//   onTabsChange()  the tabs came into view or went (draw them, put the current one in view)
//   onSettled()     it has all landed: fit the terminal, once
export function createPlaces(opts) {
  const { narrow, bar } = opts;
  const wide = () => !narrow.matches;
  let running = [];      // the animations of a change in progress
  let run = 0;           // which change is the latest
  let holding = false;   // the terminal's room is changing: fitted once, at the end

  const tabsOnScreen = (p = placeNow()) => isStrip(p) && (!wide() || !tabsCollapsed());
  const tabsBtn = $('#tabs-btn');
  function labels() {
    const coll = tabsCollapsed();
    tabsBtn.setAttribute('aria-expanded', String(!coll));
    tabsBtn.setAttribute('aria-label', wide() ? (coll ? 'Show session tabs' : 'Hide session tabs') : 'All sessions');
    tabsBtn.title = wide() ? `${coll ? 'Show' : 'Hide'} session tabs (${opts.keys})` : 'All sessions';
  }

  // Where each moving part is in a place: the edge it sits on, or null when it is not there.
  function edges(p) {
    return {
      sidebar: wide() && !isStrip(p) && opts.sidebarOpen() ? panelSide(p) : null,
      bar: p === 'bottom' ? 'bottom' : 'top',
      files: wide() && opts.filesBeside() ? filesSide(p) : null,
    };
  }
  const parts = () => ({ sidebar: $('#sidebar'), bar, files: $('#files') });
  // What else is drawn where the terminal is, and glides to its new place.
  const gliders = () => [
    ...document.querySelectorAll('#term-wrap > :not(.switch-ghost):not(#notice), #notice-body, #statusbar, #keybar'),
  ];
  // The bar's own children on screen in a layout (the layout put in for a moment to look).
  function barKidsIn(change) {
    const undo = change();
    const kids = new Set([...bar.children].filter(shown));
    undo();
    return kids;
  }
  const barKids = () => new Set([...bar.children].filter(shown));

  function finishRunning() {
    for (const a of running) { try { a.cancel(); } catch {} }
    running = [];
  }
  const wait = (anims) => Promise.all(anims.map((a) => a.finished.catch(() => {})));

  function settled(my) {
    if (my !== run) return;
    running = [];
    holding = false;
    opts.onSettled();
  }

  // Move the sessions to place p. animate false: at once (the first drawing, a hidden page).
  async function go(p, { animate = true } = {}) {
    if (!PLACES.includes(p)) p = 'left';
    const from = placeNow();
    const my = ++run;
    finishRunning();
    opts.settle();
    if (p === from) { settled(my); return; }
    holding = true;
    const anim = animate && document.visibilityState === 'visible' && duration('slow') > 0 && canAnimate(bar);
    const commit = () => { setPlaceAttr(p); opts.apply(p); labels(); if (tabsOnScreen(p) !== tabsOnScreen(from) || isStrip(p)) opts.onTabsChange(); };
    if (!anim) { commit(); settled(my); return; }

    const e0 = edges(from), e1 = edges(p), els = parts();
    const kids0 = barKids();
    const kids1 = barKidsIn(() => { setPlaceAttr(p); return () => setPlaceAttr(from); });
    const barMoves = e0.bar !== e1.bar;

    // Out: what changes edge leaves toward the edge it was on; the bar's contents that will
    // not be there fade where they are.
    const out = [];
    for (const k of ['sidebar', 'bar', 'files']) {
      if (e0[k] && e0[k] !== e1[k] && shown(els[k])) out.push(slideOut(els[k], e0[k], duration('medium')));
    }
    if (!barMoves) for (const k of kids0) if (!kids1.has(k)) out.push(k.animate([{ opacity: 1 }, { opacity: 0 }], { duration: duration('fast'), easing: easing('arrive'), fill: 'forwards' }));
    running = out;
    await wait(out);
    if (my !== run) return;

    // The layout changes once; everything that stays glides from where it was.
    const stay = [...gliders()];
    if (!barMoves) for (const k of kids0) if (kids1.has(k)) stay.push(k);
    for (const k of ['sidebar', 'files']) if (e0[k] && e0[k] === e1[k]) stay.push(els[k]);
    const before = snapshot(stay);
    commit();
    for (const a of out) { try { a.cancel(); } catch {} }
    const inn = glideFrom(before, duration('slow'));
    for (const k of ['sidebar', 'bar', 'files']) {
      if (e1[k] && e1[k] !== e0[k] && shown(els[k])) inn.push(slideIn(els[k], e1[k], duration('slow')));
    }
    if (!barMoves) for (const k of barKids()) if (!kids0.has(k)) inn.push(fadeIn(k, duration('medium')));
    running = inn;
    await wait(inn);
    settled(my);
  }

  // The tab strip collapsed into the title, or brought back (wide screens): the parts of the
  // bar that go fade out where they are, those that come fade in drifting from the toggle,
  // and those that stay glide to their new places. The terminal's room does not change.
  function setTabsCollapsed(on, { focus = false } = {}) {
    if (!isStrip() || !wide() || on === tabsCollapsed()) return;
    const anim = document.visibilityState === 'visible' && duration('medium') > 0 && canAnimate(bar);
    const hadFocus = bar.contains(document.activeElement) && document.activeElement !== tabsBtn;
    const kids0 = barKids();
    const before = snapshot(kids0);
    const ghosts = anim ? [...kids0].filter((k) => k !== tabsBtn).map((k) => [k, k]) : [];
    setCollapsedAttr(on);
    ls.set('tyrant.tabsCollapsed', String(on));
    labels();
    opts.onTabsChange();
    if (anim) {
      const kids1 = barKids();
      for (const [k] of ghosts) if (!kids1.has(k)) { before.delete(k); ghostOut(k, duration('fast')); }
      glideFrom(before, duration('medium'));
      for (const k of kids1) if (!kids0.has(k)) fadeIn(k, duration('medium'), on ? 0 : -12);
    }
    if (focus || hadFocus) tabsBtn.focus({ preventScroll: true });
  }
  const toggleTabs = (o) => setTabsCollapsed(!tabsCollapsed(), o);
  tabsBtn.addEventListener('click', () => {
    if (wide()) toggleTabs();
    else opts.openDrawer();
  });
  narrow.addEventListener?.('change', labels);
  labels();

  return {
    go,
    toggleTabs,
    setTabsCollapsed,
    tabsOnScreen,
    // A change is in progress: the terminal is fitted once it has landed.
    get holdingRoom() { return holding; },
  };
}
