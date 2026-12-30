// Sessions: the list of sessions (this module owns it), its polling, the drawer it is shown
// in, the same list as a strip of tabs (tabs.js, with the Sessions setting at Top or Bottom),
// each row's (and tab's) actions menu (the cog), the top bar's title for the session on screen, and
// starting a new session (one tap, or the options sheet).
//
// The list is the merge of every host's own list (hosts.js), grouped under a heading per
// host when there is more than one, or, with the Sessions setting at One list, in one order
// across hosts (flatOrder). Each host is polled on its own timer with its own
// timeout, and each answer redraws the list by itself, so a slow or dead host never holds
// up the others. A session is known by its key (host id + tmux id) everywhere here.
//
// Which session is on screen, and switching to another, belong to app.js: it passes them
// in through initSessions.

import { $, el, store, isNarrow, narrowMq, toast, showNotice, hideNotice } from './ui.js';
import * as motion from './motion.js';
import { createDrawer } from './drawer.js';
import { createSheet } from './sheets.js';
import { haptic } from './press.js';
import { labelsFor, userName, iconEl } from './labels.js';
import { setBaseTitle, updateTitle } from './title.js';
import { show, hide } from './motion.js';
import { KeyedList, offsetNow, tick, crossfade, swap, enter, slideFrom } from './flip.js';
import { revealInRow, FILES_POSE, HOST_POSE, BADGE_POSE } from './edges.js';
import { listItems, flatOrder, holdOrder, tabItems } from './listmodel.js';
import { createTabs } from './tabs.js';
import * as settings from './settings.js';
import { refreshSettings } from './settings-sheet.js';
import { listDraw, listKeys, rovingStop } from './rows.js';
import { ask, closeAsk } from './ask.js';
import { freshReload } from './reload.js';
import { hotkeyNumber, hotkeyTarget, watchHotkeyHints } from './session-hotkeys.js';
import { sidebarOnScreen, showSidebar } from './sidebar.js';
import { panelSide } from './places.js';
import {
  hostList, getHost, localHost, sessionKey, sessionRef, multiHost, onHostsChange, afterPoll, ago, fetchList,
  needsCloudLink, startHostLink, remoteHostMode,
} from './hosts.js';

let sessions = [];
export const getSessions = () => sessions;
export const findSession = (key) => sessions.find((s) => s.key === key);

// From app.js (see initSessions).
const ui = {
  currentKey: () => null,
  selectSession: (key, opts) => {},
  focusForMode: () => {},
  noteFocus: () => {},
  restoreFocus: (force) => {},
  reconnect: () => {},
  openTextView: () => {},
  openFiles: (key) => {},
  onList: (host, data, asOf) => {},
  tabsShown: () => false,
};

const WORKING_MS = 4000;
const refreshing = new Map(); // host id -> the poll in flight
const closing = new Set();     // keys of sessions closed here, gone from the list before the host says so
const pollTimers = new Map(); // host id -> timer of its next poll
let menuSid = null;       // key of the session whose actions are open
let menuAnchor = null;    // the cog that opened them
let menuFrom = 'row';     // what opened them: 'row' (its cog), 'tab' (its ⋯ or the tab), 'point' (a right-click)
let menuPoint = null;     // where the right-click was
let closeArmed = false;
let closeArmTimer = 0;
let drawer = null;        // the phone drawer's motion (drawer.js)
let newSheet = null;      // the new-session sheet's motion (sheets.js)

// ---------------------------------------------------------------- fetching

// A host's list, or null when it can't be reached (its heading, or the connection status
// with one host, already says so).
// A peer is tried directly, then through the serving host's relay (hosts.js fetchList).
const fetchSessions = (h) => fetchList(h);

// The merged list: hosts in order, each host's sessions in its own order.
function mergeLists() {
  sessions = hostList().flatMap((h) => h.sessions);
}

// Poll one host. Only fetching is allowed to fail quietly: an error in what follows is a
// bug, and shows.
function refreshHost(h) {
  if (!h?.usable || !h.pollable) return Promise.resolve();
  if (refreshing.has(h.id)) return refreshing.get(h.id);
  const p = (async () => {
    try {
      const asOf = performance.now();
      const data = await fetchSessions(h);
      const was = h.state;
      Object.assign(h, afterPoll(h, !!data, Date.now()));
      if (!data) {
        // One miss is retried at once; a second one in a row shows the host as unreachable.
        if (h.fails === 1) schedulePollFor(h, 500);
        if (h.state !== was) { mergeLists(); renderSessions(); }
        return;
      }
      h.now = data.now;
      // The host's clock against this device's, for its times in the flat list's order. Kept
      // unless it moves by more than a second, so the network's jitter does not move rows.
      const skew = typeof data.now === 'number' ? Date.now() - data.now : 0;
      if (h.skew == null || Math.abs(skew - h.skew) > 1000) h.skew = skew;
      h.sessions = data.sessions.map((s) => ({
        ...s, key: sessionKey(h.id, s.id), hostId: h.id, working: data.now - s.activity < WORKING_MS,
      }));
      // A session being closed stays gone while the host catches up.
      for (const k of closing) if (!h.sessions.some((s) => s.key === k) && sessionRef(k)?.host === h) closing.delete(k);
      if (closing.size) h.sessions = h.sessions.filter((s) => !closing.has(s.key));
      noteWanted(h);
      mergeLists();
      ui.onList(h, data, asOf);
      renderSessions();
    } finally {
      refreshing.delete(h.id);
    }
  })();
  refreshing.set(h.id, p);
  return p;
}

