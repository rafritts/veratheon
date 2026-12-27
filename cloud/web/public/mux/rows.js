// Drawing the session list's items from their models (listmodel.js): a session's row, a
// host's heading, a host's "No sessions" line. create() makes an item once; patch() brings
// it from one model to the next, touching only what changed, and cross-fading text that
// changes in place. Used by sessions.js.

import { el, setText, setTip } from './ui.js';
import { iconEl } from './labels.js';
import { icon } from './icon.js';
import { stop, duration } from './motion.js';
import { changedFields } from './keyed.js';
import { crossfade, swap, enter, leave, slideFrom } from './flip.js';

const setAttr = (node, name, v) => { if (node.getAttribute(name) !== v) node.setAttribute(name, v); };
const setTitle = (node, v) => { if (node.title !== v) node.title = v; };

// The item drawer for a list. on: { select(sessionKey), cog(sessionKey, button), newOn(hostId),
// reload() } for what the items' controls do.
export function listDraw(on) {
  return {
    on,
    create(model) {
      if (model.kind === 'head') return createHead(model, on);
      if (model.kind === 'link') return createLink(model, on);
      if (model.kind === 'empty') return el('li', 'host-empty', model.text);
      return createRow(model, on);
    },
    patch(node, prev, next, animate) {
      if (next.kind === 'head') patchHead(node, prev, next, animate, on);
      else if (next.kind === 'link') patchLink(node, next);
      else if (next.kind === 'empty') setText(node, next.text);
      else patchRow(node, prev, next, animate);
    },
  };
}

// ---------------------------------------------------------------- a session's row

function createRow(model, on) {
  const li = el('li', 'sess');
  const row = el('div', 'sess-row');
  const dot = stateDot();
  const cog = el('button', 'sess-cog');
  cog.type = 'button';
  cog.append(icon('session-actions', { size: 18 }));
  cog.title = 'Session actions';
  cog.setAttribute('aria-haspopup', 'menu');
  row.append(dot, el('span', 'sess-icon'), el('span', 'sess-title'), cog);
  // Its session hotkey's number, shown while the modifier is held (sessions.js markHotkeys).
  const key = el('span', 'sess-key');
  key.setAttribute('aria-hidden', 'true');
  li.append(row, key);
  // The model of the moment: the handlers read it, so they never act on an old one.
  li.__model = model;
  cog.addEventListener('click', (e) => { e.stopPropagation(); on.cog(li.__model.sessionKey, cog); });
  li.addEventListener('click', () => on.select(li.__model.sessionKey));
  // A stop for the keyboard (GAP-0015): one row at a time takes Tab (sessions.js rovingStop),
  // the arrows move between rows (listKeys). The cog is reached by the context-menu key.
  li.tabIndex = -1;
  cog.tabIndex = -1;
  return li;
}

