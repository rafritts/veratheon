// The Hosts section of the settings sheet: every host with its state, and the
// few things the owner can change about them. Rename acts on the host itself (from any
// door); hide, unhide, add and remove change the serving host's peer list.

import { $, el, setText, setTip, toast } from './ui.js';
import { unreachableTip } from './listmodel.js';
import { icon } from './icon.js';
import { ask } from './ask.js';
import { show, hide } from './motion.js';
import { KeyedList, crossfade, enter, leave } from './flip.js';
import { same } from './keyed.js';
import { openServerPage } from './server-page.js';
import { promptLinkHost } from './sessions.js';
import { freshReload } from './reload.js';
import { hostList, lastPeerReply, onHostsChange, peerAction, refreshPeers, renameHost, setHostLook, needsCloudLink, remoteHostMode, ago, updateHostBinary } from './hosts.js';

// The colours a host can have (hostcfg.HostColors on the server), in the order offered.
const HOST_COLORS = ['red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink'];

const STATE_WORDS = {
  connected: 'connected',
  connecting: 'connecting…',
  unlinked: 'not linked',
  update: 'needs update',
  reload: 'reload to connect',
};
const stateWords = (h) => (h.state === 'connected' && h.via ? `connected via ${h.via}` : STATE_WORDS[h.state]) || (h.lastSeen ? `unreachable, seen ${ago(h.lastSeen)}` : 'unreachable');

const open = () => !$('#settings-sheet').hidden;

// asks: it opens a dialog (ask.js), which keeps it from being pressed twice; it stays
// enabled meanwhile, so it can have the focus back when the dialog closes.
function button(label, fn, title, asks = false) {
  const b = el('button', 'btn small', label);
  b.type = 'button';
  if (title) b.title = title;
  b.addEventListener('click', async () => {
    if (!asks) b.disabled = true;
    try { await fn(); } catch (e) { showError(e.message); } finally { if (!asks) b.disabled = false; }
  });
  return b;
}

// The error line fades in with a small settle; the sheet's height changes at once.
function showError(text) {
  const e = $('#hosts-error');
  const anim = open() && wasOpen;
  if (!text) { if (anim) hide(e); else if (!e.hidden) e.hidden = true; return; }
  e.textContent = text;
  if (anim) show(e, { from: { y: -4, scale: 1, opacity: 0 } }); else e.hidden = false;
}

// One row per host, kept across redraws (keyed by its address), so a row that changes
// state cross-fades its dot, words and tag in place, a host added grows in and one removed
// collapses.
const ACTIONS = {
  rename: async (id) => {
    const h = hostList().find((x) => x.id === id);
    if (!h) return;
    // Veratheon's own dialog (ask.js), over Settings; a name the host refuses is said there.
    await ask({
      title: `Rename ${h.name}`,
      field: { label: 'Name', value: h.name, maxLength: 64, hint: 'Shown on every device.' },
      ok: 'Rename',
      run: async (raw) => {
        const name = raw.trim();
        if (!name || name === h.name) return;
        await renameHost(h, name);
      },
    });
  },
  color: async (id, color) => {
    const h = hostList().find((x) => x.id === id);
    if (h) await setHostLook(h, { color });
  },
  // The host's server page (server-page.js); Settings goes as it opens.
  server: (id) => { const h = hostList().find((x) => x.id === id); if (h) openServerPage(h); },
  update: async (id) => {
    const h = hostList().find((x) => x.id === id);
    if (!h || !h.update?.latest || h.updating) return;
    const latest = h.update.latest;
    const yes = await ask({
      title: `Update ${h.name} to ${latest}?`,
      text: 'Downloads the SHA-256 verified GitHub Release and restarts Veratheon. Your tmux sessions stay alive.',
      ok: `Update to ${latest}`,
    });
    if (!yes) return;
    toast(`Updating ${h.name} to ${latest}…`, 4000);
    const res = await updateHostBinary(h);
    toast(res.installed ? `Updated ${h.name} to ${res.to}` : `${h.name} is already up to date`);
    if (res.installed && !remoteHostMode() && h.local) {
      setTimeout(() => freshReload(res.build || res.to), 400);
    }
  },
  link: (id) => promptLinkHost(id),
  remove: (origin) => peerAction('remove', { origin }),
  hide: (id) => peerAction('hide', { id }),
  unhide: (id) => peerAction('unhide', { id }),
};