// Every host, each on its own: nothing waits for all of them.
export function refreshSessions(hostId) {
  if (hostId) return refreshHost(getHost(hostId));
  for (const h of hostList()) refreshHost(h);
  return Promise.resolve();
}

// In the background the list is still read now and then (the view's socket also says when
// attention changes), so the tab title can tell about sessions that want you. A host that
// does not answer is asked less often.
function pollDelay(h) {
  const visible = document.visibilityState === 'visible';
  if (!visible) return 15000;
  return h.state === 'unreachable' ? 6000 : 2000;
}
function schedulePollFor(h, ms = pollDelay(h)) {
  clearTimeout(pollTimers.get(h.id));
  pollTimers.set(h.id, setTimeout(async () => {
    if (getHost(h.id) !== h) { pollTimers.delete(h.id); return; } // no longer listed
    try { await refreshHost(h); } finally { if (getHost(h.id) === h && !(h.fails === 1)) schedulePollFor(h); }
  }, ms));
}
export function schedulePoll() {
  for (const h of hostList()) schedulePollFor(h);
}

// ---------------------------------------------------------------- the flat list's order

// When each session last started wanting the owner, on this device's clock, kept across
// reloads: a session the owner has since looked at keeps its place near the top instead of
// falling back to when it was made. Only a host's own answer prunes its entries, so an
// unreachable host's sessions keep theirs.
const wanted = store.get('wanted', {}) || {};
function noteWanted(h) {
  let changed = false;
  const live = new Set();
  for (const s of h.sessions) {
    live.add(s.key);
    if (!s.attention) continue;
    const t = s.attention.at + h.skew;
    if (wanted[s.key] !== t) { wanted[s.key] = t; changed = true; }
  }
  const prefix = `${h.id}/`;
  for (const k of Object.keys(wanted)) if (k.startsWith(prefix) && !live.has(k)) { delete wanted[k]; changed = true; }
  if (changed) store.set('wanted', wanted);
}
const skewOf = (s) => getHost(s.hostId)?.skew || 0;
const wantedAt = (s) => (s.attention ? s.attention.at + skewOf(s) : null);
const recency = (s) => Math.max((s.created || 0) + skewOf(s), wanted[s.key] || 0);

// The order holds still while the owner's hand is on the list, so a row does not move from
// under a finger or pointer about to pick it: while a pointer is over the list and for a
// moment after it leaves or lifts, after a scroll, while a row's menu is open, and on a
// phone while the drawer is out (it reorders out of sight). Rows that come and go still do.
const HOLD_AFTER_MS = 1500;
let handOn = false;
let handAt = -1e9;
let releaseTimer = 0;
let shownFlat = null;     // the keys of the flat list as last drawn, or null when grouped
// Also while a session hotkey's modifier is held, and for a moment after a hotkey is used:
// the numbers stay on the sessions they name (session-hotkeys.js).
const orderHeld = () => menuOpen() || handOn || performance.now() - handAt < HOLD_AFTER_MS ||
  (isNarrow() && !!drawer?.visible) || !!hints?.down();
function releaseSoon(ms = HOLD_AFTER_MS + 50) {
  clearTimeout(releaseTimer);
  releaseTimer = setTimeout(() => { if (shownFlat) renderSessions(); }, ms);
}
function wireHold() {
  for (const box of [$('#session-list'), $('#tabs-scroll')]) {
    box.addEventListener('pointerenter', () => { handOn = true; });
    box.addEventListener('pointerleave', () => { handOn = false; handAt = performance.now(); releaseSoon(); });
    box.addEventListener('scroll', () => { handAt = performance.now(); releaseSoon(); }, { passive: true });
  }
}

const flatMode = () => multiHost() && settings.get('sessionList') === 'flat';

// The sessions in the order the flat list shows them.
function flatSessions() {
  const want = flatOrder(sessions, { stale: staleHost, wantedAt, recency }).map((s) => s.key);
  shownFlat = shownFlat && orderHeld() ? holdOrder(shownFlat, want) : want;
  const byKey = new Map(sessions.map((s) => [s.key, s]));
  return shownFlat.map((k) => byKey.get(k));
}
// The sessions in the order they are drawn.
const drawnSessions = () => (shownFlat ? shownFlat.map(findSession).filter(Boolean) : sessions);

// ---------------------------------------------------------------- session hotkeys

// The key of the session a hotkey number opens: the one at that place in the list as it is
// drawn (session-hotkeys.js), or null. Using one holds the order a moment, like a hand on
// the list, so the next number pressed still names what is shown.
export function hotkeySession(n) {
  const s = hotkeyTarget(n, drawnSessions());
  handAt = performance.now();
  releaseSoon();
  return s?.key || null;
}

