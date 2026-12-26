// The sessions as a strip of tabs (the Sessions setting at Top or Bottom, places.js). It is
// drawn from the same models as the list (listmodel.js tabItems): one tab per row, in the
// list's order, so there is one session list with two shapes, not two lists.
//
// A tab shows the session's state dot, the agent's mark, its title (or directory, for a
// shell) and, with several hosts, its host's colour. The session on screen is the selected
// tab: raised, its title at full strength, and underlined in the accent on the edge that
// meets the terminal; the line glides from tab to tab when the session changes. Tabs share
// the room down to a least width, and then the strip scrolls sideways (a mouse wheel scrolls
// it too), the selected tab kept in view and an edge fading where there is more, marked when
// a tab out of sight wants attention.
//
// What a row shows and a tab cannot (the line under the title, the preview, an agent's label)
// is shown on hover with a mouse: the row itself, drawn by rows.js in a card under the tab.
// A tab's actions are the row's menu: from its ⋯ (always on the selected tab, on hover on the
// others), a right-click, a long press, or the context-menu key (Shift+F10).
//
// Session hotkeys (session-hotkeys.js) number the tabs as they number the rows, left to right
// in the list's own order; the numbers show on the tabs while the modifier is held.
//
// Keyboard: a tablist. Tab lands on the selected tab; the arrows, Home and End move between
// tabs and Enter or Space opens one (switching session is not done on a mere arrow press).
//
// A tab out of sight that wants attention is marked at that end of the strip, in a place of
// its own; the mark scrolls to it.
//
// Hosts that are not simply connected show after the tabs as small chips (their heading from
// the list, rows.js), with their state and reload button.

import { el, setText } from './ui.js';
import { icon } from './icon.js';
import { changedFields } from './keyed.js';
import { crossfade, enter, leave, slideFrom } from './flip.js';
import { duration, glide, show as showEl, hide as hideEl } from './motion.js';
import { stateDot, patchState, patchIcon, listDraw } from './rows.js';
import { haptic } from './press.js';

const LONG_PRESS = 450;   // ms a finger is held for the menu
const SLOP = 8;           // px a finger may move and still be a long press
const EDGE_PAD = 28;      // px kept between the selected tab and the strip's faded edge
const CARD_DELAY = 450;   // ms of hover before a tab's card shows (at once while one is showing)

// A tab's name in its parts (listmodel.js tabNames): the name, with the parent folder before
// it or the session's name after it where that tells two tabs apart.
function fillTitle(node, parts) {
  node.textContent = '';
  for (const p of parts) node.append(el('span', `tt-${p.cls}`, p.text));
}
const setAttr = (node, name, v) => { if (node.getAttribute(name) !== v) node.setAttribute(name, v); };