// The colour: a small menu of the colours, with the host's own chosen.
function colorEl(id, current) {
  const wrap = el('span', 'host-color-wrap');
  const s = el('select', 'btn small host-color');
  s.setAttribute('aria-label', 'Colour');
  s.title = 'Colour, shown on every device';
  for (const c of ['', ...HOST_COLORS]) {
    const o = el('option', '', c ? c[0].toUpperCase() + c.slice(1) : 'No colour');
    o.value = c;
    s.append(o);
  }
  s.value = current || '';
  if (current) s.dataset.color = current;
  s.addEventListener('change', async () => {
    s.disabled = true;
    try { await ACTIONS.color(id, s.value); } catch (e) { showError(e.message); s.value = current || ''; } finally { s.disabled = false; }
  });
  wrap.append(s, icon('more-options', { size: 12, cls: 'host-color-chev' }));
  return wrap;
}

function actionsEl(actions) {
  const box = el('div', 'host-row-actions');
  for (const [label, act, arg, title] of actions) {
    if (act === 'color') box.append(colorEl(arg, title));
    else {
      const b = button(label, () => ACTIONS[act](arg), title, act === 'rename' || act === 'update');
      if (act === 'update') b.classList.add('primary');
      box.append(b);
    }
  }
  return box;
}

const draw = {
  create(m) {
    const li = el('li', 'host-row');
    const d = el('span', 'hdot');
    const text = el('div', 'host-row-text');
    const top = el('div', 'host-row-name');
    top.append(el('span', 'host-row-label'));
    text.append(top, el('div', 'host-row-state'));
    li.append(d, text, actionsEl([]));
    return li;
  },
  patch(li, prev, m, animate) {
    const d = li.querySelector(':scope > .hdot:not(.xf-ghost)');
    const label = li.querySelector('.host-row-label:not(.xf-ghost)');
    const top = label.parentNode;
    const state = li.querySelector('.host-row-state:not(.xf-ghost)');
    if (!prev || prev.dot !== m.dot) crossfade(d, () => { d.dataset.state = m.dot; }, animate, { through: false });
    if (!prev || prev.name !== m.name) crossfade(label, () => setText(label, m.name), animate);
    if (!prev || prev.color !== m.color) { if (m.color) li.dataset.color = m.color; else delete li.dataset.color; }
    if (!prev || prev.state !== m.state) crossfade(state, () => setText(state, m.state), animate);
    if (!prev || !same(prev.tip, m.tip)) setTip(state, m.tip || null);
    state.classList.toggle('state-bad', !!m.unreachable);
    if (!prev || prev.tag !== m.tag) {
      const tag = top.querySelector('.host-tag:not(.xf-ghost)');
      if (!m.tag) { if (tag) leave(tag, animate); }
      else if (!tag) { const t = el('span', 'host-tag', m.tag); top.append(t); enter(t, animate); }
      else crossfade(tag, () => setText(tag, m.tag), animate);
    }
    if (!prev || !same(prev.actions, m.actions)) li.querySelector(':scope > .host-row-actions').replaceWith(actionsEl(m.actions));
  },
};

const DOT = { connected: 'open', connecting: 'connecting', unlinked: 'warn', unreachable: 'closed' };