// The numbers on the rows while the modifier is held (only where the list can be seen: not
// in a collapsed sidebar or a closed drawer). Each row's number is written on every redraw
// while they show, so it always names the session the key opens.
let hints = null;
let hintsOn = false;
function showHotkeyNumbers(on) {
  hintsOn = on;
  if (!on) releaseSoon();
  markHotkeys();
}
// The tabs (in the same order, so with the same numbers) get theirs the same way.
function markHotkeys() {
  const shown = drawnSessions();
  const num = new Map(shown.map((s, i) => [s.key, hotkeyNumber(i, shown.length)]));
  markIn($('#session-list'), ':scope > li.sess', ':scope > .sess-key', hintsOn && listOnScreen(), num);
  markIn($('#tabs'), ':scope > .tab', ':scope > .tab-key', hintsOn && ui.tabsShown(), num);
}
function markIn(box, itemSel, badgeSel, on, num) {
  // Going: they fade where they are, with the numbers they had.
  if (!on) { box.classList.remove('hk-on'); return; }
  for (const item of box.querySelectorAll(itemSel)) {
    const badge = item.querySelector(badgeSel);
    if (!badge) continue;
    const n = item.classList.contains('leaving') ? null : num.get(item.__model?.sessionKey) ?? null;
    const text = n == null ? '' : String(n);
    if (badge.textContent !== text) badge.textContent = text;
  }
  if (!box.classList.contains('hk-on')) { void box.offsetWidth; box.classList.add('hk-on'); } // fade in from where they are
}

// ---------------------------------------------------------------- drawer (narrow screens)

// velocity: a finger's, when a drag or flick opened or closed it (drawer.js).
export function openDrawer({ velocity } = {}) {
  ui.noteFocus();
  document.activeElement?.blur?.();
  $('#app').classList.add('drawer-open');
  drawer.open({ velocity });
  refreshSessions();
}
export function closeDrawer({ refocus = false, velocity } = {}) {
  closeMenu();
  const root = $('#app');
  if (!root.classList.contains('drawer-open')) return;
  root.classList.remove('drawer-open');
  drawer.close({ velocity });
  releaseSoon(motion.duration('slow') + 100); // the order held while it was out catches up, out of sight
  if (refocus) ui.restoreFocus();
}
// On a wide screen the list is beside the terminal, unless the sidebar is collapsed.
export function openDrawerOrFocusList() { if (isNarrow()) openDrawer(); else showSidebar(); }
const drawerOpen = () => $('#app').classList.contains('drawer-open');
// The sessions moved to the other side (places.js): the drawer is put where it now belongs.
export function syncDrawer() { drawer?.sync(); }

// ---------------------------------------------------------------- the list

// A session whose host is not answering: shown at its last known state, dimmed. (With one
// host, the connection dot says it all, as it always did.)
const staleHost = (s) => multiHost() && getHost(s.hostId)?.state !== 'connected';

// The list is drawn from plain models (listmodel.js) and updated in place (flip.js): a poll
// that changes nothing touches nothing, rows that change are patched, rows come and go and
// move to their places, and the current-session highlight slides between rows.
let list = null;
const draw = listDraw({
  select: (key) => ui.selectSession(key),
  cog: (key, cog) => toggleSessionMenu(key, cog),
  newOn: (hostId) => quickNew(hostId),
  link: (hostId, btn) => promptLinkHost(hostId, btn),
  reload: () => freshReload(),
});

export async function promptLinkHost(hostId, btn = null) {
  const h = getHost(hostId);
  if (!h) return;
  const prevLabel = btn ? btn.textContent : '';
  if (btn) { btn.disabled = true; btn.textContent = 'Linking…'; }
  let res;
  try {
    res = await startHostLink(h);
  } catch (err) {
    toast(err?.message || `Could not link ${h.name}`, 5000);
    return;
  } finally {
    if (btn) { btn.disabled = false; btn.textContent = prevLabel || 'Link'; }
  }
  if (res.alreadyLinked) {
    if (res.needsReload) {
      toast(`${h.name} is linked — connecting directly…`);
      setTimeout(() => freshReload(), 800);
    } else {
      toast(`${h.name} is already linked.`);
    }
    return;
  }
  // Keep the host's code visible so the owner can verify it matches on veratheon.com/link;
  // close automatically once the peer reports cloudLinked=true.
  const unwatch = onHostsChange(() => {
    const updated = getHost(hostId);
    if (updated?.cloudLinked === true) {
      unwatch();
      res.stopWatch?.();
      closeAsk();
      if (remoteHostMode() && !updated.cloudManaged) {
        toast(`${h.name} linked — connecting directly…`);
        setTimeout(() => freshReload(), 1500);
      } else {
        toast(`${h.name} linked to Veratheon.`);
      }
    }
  });
  await ask({
    title: `Link ${h.name}`,
    text: 'Confirm this code matches on veratheon.com before approving:',
    code: res.user_code,
    cancel: 'Close',
    ok: 'Open approval page',
    stay: true,
    from: btn,
    run: () => {
      window.open(res.verification_uri_complete, '_blank', 'noopener,noreferrer');
    },
    after: () => { unwatch(); res.stopWatch?.(); },
  });
}
// Motion only where it can be seen: not in a background tab, not in a closed drawer (a drawer
// still closing is seen: picking a row slides the highlight to it as the drawer goes), not in
// a collapsed sidebar (one sliding in or out is seen).
const listOnScreen = () => document.visibilityState === 'visible' &&
  (isNarrow() ? drawerOpen() || !!drawer?.visible : sidebarOnScreen());