// The session list from the keyboard (GAP-0015), as the tabs are (tabs.js): Up and Down
// (and Home, End) move between rows, Enter or Space opens the row's session, the
// context-menu key or Shift+F10 opens its actions. Rows never take the focus from a mouse
// or a finger: whatever had it (the terminal, most often) keeps it, as with buttons.
export function listKeys(list, on) {
  const rows = () => [...list.querySelectorAll(':scope > li.sess:not(.leaving):not(.xf-ghost)')];
  list.addEventListener('mousedown', (e) => { if (e.target.closest?.('li.sess')) e.preventDefault(); });
  list.addEventListener('keydown', (e) => {
    const li = e.target;
    if (!li.matches?.('li.sess') || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
    const all = rows();
    const i = all.indexOf(li);
    let to = null;
    if (e.key === 'ArrowDown') to = all[Math.min(all.length - 1, i + 1)];
    else if (e.key === 'ArrowUp') to = all[Math.max(0, i - 1)];
    else if (e.key === 'Home') to = all[0];
    else if (e.key === 'End') to = all[all.length - 1];
    else if ((e.key === 'Enter' || e.key === ' ') && !e.shiftKey) { e.preventDefault(); on.select(li.__model.sessionKey); return; }
    else if (e.key === 'ContextMenu' || (e.key === 'F10' && e.shiftKey)) { e.preventDefault(); on.cog(li.__model.sessionKey, li.querySelector('.sess-cog')); return; }
    if (!to) return;
    e.preventDefault();
    rovingStop(list, to);
    to.focus();
  });
}
// The one row Tab stops at: `to`, else the one focused, else the current, else the first.
export function rovingStop(list, to = null) {
  const all = [...list.querySelectorAll(':scope > li.sess:not(.xf-ghost)')].filter((r) => !r.classList.contains('leaving'));
  const stop = to || all.find((r) => r === document.activeElement) || all.find((r) => r.classList.contains('current')) || all[0];
  for (const r of all) { const t = r === stop ? 0 : -1; if (r.tabIndex !== t) r.tabIndex = t; }
}

const iconKey = (m) => (m.icon ? `${m.icon.id}:${m.icon.icon}:${m.icon.iconLight || ''}:${m.icon.scale || ''}` : 'shell');

// A session's state dot (working, idle, wanting attention), shared with its tab (tabs.js).
export function stateDot() {
  const dot = el('span', 'state');
  dot.append(el('i', 'state-glow'), el('i', 'state-ring'));
  return dot;
}
// The dot: its colour cross-fades (stylesheet); a session that starts wanting attention gets
// one clear pulse. changed: the set of fields that differ from prev.
export function patchState(dot, prev, m, changed, animate) {
  if (changed.has('dot')) {
    dot.classList.toggle('working', m.dot === 'working');
    dot.classList.toggle('attn', m.dot === 'attn');
  }
  if (changed.has('dotTitle')) setTitle(dot, m.dotTitle);
  if (changed.has('attnSeq')) {
    dot.classList.remove('pulse');
    if (prev && m.attnSeq && !m.current && !m.stale && animate && stop() !== 'off') {
      void dot.offsetWidth; // start the pulse again
      dot.classList.add('pulse');
      dot.querySelector('.state-ring').addEventListener('animationend', () => dot.classList.remove('pulse'), { once: true });
    }
  }
}
// The agent's mark (or the shell's), swapped by a cross-fade when the agent changes.
export function patchIcon(icon, prev, m, changed, animate) {
  if (changed.has('icon') && (!prev || iconKey(prev) !== iconKey(m))) swap(icon, iconEl(m.icon ? { agent: m.icon } : {}), animate && !!prev);
}

function patchRow(li, prev, m, animate) {
  li.__model = m;
  const row = li.firstElementChild;
  const pick = (sel) => row.querySelector(`:scope > ${sel}:not(.xf-ghost)`);
  const dot = pick('.state'), icon = pick('.sess-icon'), title = pick('.sess-title'), cog = pick('.sess-cog');
  const changed = new Set(changedFields(prev, m));

  if (changed.has('current')) {
    li.classList.toggle('current', m.current);
    if (m.current) li.setAttribute('aria-current', 'true'); else li.removeAttribute('aria-current');
  }
  if (changed.has('menuOpen')) { li.classList.toggle('menu-open', m.menuOpen); setAttr(cog, 'aria-expanded', String(m.menuOpen)); }
  if (!prev) setAttr(cog, 'aria-expanded', String(m.menuOpen));
  if (changed.has('stale')) li.classList.toggle('stale', m.stale);

  patchState(dot, prev, m, changed, animate);
  patchIcon(icon, prev, m, changed, animate);
  if (changed.has('title')) {
    crossfade(title, () => setText(title, m.title), animate && !!prev);
    setAttr(cog, 'aria-label', `Actions for ${m.title}`);
  }

  if (changed.has('parts')) patchParts(li, m.parts, animate && !!prev);
  if (changed.has('preview')) patchPreview(li, prev?.preview || [], m.preview, animate && !!prev);
}

const nextReal = (c) => { let n = c.nextElementSibling; while (n && n.classList.contains('xf-ghost')) n = n.nextElementSibling; return n; };
function partEl(p) {
  const c = el('span', p.cls, p.text);
  c.dataset.part = p.key;
  if (p.title) c.title = p.title;
  return c;
}
function buildParts(parts) {
  const sub = el('div', 'sess-sub');
  for (const p of parts) sub.append(partEl(p));
  return sub;
}

// The line under the title. Its parts are known by what they are (the attention words, the
// path or command, the name, the devices note): a part whose words change cross-fades in
// place, a part that comes fades in, one that goes fades out where it was, and the others
// slide sideways to their new places.
function patchParts(li, parts, animate) {
  const sub = li.querySelector(':scope > .sess-sub:not(.xf-ghost)');
  if (!parts.length) { if (sub) leave(sub, animate); return; }
  if (!sub) {
    const n = buildParts(parts);
    li.firstElementChild.after(n);
    enter(n, animate);
    return;
  }
  const have = new Map([...sub.children].filter((c) => !c.classList.contains('xf-ghost')).map((c) => [c.dataset.part, c]));
  const want = new Set(parts.map((p) => p.key));
  // Read: where everything is.
  const lefts = new Map(), gone = [];
  for (const [k, c] of have) {
    const r = c.getBoundingClientRect();
    if (want.has(k)) lefts.set(c, r.left); else gone.push([c, r]);
  }
  // Write.
  for (const [c, r] of gone) leave(c, animate, r);
  let ref = null;
  for (let i = parts.length - 1; i >= 0; i--) {
    const p = parts[i];
    let c = have.get(p.key);
    if (!c) {
      c = partEl(p);
      sub.insertBefore(c, ref);
      // In once the parts after it have mostly slid out of its way.
      enter(c, animate, duration('fast') / 2);
    } else {
      if (c.className !== p.cls) c.className = p.cls;
      if (nextReal(c) !== ref) sub.insertBefore(c, ref);
      if (c.textContent !== p.text) crossfade(c, () => setText(c, p.text), animate);
      if ((c.title || '') !== (p.title || '')) c.title = p.title || '';
    }
    ref = c;
  }
  slideFrom(lefts, animate);
}

// Preview lines: a line whose text changes cross-fades on its own, the rest stay as they are;
// when the number of lines changes, the block cross-fades as a whole and the rows below
// move to make or give back the room.
function patchPreview(li, prev, lines, animate) {
  const pv = li.querySelector(':scope > .sess-preview:not(.xf-ghost)');
  const build = () => {
    const n = el('div', 'sess-preview');
    for (const line of lines) n.append(el('div', null, line));
    return n;
  };
  if (!lines.length) { if (pv) leave(pv, animate); return; }
  if (!pv) { const n = build(); li.append(n); enter(n, animate); return; }
  const rows = [...pv.children].filter((c) => !c.classList.contains('xf-ghost'));
  if (rows.length !== lines.length) { swap(pv, build(), animate); return; }
  lines.forEach((line, i) => { if (rows[i].textContent !== line) crossfade(rows[i], () => setText(rows[i], line), animate); });
}

// ---------------------------------------------------------------- a host's heading

function createLink(model, on) {
  const li = el('li', 'host-link');
  li.dataset.host = model.hostId;
  const text = el('span', 'host-link-text', 'Not linked to Veratheon');
  const btn = el('button', 'host-link-btn', 'Link');
  btn.type = 'button';
  btn.title = `Link ${model.hostName} to your veratheon.com account`;
  btn.addEventListener('click', (e) => { e.stopPropagation(); on.link?.(li.__model.hostId, btn); });
  li.append(text, btn);
  li.__model = model;
  return li;
}

function patchLink(li, next) {
  li.__model = next;
  const btn = li.querySelector('.host-link-btn');
  if (btn) setTitle(btn, `Link ${next.hostName} to your veratheon.com account`);
}

function createHead(model, on) {
  const li = el('li', 'host-head');
  li.dataset.host = model.hostId;
  const dot = el('span', 'hdot');
  const name = el('span', 'host-name');
  const plus = el('button', 'host-new');
  plus.type = 'button';
  plus.append(icon('new-session', { size: 16 }));
  plus.addEventListener('click', (e) => { e.stopPropagation(); on.newOn(li.__model.hostId); });
  li.append(dot, name, el('span', 'host-state'), plus);
  li.__on = on;
  return li;
}

function slotEl(slot, on) {
  if (slot.kind === 'reload') {
    const b = el('button', 'host-state host-reload', slot.text);
    b.type = 'button';
    b.addEventListener('click', () => on.reload());
    return b;
  }
  return el('span', 'host-state', slot.text);
}
const slotKind = (node) => (node.classList.contains('host-reload') ? 'reload' : 'words');

function patchHead(li, prev, m, animate, on) {
  li.__model = m;
  const [dot, name, slot, plus] = [...li.children].filter((c) => !c.classList.contains('xf-ghost'));
  const changed = new Set(changedFields(prev, m));
  const fade = animate && !!prev;
  // In the flat list (GAP-0007) the headings follow the rows, one quiet line each.
  if (changed.has('foot')) li.classList.toggle('foot', !!m.foot);
  if (changed.has('state')) {
    for (const c of [...li.classList]) if (c.startsWith('state-')) li.classList.remove(c);
    li.classList.add(`state-${m.state}`);
  }
  if (changed.has('dot')) crossfade(dot, () => { dot.dataset.state = m.dot; }, fade, { through: false });
  if (changed.has('name')) crossfade(name, () => setText(name, m.name), fade);
  if (changed.has('color')) { if (m.color) li.dataset.color = m.color; else delete li.dataset.color; }
  if (changed.has('nameTitle')) setTitle(name, m.nameTitle);
  if (changed.has('slot')) {
    if (slotKind(slot) === m.slot.kind) {
      crossfade(slot, () => setText(slot, m.slot.text), fade && slot.textContent !== m.slot.text);
      setTip(slot, m.slot.tip || null);
      if (!m.slot.tip && m.slot.title) setTitle(slot, m.slot.title); else if (slot.title) slot.removeAttribute('title');
    } else {
      const n = slotEl(m.slot, on);
      setTip(n, m.slot.tip || null);
      if (!m.slot.tip && m.slot.title) n.title = m.slot.title;
      swap(slot, n, fade);
    }
  }
  if (changed.has('plusLabel')) { setTitle(plus, m.plusLabel); setAttr(plus, 'aria-label', m.plusLabel); }
  if (changed.has('plusDisabled') && plus.disabled !== m.plusDisabled) plus.disabled = m.plusDisabled;
}