// The rows, as plain data.
function hostRows(hosts, reply, stateWordsOf = stateWords) {
  const rows = [];
  const manual = new Set((reply?.manual || []).map((m) => m.origin));
  const shown = new Set();
  const cloud = remoteHostMode();
  for (const h of hosts) {
    shown.add(h.origin);
    const unlinked = needsCloudLink(h);
    const actions = [];
    if (unlinked) actions.push(['Link', 'link', h.id, 'Save this machine to your veratheon.com account']);
    if (h.usable && h.state === 'connected' && h.update?.updateAvailable && h.update?.canUpdate) {
      actions.push([h.updating ? 'Updating…' : `Update ${h.update.latest}`, 'update', h.id, `Update ${h.name} to ${h.update.latest}`]);
    }
    if (h.usable) actions.push(['Server', 'server', h.id, 'Its sessions, devices, Tailscale and log']);
    if (h.usable && (h.local || h.cloudManaged) && h.state !== 'unreachable') actions.push(['Rename', 'rename', h.id], ['Colour', 'color', h.id, h.color || '']);
    if (!h.local && !h.cloudManaged && manual.has(h.origin)) actions.push(['Remove', 'remove', h.origin, 'Take this address off the list']);
    else if (!h.local && !h.cloudManaged) actions.push(['Hide', 'hide', h.id, 'Stop showing this host here']);
    const tag = h.local && !h.cloudManaged ? 'this host' : (unlinked || h.state === 'unlinked') ? 'not linked' : '';
    const state = h.local && !h.cloudManaged
      ? [h.state === 'connected' ? 'serving this page' : stateWordsOf(h), h.build].filter(Boolean).join(' · ')
      : [stateWordsOf(h), h.build, h.origin].filter(Boolean).join(' · ');
    const unreachable = h.state === 'unreachable';
    const tip = unreachable ? unreachableTip(h) : null;
    rows.push({ key: `o:${h.origin}`, model: { dot: DOT[h.state] || 'idle', name: h.name, color: h.color || '', tag, state, tip, unreachable, actions } });
  }
  if (!cloud) {
    // Hidden hosts, so they can be brought back.
    for (const p of reply?.peers || []) {
      if (!p.hidden || shown.has(p.origin)) continue;
      shown.add(p.origin);
      rows.push({ key: `o:${p.origin}`, model: { dot: 'idle', name: p.name, tag: 'hidden', state: p.origin, actions: [['Unhide', 'unhide', p.id]] } });
    }
    // Addresses added by hand that have not answered as Veratheon yet.
    for (const m of reply?.manual || []) {
      if (shown.has(m.origin)) continue;
      shown.add(m.origin);
      rows.push({ key: `o:${m.origin}`, model: { dot: 'closed', name: m.origin, tag: 'added', state: m.error ? `not answering (${m.error})` : 'not answering', actions: [['Remove', 'remove', m.origin]] } });
    }
  }
  return rows;
}

let list = null;
let wasOpen = false;
function render() {
  if (!open()) { wasOpen = false; return; }
  $('#host-add').hidden = remoteHostMode();
  // Moves only while the sheet stays open: opening it shows the rows as they are.
  const animate = wasOpen;
  wasOpen = true;
  list ||= new KeyedList($('#hosts-list'), { animate: () => animate && document.visibilityState === 'visible' });
  if (!animate) list.primed = false;
  list.update(hostRows(hostList(), lastPeerReply()), draw);
}

export function initHostsSheet() {
  // After the settings sheet has opened (its own listener runs first).
  $('#settings-btn').addEventListener('click', () => { wasOpen = false; showError(''); render(); });
  onHostsChange(render);
  $('#hosts-refresh').addEventListener('click', async () => {
    const b = $('#hosts-refresh');
    b.disabled = true;
    try { await refreshPeers({ force: true }); } catch (e) { showError(e.message); } finally { b.disabled = false; }
  });
  $('#host-add').addEventListener('submit', async (e) => {
    e.preventDefault();
    const input = $('#host-add-input');
    const origin = input.value.trim();
    if (!origin) return;
    showError('');
    try {
      await peerAction('add', { origin });
      input.value = '';
    } catch (err) { showError(err.message); }
  });
}