// The sidebar came back or changed width: the highlight goes to where its row now is, at once.
// (While the sidebar was collapsed the list was out of the layout, so nothing was measured.)
export function relayoutList() { list?.relayout(); if (ui.tabsShown()) tabs?.relayout(); if (menuOpen()) placeSessionMenu(); }

// The same list as tabs (tabs.js): drawn only while the strip is in view, from the same items.
let tabs = null;
let tabsDrawn = false;

export function renderSessions() {
  const currentKey = ui.currentKey();
  const multi = multiHost();
  const groups = multi ? hostList().map((h) => ({ host: h, sessions: h.sessions })) : [{ host: null, sessions }];
  if (!flatMode()) shownFlat = null;
  const flat = flatMode() ? flatSessions() : null;
  const { items, attention } = listItems({ hosts: groups, multi, flat, currentKey, menuKey: menuSid, staleOf: staleHost, needsLink: needsCloudLink, ago });
  list ||= new KeyedList($('#session-list'), { animate: listOnScreen, highlight: 'sess-highlight' });
  const primed = list.primed;
  const moved = list.update(items, draw, { current: currentKey });
  rovingStop($('#session-list'));
  // The first rows (the page has just loaded) arrive together, fading in, instead of
  // appearing a moment after the rest of the page (pass 10, first load).
  if (!primed && list.primed && listOnScreen()) firstFill($('#session-list'));
  const animate = list.primed && listOnScreen();

  // "No sessions yet.", once the host has answered (not while the first poll is out).
  const empty = $('#list-empty');
  const h0 = hostList()[0];
  const noRows = !multi && !sessions.length && !!h0 && h0.state !== 'connecting';
  if (animate) { if (noRows) show(empty, { from: { y: 4, scale: 1, opacity: 0 } }); else hide(empty); }
  else if (empty.hidden === noRows) empty.hidden = !noRows;

  if (ui.tabsShown()) {
    const fresh = !tabsDrawn;
    tabsDrawn = true;
    tabs.update(tabItems(items), { current: currentKey, animate: !fresh && document.visibilityState === 'visible' });
    if (fresh) tabs.relayout();
  } else tabsDrawn = false;
  drawTop(currentKey, multi, attention);
  if (hintsOn) markHotkeys();
  if (menuSid) placeSessionMenu(moved);
  updateTitle(sessions.filter((s) => !staleHost(s)), currentKey);
}

function firstFill(box) {
  const ms = motion.duration('medium');
  if (ms > 0 && typeof box.animate === 'function') box.animate([{ opacity: 0 }, { opacity: 1 }], { duration: ms, easing: motion.easing('arrive') });
}

// The top bar: the session on screen, and how many others want the user. Only what changed
// is written.
let topKey = '';
function drawTop(currentKey, multi, attention) {
  const cur = findSession(currentKey);
  const visible = document.visibilityState === 'visible';
  revealInRow($('#files-btn'), !!cur, FILES_POSE, visible);
  const lab = cur ? labelsFor(cur).primary : '';
  const host = cur && multi ? getHost(cur.hostId)?.name || '' : '';
  const key = JSON.stringify([currentKey, lab, cur?.agent?.id || null, cur?.agent?.icon || null, host, !!cur]);
  if (key !== topKey) {
    topKey = key;
    // The title cross-fades, so a switch reads as one change; what sits after it in the bar
    // slides to its new place instead of jumping when the name's width changes.
    const fade = visible;
    const after = ['#title-host', '#title-badge', '#conn-label'].map((s) => $(s)).filter((e) => e && !e.hidden);
    const before = new Map(after.map((e) => [e, e.getBoundingClientRect().left]));
    const name = $('#title-name');
    const text = cur ? lab : currentKey ? '…' : 'Veratheon';
    if (name.textContent !== text) crossfade(name, () => { name.textContent = text; }, fade);
    // The bar's own copy of the app's name steps aside while the title reads it (style.css).
    $('#topbar').classList.toggle('title-is-name', text === 'Veratheon');
    setBaseTitle(cur ? `${lab} · Veratheon` : 'Veratheon');
    const titleIcon = $('#title-icon');
    if (cur) {
      const next = Object.assign(iconEl(cur), { id: 'title-icon' });
      if (titleIcon.hidden) { titleIcon.replaceWith(next); enter(next, fade); }
      else if (titleIcon.outerHTML !== next.outerHTML) swap(titleIcon, next, fade);
    } else if (!titleIcon.hidden) {
      crossfade(titleIcon, () => { titleIcon.textContent = ''; titleIcon.hidden = true; }, fade);
    }
    // With several hosts, which one the session on screen lives on.
    const titleHost = $('#title-host');
    const hostOn = !!(cur && multi);
    if (hostOn && titleHost.textContent !== host) {
      if (motion.shown(titleHost) && !titleHost.hidden) crossfade(titleHost, () => { titleHost.textContent = host; }, fade);
      else titleHost.textContent = host;
    }
    revealInRow(titleHost, hostOn, HOST_POSE, fade);
    slideFrom(before, fade);
  }
  // The badge: grows in from its centre, its number ticks, it shrinks away.
  const badge = $('#title-badge');
  if (attention) {
    tick(badge, String(attention), visible && !badge.hidden);
    const title = attention === 1 ? 'A session wants you' : `${attention} sessions want you`;
    if (badge.title !== title) badge.title = title;
    if (visible) show(badge, BADGE_POSE); else if (badge.hidden) badge.hidden = false;
  } else if (visible) hide(badge, BADGE_POSE);
  else if (!badge.hidden) badge.hidden = true;
}