// on: { select(key), menu(key, anchor) where anchor is an element or { x, y },
//       newOn(hostId), reload(), menuKey() }
export function createTabs({ list, hosts, scroller, wrap, on }) {
  const items = new Map();     // key -> tab element
  const models = new WeakMap();
  let currentKey = null;
  const line = el('i', 'tab-line');
  line.setAttribute('aria-hidden', 'true');
  list.append(line);
  let linePlaced = false;

  // ---------------------------------------------------------------- one tab

  function createTab(m) {
    const t = el('div', 'tab');
    t.setAttribute('role', 'tab');
    t.tabIndex = -1;
    const more = el('button', 'tab-more');
    more.type = 'button';
    more.tabIndex = -1;
    more.setAttribute('aria-haspopup', 'menu');
    more.append(icon('session-actions', { size: 16 }));
    // Its session hotkey's number, shown while the modifier is held (sessions.js markHotkeys).
    const key = el('span', 'tab-key');
    key.setAttribute('aria-hidden', 'true');
    t.append(el('span', 'tab-host'), stateDot(), el('span', 'sess-icon'), el('span', 'tab-title'), more, key);
    more.addEventListener('click', (e) => { e.stopPropagation(); on.menu(t.__model.sessionKey, more); });
    t.addEventListener('click', () => {
      if (t.__pressed) { t.__pressed = false; return; } // the long press opened the menu
      on.select(t.__model.sessionKey);
    });
    t.addEventListener('contextmenu', (e) => {
      e.preventDefault();
      if (t.__touch) return; // a finger's long press has its own (below)
      on.menu(t.__model.sessionKey, { x: e.clientX, y: e.clientY });
    });
    longPress(t);
    hover(t);
    return t;
  }

  function patchTab(t, prev, m, animate) {
    t.__model = m;
    const kids = [...t.children].filter((c) => !c.classList.contains('xf-ghost'));
    const [, dot, ico, title, more] = kids; // (the hotkey's number after them)
    const changed = new Set(changedFields(prev, m));
    if (changed.has('current')) { t.classList.toggle('current', m.current); setAttr(t, 'aria-selected', String(m.current)); }
    if (changed.has('menuOpen')) { t.classList.toggle('menu-open', m.menuOpen); setAttr(more, 'aria-expanded', String(m.menuOpen)); }
    if (changed.has('stale')) t.classList.toggle('stale', m.stale);
    t.classList.toggle('attn', m.dot === 'attn');
    patchState(dot, prev, m, changed, animate);
    patchIcon(ico, prev, m, changed, animate);
    if (changed.has('parts')) crossfade(title, () => fillTitle(title, m.parts), animate && !!prev);
    if (changed.has('full')) setAttr(more, 'aria-label', `Actions for ${m.full}`);
    if (changed.has('label')) setAttr(t, 'aria-label', m.label);
    if (changed.has('hostColor')) { if (m.hostColor) t.dataset.hostColor = m.hostColor; else delete t.dataset.hostColor; }
  }

  // A finger held still on a tab opens its menu, with a tick; the tap that would follow does
  // not also open the session.
  function longPress(t) {
    let timer = 0, x0 = 0, y0 = 0;
    const clear = () => { clearTimeout(timer); timer = 0; };
    t.addEventListener('pointerdown', (e) => {
      t.__touch = e.pointerType !== 'mouse';
      if (!t.__touch || !e.isPrimary) return;
      x0 = e.clientX; y0 = e.clientY;
      t.__pressed = false;
      clear();
      timer = setTimeout(() => {
        timer = 0;
        t.__pressed = true;
        haptic();
        on.menu(t.__model.sessionKey, t);
      }, LONG_PRESS);
    });
    t.addEventListener('pointermove', (e) => { if (timer && Math.hypot(e.clientX - x0, e.clientY - y0) > SLOP) clear(); });
    t.addEventListener('pointerup', clear);
    t.addEventListener('pointercancel', clear);
  }

  // ---------------------------------------------------------------- the strip

  // Keep the order and the elements of the tabs as the models say; things that come fade in,
  // things that go fade out where they were, and the rest slide to their places.
  function update({ tabs, hosts: heads }, { current = null, animate = false } = {}) {
    const anim = animate && duration('medium') > 0;
    const keys = tabs.map((t) => t.key);
    const want = new Set(keys);
    const before = new Map();
    if (anim) for (const t of items.values()) before.set(t, t.getBoundingClientRect().left);
    for (const [k, t] of items) {
      if (want.has(k)) continue;
      items.delete(k);
      before.delete(t);
      if (card.key === k) hideCard(true);
      leave(t, anim, t.getBoundingClientRect());
    }
    const added = [];
    // The next tab after `n` in the strip (or the first), passing over what is leaving.
    const skip = (n) => { while (n && (n === line || n.classList.contains('leaving') || n.classList.contains('xf-ghost'))) n = n.nextElementSibling; return n; };
    let after = null;
    for (const { key, model, row } of tabs) {
      let t = items.get(key);
      if (!t) {
        t = createTab(model);
        t.dataset.key = key;
        items.set(key, t);
        models.set(t, null);
        added.push(t);
      }
      const prev = models.get(t);
      patchTab(t, prev, model, anim && !!prev);
      models.set(t, model);
      t.__row = row;
      if (skip(after ? after.nextElementSibling : list.firstElementChild) !== t) list.insertBefore(t, after ? after.nextSibling : list.firstChild);
      after = t;
    }
    list.append(line);
    list.style.setProperty('--n', String(tabs.length));
    slideFrom(before, anim);
    for (const t of added) enter(t, anim, duration('fast') / 2, 'medium');
    // The roving focus stop: the selected tab, else the first.
    const stop = items.get(current) || items.get(keys[0]);
    for (const t of items.values()) t.tabIndex = t === stop ? 0 : -1;
    drawHosts(heads, anim);
    const switched = current !== currentKey;
    currentKey = current;
    placeLine(anim && switched);
    if (switched || added.length) keepInView(anim && linePlaced);
    edges();
    if (card.key && items.has(card.key)) fillCard(items.get(card.key));
  }

  // The hosts' chips: their headings, as the list draws them.
  const headDraw = listDraw({ select() {}, cog() {}, newOn: (id) => on.newOn(id), reload: () => on.reload() });
  const heads = new Map();
  function drawHosts(list2, anim) {
    const want = new Set(list2.map((h) => h.key));
    for (const [k, n] of heads) if (!want.has(k)) { heads.delete(k); n.remove(); }
    for (const { key, model } of list2) {
      let n = heads.get(key);
      const prev = n ? n.__model : null;
      if (!n) { n = headDraw.create(model); heads.set(key, n); enter(n, anim); }
      headDraw.patch(n, prev, model, anim && !!prev);
      hosts.append(n);
    }
    hosts.hidden = !list2.length;
  }

  // The underline under the selected tab, inset from its rounded corners so it aligns cleanly.
  function placeLine(animate) {
    const t = items.get(currentKey);
    if (!t || !t.offsetWidth) { line.hidden = true; linePlaced = false; return; }
    const inset = Math.min(10, Math.floor(t.offsetWidth * 0.12));
    const w = Math.max(16, t.offsetWidth - inset * 2);
    const to = { x: t.offsetLeft + inset, sx: w / 100 };
    const fresh = line.hidden || !linePlaced;
    line.hidden = false;
    glide(line, to, animate && !fresh ? {} : { arrive: null });
    linePlaced = true;
  }

  // The selected tab in view, with room for the faded edge.
  function keepInView(smooth) {
    const t = items.get(currentKey);
    if (!t || !scroller.clientWidth) return;
    const x = list.offsetLeft + t.offsetLeft, w = t.offsetWidth;
    const lo = scroller.scrollLeft, hi = lo + scroller.clientWidth;
    let to = null;
    if (x - EDGE_PAD < lo) to = x - EDGE_PAD;
    else if (x + w + EDGE_PAD > hi) to = x + w + EDGE_PAD - scroller.clientWidth;
    if (to == null) return;
    scroller.scrollTo({ left: Math.max(0, to), behavior: smooth && duration('medium') > 0 ? 'smooth' : 'instant' });
  }

  // Faded edges where there is more, and a mark on an edge past which a tab wants attention.
  function edges() {
    const lo = scroller.scrollLeft, hi = lo + scroller.clientWidth;
    const more = scroller.scrollWidth > scroller.clientWidth + 1;
    wrap.classList.toggle('more-start', more && lo > 1);
    wrap.classList.toggle('more-end', more && hi < scroller.scrollWidth - 1);
    let aStart = false, aEnd = false;
    if (more) {
      for (const t of items.values()) {
        if (!t.classList.contains('attn') || t.classList.contains('current')) continue;
        const x = list.offsetLeft + t.offsetLeft;
        if (x + t.offsetWidth / 2 < lo + EDGE_PAD / 2) aStart = true;
        if (x + t.offsetWidth / 2 > hi - EDGE_PAD / 2) aEnd = true;
      }
    }
    // The start's mark takes room from the strip: scrolled to the end, it stays at the end.
    const pin = aStart && !wrap.classList.contains('attn-start') && more && hi >= scroller.scrollWidth - 1;
    wrap.classList.toggle('attn-start', aStart);
    wrap.classList.toggle('attn-end', aEnd);
    if (pin) scroller.scrollLeft = scroller.scrollWidth;
  }
  // The marks at the ends, each a button that brings the nearest such tab on its side into view.
  const flag = (side) => {
    const b = el('button', `tabs-attn ${side}`);
    b.type = 'button';
    const words = side === 'start' ? 'A session to the left wants you: show it' : 'A session to the right wants you: show it';
    b.title = words;
    b.setAttribute('aria-label', words);
    b.addEventListener('click', () => showWanting(side));
    return b;
  };
  wrap.prepend(flag('start'));
  scroller.after(flag('end'));
  function showWanting(side) {
    const lo = scroller.scrollLeft, hi = lo + scroller.clientWidth;
    let best = null;
    for (const t of items.values()) {
      if (!t.classList.contains('attn') || t.classList.contains('current')) continue;
      const x = list.offsetLeft + t.offsetLeft, mid = x + t.offsetWidth / 2;
      if (side === 'start' ? mid < lo + EDGE_PAD / 2 : mid > hi - EDGE_PAD / 2) {
        if (!best || (side === 'start' ? x > best.x : x < best.x)) best = { t, x };
      }
    }
    if (!best) return;
    const to = side === 'start' ? best.x - EDGE_PAD : best.x + best.t.offsetWidth + EDGE_PAD - scroller.clientWidth;
    scroller.scrollTo({ left: Math.max(0, to), behavior: duration('medium') > 0 ? 'smooth' : 'instant' });
  }
  scroller.addEventListener('scroll', () => { edges(); hideCard(true); }, { passive: true });
  new ResizeObserver(() => { keepInView(false); placeLine(false); edges(); }).observe(scroller);
  new ResizeObserver(() => { placeLine(false); edges(); }).observe(list);

  // A mouse wheel turned up and down scrolls the strip sideways.
  scroller.addEventListener('wheel', (e) => {
    if (scroller.scrollWidth <= scroller.clientWidth || Math.abs(e.deltaX) >= Math.abs(e.deltaY) || e.ctrlKey) return;
    e.preventDefault();
    scroller.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? scroller.clientWidth : 1);
  }, { passive: false });

  // ---------------------------------------------------------------- keyboard

  list.addEventListener('keydown', (e) => {
    const t = e.target.closest?.('.tab');
    if (!t || e.target !== t) return;
    const all = [...items.values()];
    const i = all.indexOf(t);
    let to = null;
    if (e.key === 'ArrowRight') to = all[(i + 1) % all.length];
    else if (e.key === 'ArrowLeft') to = all[(i - 1 + all.length) % all.length];
    else if (e.key === 'Home') to = all[0];
    else if (e.key === 'End') to = all[all.length - 1];
    else if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); on.select(t.__model.sessionKey); return; }
    else if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) { e.preventDefault(); on.menu(t.__model.sessionKey, t.querySelector('.tab-more')); return; }
    if (!to) return;
    e.preventDefault();
    for (const x of all) x.tabIndex = x === to ? 0 : -1;
    to.focus({ preventScroll: true });
    const x = list.offsetLeft + to.offsetLeft;
    if (x < scroller.scrollLeft + EDGE_PAD || x + to.offsetWidth > scroller.scrollLeft + scroller.clientWidth - EDGE_PAD) {
      scroller.scrollTo({ left: Math.max(0, x - (scroller.clientWidth - to.offsetWidth) / 2), behavior: duration('fast') > 0 ? 'smooth' : 'instant' });
    }
  });

  // ---------------------------------------------------------------- the hover card

  const finePointer = matchMedia('(hover: hover) and (pointer: fine)');
  const card = { el: el('div', 'tab-card'), box: el('ul', 'tab-card-list'), key: null, timer: 0, row: null, shownAt: 0 };
  card.el.setAttribute('role', 'tooltip');
  card.el.id = 'tab-card';
  card.el.hidden = true;
  card.el.append(card.box);
  document.body.append(card.el);
  const rowDraw = listDraw({ select() {}, cog() {}, newOn() {}, reload() {} });

  function hover(t) {
    t.addEventListener('pointerenter', (e) => {
      if (e.pointerType !== 'mouse' || !finePointer.matches) return;
      clearTimeout(card.timer);
      const warm = !card.el.hidden || performance.now() - card.shownAt < 300;
      card.timer = setTimeout(() => showCard(t), warm ? 0 : CARD_DELAY);
    });
    t.addEventListener('pointerleave', () => { clearTimeout(card.timer); card.timer = setTimeout(() => hideCard(), 60); });
    t.addEventListener('pointerdown', () => hideCard(true));
  }
  function fillCard(t) {
    const m = t.__row;
    if (!m) return;
    // With several hosts, the card names the tab's host (a grouped list says it in a heading).
    const parts = m.onHost && !m.parts.some((p) => p.key === 'host')
      ? [{ key: 'host', cls: m.onHost.color ? `sess-host hc-${m.onHost.color}` : 'sess-host', text: m.onHost.name }, ...m.parts]
      : m.parts;
    // The whole path, where the tab and the row abbreviate it.
    const w = m.where;
    const row = { ...m, parts, current: false, menuOpen: false };
    if (w?.path && !w.agent) row.title = w.path;
    else if (w?.path) row.parts = parts.map((p) => (p.key === 'second' ? { ...p, text: w.path } : p));
    if (!card.row || card.key !== t.dataset.key) {
      card.box.textContent = '';
      card.row = rowDraw.create(row);
      rowDraw.patch(card.row, null, row, false);
      card.box.append(card.row);
    } else {
      rowDraw.patch(card.row, card.row.__model, row, false);
    }
    card.key = t.dataset.key;
  }
  function showCard(t) {
    if (!t.isConnected || on.menuKey()) return;
    fillCard(t);
    t.setAttribute('aria-describedby', 'tab-card');
    const was = card.el.hidden;
    card.el.hidden = false;
    // Under the tab with the strip at the top, over it at the bottom; within the window.
    const r = t.getBoundingClientRect();
    const w = card.el.offsetWidth, h = card.el.offsetHeight;
    const below = document.documentElement.dataset.sessions !== 'bottom';
    const top = below ? r.bottom + 6 : r.top - h - 6;
    const left = Math.max(8, Math.min(r.left, window.innerWidth - w - 8));
    Object.assign(card.el.style, { top: `${Math.round(top)}px`, left: `${Math.round(left)}px`, transformOrigin: `${Math.round(r.left + r.width / 2 - left)}px ${below ? 0 : h}px` });
    if (was) { card.el.hidden = true; showEl(card.el, { from: { y: below ? -4 : 4, scale: 0.98, opacity: 0 }, arrive: 'fast' }); }
    card.shownAt = performance.now();
  }
  function hideCard(now = false) {
    clearTimeout(card.timer);
    if (card.key) items.get(card.key)?.removeAttribute('aria-describedby');
    if (!card.el.hidden) { card.shownAt = performance.now(); hideEl(card.el, now ? { instant: true } : { leave: 'fast' }); }
    card.key = null;
    card.row = null;
  }

  return {
    update,
    el: (key) => items.get(key) || null,
    hideCard: () => hideCard(true),
    // The strip came into view (or changed size while out of it): place what was not measured.
    relayout() { placeLine(false); keepInView(false); edges(); },
  };
}