// The directory suggestions in the new-session sheet: where that host's sessions are.
function fillDirList(h) {
  const dl = $('#dir-list');
  dl.textContent = '';
  for (const d of new Set((h?.sessions || []).map((s) => s.path).filter(Boolean))) {
    const o = document.createElement('option');
    o.value = d;
    dl.append(o);
  }
}

// ---------------------------------------------------------------- session actions (row cog)

export const menuOpen = () => menuSid != null;

// The menu grows out of the cog that opened it and shrinks back into it (motion.js show and
// hide: turned round part-way, it goes back from where it is).
const MENU_MOTION = { from: { scale: 0.86, opacity: 0 }, ease: 'spring', arrive: 'medium', leave: 'fast' };
let menuOrigin = '';
let menuCog = null;       // the cog it last grew from (kept while it shrinks back into it)
const menuMotion = (extra) => ({ ...MENU_MOTION, origin: menuOrigin, ...extra });

export function closeMenu() {
  const menu = $('#menu');
  menu.__follow?.cancel();
  if (motion.shown(menu)) { menu.inert = true; motion.hide(menu, menuMotion()); }
  if (!menuSid) return;
  menuSid = null;
  handAt = performance.now(); // the order held for the menu waits a moment more
  releaseSoon();
  disarmClose();
  menuAnchor = null;
  renderSessions();
}

// anchor: the row's cog, a tab's ⋯ or the tab itself (from: 'row' or 'tab'), or { x, y }
// where a tab was right-clicked.
function toggleSessionMenu(id, anchor, from = 'row') {
  if (menuSid === id && from !== 'point') { closeMenu(); return; }
  const menu = $('#menu');
  const point = anchor && !(anchor instanceof Element) ? anchor : null;
  const cog = point ? null : anchor;
  // Another row's cog, while this menu is still on screen: it starts again from that cog.
  if (menuCog !== cog || point) motion.hide(menu, menuMotion({ instant: true }));
  if (menuSid) closeMenu();
  tabs?.hideCard();
  menuSid = id;
  menuCog = cog;
  menuAnchor = cog;
  menuFrom = point ? 'point' : from;
  menuPoint = point;
  disarmClose();
  const isCurrent = id === ui.currentKey();
  $('#menu-open').hidden = isCurrent;
  $('#menu-select').hidden = !isCurrent;
  $('#menu-reconnect').hidden = !isCurrent;
  menu.inert = false;
  // Placed (and its corner found) before it is shown, so it grows from the right place; the
  // redraw marks the row and its cog, and places the menu.
  if (menu.hidden) {
    menu.hidden = false;
    renderSessions();
    menu.hidden = true;
  } else renderSessions();
  motion.show(menu, menuMotion());
}
// Below the cog, right-aligned with it; above it when there's no room underneath.
// Placed where the row is in the layout; while the row moves to a new place (the list
// changed under it), the menu moves with it (through `translate`, so its own grow and
// shrink, in `transform`, combine with it). Its size is read without its transform, which
// is scaled while it grows or shrinks. Its transform-origin is the cog's centre, so it grows
// out of the cog wherever it is placed.
function placeSessionMenu(moved = false) {
  const menu = $('#menu');
  if (menu.hidden || !menuSid) return;
  if (menuFrom !== 'row') { placeTabMenu(menu); return; }
  const li = list?.el(menuSid);
  const cog = li?.querySelector('.sess-cog');
  if (!cog) { closeMenu(); return; }
  menuAnchor = cog;
  const dy = offsetNow(li);
  const r = cog.getBoundingClientRect();
  const m = { width: menu.offsetWidth, height: menu.offsetHeight };
  const vh = window.visualViewport?.height || window.innerHeight;
  let top = r.bottom - dy + 4;
  if (top + m.height > vh - 8) top = Math.max(8, r.top - dy - m.height - 4);
  const left = Math.max(8, Math.min(r.right - m.width, window.innerWidth - m.width - 8));
  const t = `${Math.round(top)}px`, l = `${Math.round(left)}px`;
  if (menu.style.top !== t) menu.style.top = t;
  if (menu.style.left !== l) menu.style.left = l;
  menuOrigin = `${Math.round(r.left + r.width / 2 - left)}px ${Math.round(r.top - dy + r.height / 2 - top)}px`;
  if (menu.style.transformOrigin !== menuOrigin) menu.style.transformOrigin = menuOrigin;
  if (moved) list.follow(menu, li);
}
// From a tab: under its ⋯ (or the tab, or the point right-clicked), right-aligned with a
// button and left-aligned with a point; over it when the strip is at the bottom or there is
// no room underneath. It grows out of what opened it.
function placeTabMenu(menu) {
  const t = tabs?.el(menuSid);
  if (!t) { closeMenu(); return; }
  let r;
  if (menuFrom === 'point') r = { left: menuPoint.x, right: menuPoint.x, top: menuPoint.y, bottom: menuPoint.y, width: 0, height: 0 };
  else {
    const more = t.querySelector('.tab-more');
    menuAnchor = more && more.getClientRects().length && getComputedStyle(more).visibility !== 'hidden' ? more : t;
    r = menuAnchor.getBoundingClientRect();
  }
  const m = { width: menu.offsetWidth, height: menu.offsetHeight };
  const vh = window.visualViewport?.height || window.innerHeight;
  const up = document.documentElement.dataset.sessions === 'bottom';
  let top = up ? r.top - m.height - 4 : r.bottom + 4;
  if (!up && top + m.height > vh - 8) top = Math.max(8, r.top - m.height - 4);
  if (up && top < 8) top = Math.min(vh - m.height - 8, r.bottom + 4);
  const x = menuFrom === 'point' ? r.left : r.right - m.width;
  const left = Math.max(8, Math.min(x, window.innerWidth - m.width - 8));
  menu.style.top = `${Math.round(top)}px`;
  menu.style.left = `${Math.round(left)}px`;
  menuOrigin = `${Math.round(r.left + r.width / 2 - left)}px ${Math.round(r.top + r.height / 2 - top)}px`;
  menu.style.transformOrigin = menuOrigin;
}

// Armed, the item turns red and its words change, by cross-fades, with a small shake (style.css).
function disarmClose() {
  closeArmed = false;
  clearTimeout(closeArmTimer);
  const b = $('#menu-close');
  b.classList.remove('armed');
  b.setAttribute('aria-label', 'Close session…');
}

// The server's error message from a failed response, or the fallback.
async function errorFrom(res, fallback) {
  return (await res.json().catch(() => ({}))).error || fallback;
}

// The session that takes a closed one's place on screen: the next row, else the one before.
function neighbourOf(key) {
  const live = drawnSessions().filter((s) => s.key === key || !staleHost(s));
  const i = live.findIndex((s) => s.key === key);
  if (i < 0) return null;
  return (live[i + 1] || live[i - 1])?.key || null;
}

// Closing a session is one piece of choreography, not a menu, a list and a screen each doing
// their own thing: the menu shrinks back into its cog first; once it is mostly gone
// (HANDOFF of its time) the row leaves, the rows below close the gap, and, when it was the
// session on screen, the highlight slides to its neighbour while the title cross-fades and
// the screen switches to it, all in that one update and on the same spring. The row is taken
// out here without waiting for the host (a failure brings it back, with a toast saying so),
// and the request goes in the same moment, after the view has moved off the session, so its
// end is never announced by a notice. The last session closed shows the session-ended
// notice as before.
const HANDOFF = 0.85;
function closeSession(key) {
  const ref = sessionRef(key);
  if (!ref) return;
  closing.add(key);
  setTimeout(async () => {
    const next = key === ui.currentKey() ? neighbourOf(key) : null;
    ref.host.sessions = ref.host.sessions.filter((s) => s.key !== key);
    mergeLists();
    if (next) ui.selectSession(next, { inPlace: true });
    else renderSessions();
    let failed = '';
    try {
      const res = await ref.host.api(ref.host.sessionPath(ref.sid), { method: 'DELETE' });
      if (!res.ok) failed = await errorFrom(res, 'Could not close the session');
    } catch {
      failed = 'Could not close the session: the server did not answer.';
    }
    if (failed) { closing.delete(key); toast(failed); }
    refreshHost(ref.host);
  }, motion.duration('fast') * HANDOFF);
}

// Renaming asks in Veratheon's own dialog (ask.js); a name the host refuses is said there,
// and the dialog stays open to correct it.
function renameSession(key, from = null) {
  const s = findSession(key);
  const ref = sessionRef(key);
  if (!s || !ref) return;
  ui.noteFocus();
  ask({
    title: 'Rename session',
    field: { label: 'Name', value: userName(s), maxLength: 64, hint: 'Letters, digits, _ and -.' },
    ok: 'Rename',
    from,
    run: async (raw) => {
      const name = raw.trim();
      if (!name || name === s.name) return;
      let res;
      try {
        res = await ref.host.api(ref.host.sessionPath(ref.sid, '/rename'), { json: { name } });
      } catch {
        return 'Could not rename the session: the server did not answer.';
      }
      if (!res.ok) return errorFrom(res, 'Could not rename the session');
      refreshHost(ref.host);
    },
    after: () => ui.restoreFocus(),
  });
}

function wireMenu() {
  document.addEventListener('pointerdown', (e) => {
    if (menuOpen() && !e.target.closest('#menu, .sess-cog, .tab-more')) closeMenu();
  });
  wireHold();
  $('#menu-open').addEventListener('click', () => { const id = menuSid; closeMenu(); if (id) ui.selectSession(id); });
  $('#menu-find')?.addEventListener('click', () => {
    const id = menuSid;
    closeMenu();
    closeDrawer();
    if (id && id !== ui.currentKey()) ui.selectSession(id);
    ui.openFind?.();
  });
  $('#menu-select').addEventListener('click', () => ui.openTextView());
  $('#menu-files').addEventListener('click', () => {
    const id = menuSid;
    closeMenu();
    closeDrawer();
    if (!id) return;
    if (id !== ui.currentKey()) ui.selectSession(id);
    ui.openFiles(id);
  });
  $('#menu-reconnect').addEventListener('click', () => { closeMenu(); ui.reconnect(); });
  $('#menu-rename').addEventListener('click', () => { const id = menuSid, from = menuAnchor; closeMenu(); renameSession(id, from); });
  $('#menu-close').addEventListener('click', () => {
    const id = menuSid;
    if (!id) return;
    if (!closeArmed) {
      closeArmed = true;
      const b = $('#menu-close');
      b.classList.add('armed');
      b.setAttribute('aria-label', 'Press again to close');
      clearTimeout(closeArmTimer);
      closeArmTimer = setTimeout(disarmClose, 3000);
      return;
    }
    haptic();
    closeMenu();
    closeSession(id);
  });
  // Scrolled by the user: the menu closes. (Not when an update kept the rows in view.)
  $('#session-list').addEventListener('scroll', () => { if (menuOpen() && menuFrom === 'row' && !list?.justScrolled()) closeMenu(); }, { passive: true });
  $('#tabs-scroll').addEventListener('scroll', () => { if (menuOpen() && menuFrom !== 'row') placeSessionMenu(); }, { passive: true });
  window.addEventListener('resize', () => { list?.relayout(); if (menuOpen()) placeSessionMenu(); });
}

// ---------------------------------------------------------------- new sessions

// Where a new session goes when no host is named: the host of the session on screen, else
// the host last used, else the one that served the page. Only a host that can be reached.
function targetHost(hostId) {
  const named = hostId && getHost(hostId);
  if (named) return named;
  const ok = (h) => h && h.usable && h.state !== 'unreachable';
  const cur = sessionRef(ui.currentKey())?.host;
  if (ok(cur)) return cur;
  const last = getHost(store.get('lastHost', null));
  if (ok(last)) return last;
  return localHost();
}

// One tap: a plain shell in the home directory, attached and focused right away.
export async function quickNew(hostId) {
  closeDrawer();
  hideNotice();
  ui.focusForMode(); // inside the tap, so the phone keyboard is allowed to open
  const h = targetHost(typeof hostId === 'string' ? hostId : null);
  const where = multiHost() ? ` on ${h.name}` : '';
  try {
    let res;
    try { res = await h.api('/api/sessions', { json: {} }); } catch { throw new Error(`Could not start a new session${where}: the host did not answer.`); }
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `Could not start a new session${where}`);
    const key = sessionKey(h.id, data.id);
    if (!h.sessions.some((s) => s.key === key)) {
      h.sessions.push({ id: data.id, key, hostId: h.id, name: data.name || '', attached: 0, created: Date.now(), activity: 0, bell: false, command: '', path: '~', agent: null, title: null, preview: [] });
      mergeLists();
    }
    store.set('lastHost', h.id);
    ui.selectSession(key);
    ui.restoreFocus(true);
    refreshHost(h);
  } catch (err) {
    showNotice(err.message, ['Try again', () => quickNew(h.id)], ['Options…', () => openNewSheet(h.id)]);
  }
}

// The options sheet: host (when there are several), name, directory, command.
// from: the control it was opened with, for where a dialog grows from on a wide screen.
export function openNewSheet(hostId, { from = null } = {}) {
  if (!drawerOpen()) ui.noteFocus();
  closeDrawer();
  if (isNarrow()) document.activeElement?.blur?.(); // the keyboard goes; keys must not reach the terminal behind
  motion.hide($('#new-error'), { instant: true });
  newSheet.show({ from });
  const h = targetHost(typeof hostId === 'string' ? hostId : null);
  fillHostChoices(h);
  const cur = findSession(ui.currentKey());
  $('#new-cwd').value = (cur?.hostId === h.id && cur.path) || '~';
  $('#new-name').value = '';
  if (!isNarrow()) $('#new-name').focus();
}
export const newSheetOpen = () => newSheet.open;
export function closeNewSheet({ velocity } = {}) { if (!newSheet.open) return; newSheet.hide({ velocity }); ui.restoreFocus(); }

// The sheet's host field: one choice per host that can take a session.
function fillHostChoices(selected) {
  const box = $('#new-hosts');
  box.hidden = !multiHost();
  const wrap = $('#new-host-list');
  wrap.textContent = '';
  for (const h of hostList()) {
    const label = el('label');
    const r = document.createElement('input');
    r.type = 'radio';
    r.name = 'host';
    r.value = h.id;
    r.checked = h === selected;
    r.disabled = !h.usable;
    r.addEventListener('change', () => fillDirList(h));
    label.append(r, el('span', null, h.name));
    wrap.append(label);
  }
  fillDirList(selected);
}

function wireNew() {
  $('#new-btn').addEventListener('click', () => quickNew());
  $('#tabs-new').addEventListener('click', () => quickNew());
  $('#new-opts-btn').addEventListener('click', () => openNewSheet(null, { from: $('#new-opts-btn') }));
  $('#new-cancel').addEventListener('click', closeNewSheet);
  $('#sheet').addEventListener('click', (e) => { if (e.target.id === 'sheet' || e.target.classList.contains('sheet-scrim')) closeNewSheet(); });
  $('#new-form').addEventListener('submit', async (e) => {
    e.preventDefault();
    const f = e.target;
    const body = { name: f.name.value.trim(), cwd: f.cwd.value.trim() || '~', cmd: f.cmd.value };
    const h = getHost(f.querySelector('input[name="host"]:checked')?.value) || localHost();
    const errEl = $('#new-error');
    try {
      let res;
      try { res = await h.api('/api/sessions', { json: body }); } catch { throw new Error(`${h.name} did not answer.`); }
      const data = await res.json().catch(() => ({}));
      if (!res.ok) throw new Error(data.error || 'Could not start a new session');
      newSheet.hide();
      store.set('lastHost', h.id);
      await refreshHost(h);
      ui.selectSession(sessionKey(h.id, data.id));
      ui.restoreFocus(true);
    } catch (err) {
      errEl.textContent = err.message;
      motion.show(errEl, { from: { y: -4, scale: 1, opacity: 0 }, arrive: 'fast' }); // the sheet's height changes at once
    }
  });
}

// ---------------------------------------------------------------- wiring

// opts: currentKey() and selectSession(key, { explicit }) for the session on screen;
// focusForMode, noteFocus, restoreFocus(force) for where the caret goes; reconnect(),
// openTextView(), openFiles(key) for the menu's actions; onList(host, data, asOf) after each
// fetch of a host's list, before it is drawn.
export function initSessions(opts) {
  Object.assign(ui, opts);
  // A host added, dropped or changing state: poll the new ones, redraw.
  onHostsChange(() => {
    for (const h of hostList()) if (!pollTimers.has(h.id)) { schedulePollFor(h, 0); }
    for (const id of [...pollTimers.keys()]) if (!getHost(id)) { clearTimeout(pollTimers.get(id)); pollTimers.delete(id); }
    mergeLists();
    renderSessions();
    refreshSettings(); // the Sessions setting is shown only with more than one host
  });
  // Grouped or one list: redrawn at once, in the order wanted now.
  settings.onChange((key) => {
    if (key === 'sessionList') { shownFlat = null; renderSessions(); }
    if (key === 'sessionKeys') hints?.stop();
  });
  hints = watchHotkeyHints({ target: window, mode: () => settings.get('sessionKeys'), show: showHotkeyNumbers });
  drawer = createDrawer({
    panel: $('#sidebar'),
    scrim: $('#scrim'),
    active: () => narrowMq.matches,
    onActiveChange: (fn) => narrowMq.addEventListener('change', fn),
    left: () => $('#app').getBoundingClientRect().left + (parseFloat(getComputedStyle($('#app')).paddingLeft) || 0),
    right: () => $('#app').getBoundingClientRect().right - (parseFloat(getComputedStyle($('#app')).paddingRight) || 0),
    side: () => panelSide(),
    requestOpen: openDrawer,
    requestClose: ({ velocity }) => closeDrawer({ refocus: true, velocity }),
    onDragStart: () => refreshSessions(),
  });
  newSheet = createSheet({
    wrap: $('#sheet'),
    sheet: $('#new-form'),
    scrim: $('#sheet .sheet-scrim'),
    scroller: $('#new-form .sheet-body'),
    handle: $('#new-form .sheet-grab'),
    form: () => (narrowMq.matches ? 'bottom' : 'centre'),
    requestClose: closeNewSheet,
  });
  $('#title-btn').addEventListener('click', () => { if (isNarrow()) openDrawer(); });
  tabs = createTabs({
    list: $('#tabs'),
    hosts: $('#tab-hosts'),
    scroller: $('#tabs-scroll'),
    wrap: $('#tabs-wrap'),
    on: {
      select: (key) => ui.selectSession(key),
      menu: (key, anchor) => toggleSessionMenu(key, anchor, 'tab'),
      newOn: (hostId) => quickNew(hostId),
      reload: () => freshReload(),
      menuKey: () => menuSid,
    },
  });
  $('#scrim').addEventListener('click', () => closeDrawer({ refocus: true }));
  listKeys($('#session-list'), draw.on);
  wireMenu();
  wireNew();
}

// The key of the session to open on load: the last one this device looked at, else the
// first. A last session on a host not polled yet is tried anyway (its socket says if it is
// gone), so a slow host does not hold up the page.
export function sessionToResume() {
  const last = store.get('last', null);
  const lastS = findSession(last);
  if (lastS && !staleHost(lastS)) return last;
  const ref = sessionRef(last);
  if (ref && ref.host.usable && ref.host.state === 'connecting') return last;
  return sessions.find((s) => !staleHost(s))?.key || null;
}
