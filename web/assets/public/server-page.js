// The server page (SPEC-0018): one host at a glance. Its sessions and which devices have them
// open, the devices on it, whether other devices can reach it and how, the server itself,
// the other hosts, agents, and the server's recent log. One read, GET /api/host/overview,
// every few seconds while the page is open and the tab is visible.
//
// A page over the app, like Select text (edges.js createSurfaceView), at its own address:
// /server for the host that served the app, /server?host=<id> for another host (read through
// that host's own route, directly or relayed: hosts.js). The browser's Back closes it.
//
// Nothing jumps when it refreshes: every list is a KeyedList (rows that come grow in, rows
// that go collapse, the rest glide), text that changes cross-fades in place, numbers tick.
// When the host stops answering, the last answer stays, greyed, under a line that says so.

import { $, el } from './ui.js';
import { icon } from './icon.js';
import { iconEl } from './labels.js';
import { createSurfaceView } from './edges.js';
import { KeyedList, crossfade, tick } from './flip.js';
import { stateDot, patchState } from './rows.js';
import { show, hide } from './motion.js';
import { ask } from './ask.js';
import * as settings from './settings.js';
import { platformName } from './keys.js';
import { deviceId } from './agent.js';
import { localHost, getHost, hostList, onHostsChange, setPresence, askHostUpdate, updateWords, outdated, remoteHostMode } from './hosts.js';
import {
  uptime, when, stats, sessionWhat, sessionTitle, waitingWords, deviceWhere, deviceDoing, reachSummary, codeSpans,
  serviceWords, machineTailscaleWords, builtInWords, agoWords, logLine, sessionPlace,
} from './server-words.js';

const POLL_MS = 3000;
const FAILS_GONE = 2;      // reads in a row that fail before the host is called gone
const WORKING_MS = 4000;   // as the session list: active this recently is working
const ACTIONS_SHOWN = 8;   // agent actions listed

let hooks = {};
let view = null;           // its motion
let host = null;           // the Host shown
let data = null;           // its last answer
let fails = 0;
let otherVersion = false;  // the host speaks another interface version: never contacted, it asks to be updated
let timer = 0;
let gen = 0;               // bumps on every open, so an old read is dropped
let pushed = false;        // the page put /server in the history (Back closes it)
let built = false;
let waitingFor = null;     // the id in the address, of a host not known yet
const lists = {};          // section -> KeyedList
const setText = (node, text) => { if (node.textContent !== text) node.textContent = text; };

export const serverPageOpen = () => !!view?.open;

// ---------------------------------------------------------------- opening and closing

// hooks: { ready: Promise (the hosts are known), beforeOpen(), afterClose(), openSettings(section) }
export function initServerPage(h) {
  hooks = h;
  view = createSurfaceView($('#server-view'), $('#server-content'));
  $('#server-done').addEventListener('click', () => closeServerPage());
  $('#server-btn').addEventListener('click', () => openServerPage());
  // Escape closes it, before the terminal (which may still have the focus) takes the key.
  window.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape' || !view.open || document.querySelector('.sheet-wrap:not([hidden])')) return;
    closeServerPage();
    e.preventDefault();
    e.stopPropagation();
  }, true);
  window.addEventListener('popstate', () => syncToAddress({ fromHistory: true }));
  document.addEventListener('visibilitychange', () => { if (view.open && document.visibilityState === 'visible') poll(); });
  onHostsChange(() => {
    // A page opened at another host's address before the peers were known: that host, once it is.
    if (view.open && waitingFor && getHost(waitingFor)) { const h = getHost(waitingFor); waitingFor = null; openServerPage(h, { record: false }); return; }
    if (view.open && data) drawHosts();
  });
  // Which page this is, with every session-list read (hosts.js presenceQuery), so each host
  // can list the devices that have it open without a session.
  setPresence(() => ({ id: deviceId(), name: String(settings.get('deviceName') || platformName()), kind: platformName(), visible: document.visibilityState === 'visible' }));
  h.ready.then(() => syncToAddress());
}

// The page the address names, or none.
function addressHost() {
  const q = new URLSearchParams(location.search);
  if (remoteHostMode()) {
    if (q.get('panel') !== 'server') return null;
    const id = q.get('host');
    return id ? getHost(id) || { missingId: id } : localHost();
  }
  if (location.pathname !== '/server') return null;
  const id = q.get('host');
  return id ? getHost(id) || { missingId: id } : localHost();
}
function syncToAddress({ fromHistory = false } = {}) {
  const want = addressHost();
  if (!want) { if (view.open) closeServerPage({ fromHistory: true }); return; }
  if (want.missingId) { waitingFor = want.missingId; if (!view.open) openServerPage(localHost(), { record: false }); return; }
  waitingFor = null;
  if (!view.open || want !== host) openServerPage(want, { record: false, fromHistory });
}

export function openServerPage(h = localHost(), { record = true } = {}) {
  if (!h) return;
  const again = view.open && h === host;
  if (record) {
    let url;
    if (remoteHostMode()) {
      const q = new URLSearchParams(location.search);
      q.set('panel', 'server');
      if (h.local) q.delete('host');
      else q.set('host', h.id);
      url = `${location.pathname}?${q.toString()}`;
    } else {
      url = h.local ? '/server' : `/server?host=${encodeURIComponent(h.id)}`;
    }
    if (location.pathname + location.search !== url) {
      if (view.open && pushed) history.replaceState({ tyrantServer: true }, '', url);
      else { history.pushState({ tyrantServer: true }, '', url); pushed = true; }
    }
  }
  if (again) return;
  if (!view.open) hooks.beforeOpen?.();
  build();
  if (host !== h) {
    host = h;
    data = null;
    fails = 0;
    otherVersion = false;
    for (const l of Object.values(lists)) l.primed = false;
    resetPage();
  }
  gen++;
  view.show();
  const body = $('#server-body');
  body.scrollTop = 0;
  // The keyboard's focus leaves the terminal (a phone's keyboard goes down); the page scrolls
  // with the keys. It goes back where it was when the page closes (afterClose).
  body.tabIndex = -1;
  body.focus({ preventScroll: true });
  draw();
  poll();
}

export function closeServerPage({ fromHistory = false } = {}) {
  if (!view?.open) return;
  clearTimeout(timer);
  gen++;
  view.hide();
  if (!fromHistory) {
    if (remoteHostMode()) {
      const q = new URLSearchParams(location.search);
      if (q.get('panel') === 'server') {
        if (pushed) history.back();
        else {
          q.delete('panel');
          q.delete('host');
          const rest = q.toString();
          history.replaceState(null, '', location.pathname + (rest ? `?${rest}` : ''));
        }
      }
    } else if (location.pathname === '/server') {
      if (pushed) history.back();
      else history.replaceState(null, '', '/');
    }
  }
  pushed = false;
  hooks.afterClose?.();
}

// ---------------------------------------------------------------- reading

async function poll() {
  clearTimeout(timer);
  if (!view.open || !host) return;
  const g = gen;
  const h = host;
  let next = null;
  // A host on another interface version is not asked (hosts.js): it shows as one to update.
  if (h.usable) {
    try {
      const r = await h.api('/api/host/overview', { timeout: 5000 });
      if (r.ok) next = await r.json();
    } catch {}
  }
  if (g !== gen || h !== host) return;
  otherVersion = h.state === 'update';
  if (next) { data = next; fails = 0; }
  else if (!otherVersion) fails++;
  draw();
  if (document.visibilityState === 'visible') timer = setTimeout(poll, POLL_MS);
}

// ---------------------------------------------------------------- the page's frame

// The sections, made once: each a heading and a body that the drawing fills.
const SECTIONS = [
  ['sessions', 'Sessions'],
  ['devices', 'Devices'],
  ['tailscale', 'Tailscale'],
  ['server', 'Server'],
  ['hosts', 'Other hosts'],
  ['agents', 'Agents'],
  ['log', 'Log'],
];
function build() {
  if (built) return;
  built = true;
  const body = $('#server-body');
  const col = el('div', 'srv-col');
  const banner = el('div', 'srv-banner');
  banner.id = 'srv-banner';
  banner.setAttribute('role', 'status');
  banner.hidden = true;
  const hero = el('header', 'srv-hero');
  const top = el('div', 'srv-hero-top');
  const dot = el('span', 'hdot');
  dot.id = 'srv-dot';
  const name = el('h2', 'srv-name');
  name.id = 'srv-name';
  const tag = el('span', 'host-tag');
  tag.id = 'srv-tag';
  top.append(dot, name, tag);
  const nums = el('div', 'srv-stats');
  nums.id = 'srv-stats';
  for (const k of ['sessions', 'waiting', 'devices']) {
    const s = el('div', 'srv-stat');
    s.dataset.stat = k;
    const n = el('span', 'srv-num badge-num');
    tick(n, '–', false);
    s.append(n, el('span', 'srv-stat-label'));
    nums.append(s);
  }
  const reach = el('div', 'srv-reach');
  reach.id = 'srv-reach';
  reach.append(el('span', 'srv-reach-title'), el('span', 'srv-reach-detail'));
  hero.append(top, nums, reach);
  const grid = el('div', 'srv-grid');
  // Two columns on a wide screen (sessions and devices at the left), one on a phone.
  const left = el('div', 'srv-colpart srv-left');
  const right = el('div', 'srv-colpart srv-right');
  grid.append(left, right);
  for (const [key, title] of SECTIONS) {
    const sec = el('section', `srv-sec srv-sec-${key}`);
    sec.id = `srv-${key}`;
    sec.setAttribute('aria-label', title);
    const head = el('div', 'srv-sec-head');
    head.append(el('h3', '', title));
    const body2 = el('div', 'srv-sec-body');
    sec.append(head, body2);
    (key === 'sessions' || key === 'devices' ? left : key === 'log' ? grid : right).append(sec);
  }
  col.append(banner, hero, grid);
  body.append(col);

  // The lists.
  const list = (key, cls, parent = $(`#srv-${key} .srv-sec-body`)) => {
    const ul = el('ul', `srv-list ${cls}`);
    parent.append(ul);
    lists[key] = new KeyedList(ul, { animate: () => view.open && document.visibilityState === 'visible' });
    return ul;
  };
  list('sessions', 'srv-sessions');
  $('#srv-sessions .srv-sec-body').append(el('p', 'srv-empty', 'No sessions on this host.'));
  list('devices', 'srv-devices');
  $('#srv-devices .srv-sec-body').append(el('p', 'srv-empty', 'No device has this host open.'));
  list('tailscale', 'srv-kv');
  const next = el('div', 'srv-next');
  next.hidden = true;
  $('#srv-tailscale .srv-sec-body').append(next);
  list('server', 'srv-kv');
  const acts = el('div', 'srv-actions');
  $('#srv-server .srv-sec-body').append(acts);
  list('hosts', 'srv-hosts');
  list('agents', 'srv-kv');
  const settingsLink = el('button', 'btn small srv-link', 'Change in Settings');
  settingsLink.type = 'button';
  settingsLink.addEventListener('click', () => { const h = host; closeServerPage(); hooks.openSettings?.('agents', h); });
  $('#srv-agents .srv-sec-head').append(settingsLink);
  const agentsBody = $('#srv-agents .srv-sec-body');
  agentsBody.append(el('div', 'srv-sub-head', 'Called lately through veratheon mcp'));
  list('callers', 'srv-mini', agentsBody);
  agentsBody.append(el('div', 'srv-sub-head', 'What agents did'));
  list('actions', 'srv-mini', agentsBody);
  // The log: its lines, and a button to copy them.
  const copy = el('button', 'btn small srv-link', 'Copy');
  copy.type = 'button';
  copy.addEventListener('click', async () => {
    const text = (data?.log || []).map(logLine).join('\n');
    try { await navigator.clipboard.writeText(text); flash(copy, 'Copied'); } catch { flash(copy, 'Copy failed'); }
  });
  $('#srv-log .srv-sec-head').append(copy);
  const pre = el('pre', 'srv-log');
  pre.id = 'srv-log-text';
  pre.tabIndex = 0;
  pre.setAttribute('aria-label', 'The server’s recent log');
  $('#srv-log .srv-sec-body').append(pre, el('p', 'srv-note', 'This run only. Earlier lines: veratheon logs.'));
}

function flash(button, text) {
  const was = button.dataset.label || button.textContent;
  button.dataset.label = was;
  crossfade(button, () => setText(button, text));
  clearTimeout(button.flashTimer);
  button.flashTimer = setTimeout(() => crossfade(button, () => setText(button, was)), 1600);
}

// A new host: nothing of the last one shows.
function resetPage() {
  for (const l of Object.values(lists)) l.update([], DRAW.kv);
  $('#srv-log-text').textContent = '';
  for (const s of document.querySelectorAll('.srv-stat .srv-num')) tick(s, '–', false);
  $('#server-body').classList.remove('stale');
  $('#srv-banner').hidden = true;
}

// ---------------------------------------------------------------- drawing

function draw() {
  if (!built || !host) return;
  const animate = view.open && document.visibilityState === 'visible';
  drawHero(animate);
  drawBanner(animate);
  const body = $('#server-body');
  body.classList.toggle('stale', fails >= FAILS_GONE && !!data);
  body.classList.toggle('waiting', !data);
  if (!data) return;
  drawSessions();
  drawDevices();
  drawTailscale(animate);
  drawServer();
  drawHosts();
  drawAgents();
  drawLog();
}

function drawHero(animate) {
  const name = $('#srv-name');
  setText(name, host.name);
  const color = data?.host?.color ?? host.color;
  if (color) name.dataset.color = color; else delete name.dataset.color;
  const tag = $('#srv-tag');
  setText(tag, host.local ? 'this host' : host.via ? `via ${host.via}` : '');
  tag.hidden = !tag.textContent;
  const gone = fails >= FAILS_GONE || otherVersion;
  $('#srv-dot').dataset.state = !data && !gone ? 'connecting' : gone ? 'closed' : 'open';
  for (const s of stats(data)) {
    const box = $(`.srv-stat[data-stat="${s.key}"]`);
    tick(box.querySelector('.srv-num'), data ? String(s.n) : '–', animate && !!data);
    setText(box.querySelector('.srv-stat-label'), s.label);
    box.classList.toggle('hot', s.key === 'waiting' && s.n > 0);
  }
  const r = reachSummary(data?.reach);
  const line = $('#srv-reach');
  line.dataset.tone = data ? r.tone : 'unknown';
  const title = line.querySelector('.srv-reach-title');
  const detail = line.querySelector('.srv-reach-detail');
  const t = data ? r.title : '';
  const d = data ? (r.tone === 'ok' ? r.detail : r.next ? 'See Tailscale below' : '') : '';
  if (title.textContent !== t) crossfade(title, () => setText(title, t), animate && !!title.textContent);
  if (detail.textContent !== d) crossfade(detail, () => { setText(detail, d); detail.classList.toggle('mono', data && r.tone === 'ok'); }, animate && !!detail.textContent);
}

function drawBanner(animate) {
  const b = $('#srv-banner');
  let text = '';
  if (otherVersion) text = `${host.name} runs another version of Veratheon. Update it to see it here.`;
  else if (fails >= FAILS_GONE) text = data ? `Can’t reach ${host.name}. Showing what it said at ${when(data.now + (host.skew || 0))}.` : `Can’t reach ${host.name}.`;
  if (!text) { if (!b.hidden) { if (animate) hide(b); else b.hidden = true; } return; }
  if (b.textContent !== text) setText(b, text);
  if (b.hidden) { if (animate) show(b, { from: { y: -6, scale: 1, opacity: 0 } }); else b.hidden = false; }
}

// The host's clock against this device's, so "3 min ago" is right on a device whose clock is off.
const hostNow = () => (data ? data.now : Date.now());

// ---------------------------------------------------------------- sessions

function sessionModel(s) {
  const now = hostNow();
  const devices = data.devices;
  const viewers = s.viewers.map((id) => {
    const d = devices.find((x) => x.id === id);
    return d ? { id, name: d.name, inUse: d.inUse.includes(s.id), me: id === deviceId() } : null;
  }).filter(Boolean);
  return {
    title: sessionTitle(s),
    icon: s.agent ? { id: s.agent.id, icon: s.agent.icon, iconLight: s.agent.iconLight || '', scale: s.agent.scale || '', label: s.agent.label } : null,
    what: sessionWhat(s),
    place: sessionPlace(s),
    path: s.path,
    waiting: waitingWords(s),
    label: s.label || '',
    created: `started ${when(s.created, now)}`,
    createdTitle: new Date(s.created).toLocaleString(),
    active: `active ${agoWords(s.activity, now)}`,
    dot: s.attention ? 'attn' : now - s.activity < WORKING_MS ? 'working' : 'idle',
    dotTitle: s.attention ? waitingWords(s) : now - s.activity < WORKING_MS ? 'working' : 'idle',
    attnSeq: s.attention ? (s.attention.seq ?? s.attention.at ?? 1) : 0,
    viewers,
    sid: s.id,
  };
}

const DRAW = {
  // [label, value] rows (Tailscale, Server, Agents). value: text, or [{ text, code, link }].
  kv: {
    create() {
      const li = el('li', 'srv-kv-row');
      li.append(el('span', 'srv-k'), el('span', 'srv-v'));
      return li;
    },
    patch(li, prev, m, animate) {
      const k = li.querySelector('.srv-k:not(.xf-ghost)');
      const v = li.querySelector('.srv-v:not(.xf-ghost)');
      setText(k, m.k);
      li.classList.toggle('mono', !!m.mono);
      li.classList.toggle('sub', !!m.sub);
      li.dataset.tone = m.tone || '';
      if (!prev || JSON.stringify(prev.v) !== JSON.stringify(m.v)) crossfade(v, () => fillValue(v, m.v), animate);
    },
  },
  sess: {
    create() {
      const li = el('li', 'srv-sess');
      const row = el('div', 'srv-row');
      row.append(stateDot(), el('span', 'sess-icon'), el('span', 'srv-title'), el('span', 'srv-pill'));
      const close = el('button', 'srv-x');
      close.type = 'button';
      close.append(icon('close', { size: 16 }));
      close.addEventListener('click', () => closeSession(li.__model));
      row.append(close);
      const sub = el('div', 'srv-sub');
      sub.append(el('span', 'srv-what'), el('span', 'srv-place'));
      const meta = el('div', 'srv-sub srv-meta');
      meta.append(el('span', 'srv-when'), el('span', 'srv-active'));
      const viewers = el('div', 'srv-viewers');
      li.append(row, sub, meta, viewers);
      return li;
    },
    patch(li, prev, m, animate) {
      li.__model = m;
      const pick = (sel) => li.querySelector(`${sel}:not(.xf-ghost)`);
      const changed = new Set(Object.keys(m).filter((k) => !prev || JSON.stringify(prev[k]) !== JSON.stringify(m[k])));
      patchState(pick('.state'), prev, m, changed, animate);
      if (changed.has('icon')) { const old = pick('.sess-icon'); old.replaceWith(iconEl(m.icon ? { agent: m.icon } : {})); }
      for (const [sel, key] of [['.srv-title', 'title'], ['.srv-what', 'what'], ['.srv-place', 'place'], ['.srv-when', 'created'], ['.srv-active', 'active']]) {
        if (changed.has(key)) { const n = pick(sel); crossfade(n, () => setText(n, m[key]), animate); }
      }
      pick('.srv-when').title = m.createdTitle;
      pick('.srv-place').title = m.path;
      pick('.srv-place').classList.toggle('srv-path', !!m.icon);
      const x = pick('.srv-x');
      x.setAttribute('aria-label', `Close ${m.title}`);
      x.title = 'Close session…';
      const pill = pick('.srv-pill');
      if (changed.has('waiting')) crossfade(pill, () => { setText(pill, m.waiting); pill.hidden = !m.waiting; }, animate && (!!m.waiting || !!prev?.waiting));
      li.classList.toggle('attn', !!m.waiting);
      if (changed.has('viewers')) {
        const box = pick('.srv-viewers');
        crossfade(box, () => fillViewers(box, m.viewers), animate);
      }
    },
  },
  dev: {
    create() {
      const li = el('li', 'srv-dev');
      const row = el('div', 'srv-row');
      row.append(el('span', 'srv-dev-dot'), el('span', 'srv-title'), el('span', 'host-tag srv-me'), el('span', 'srv-when'));
      const sub = el('div', 'srv-sub');
      sub.append(el('span', 'srv-doing'), el('span', 'srv-where'));
      li.append(row, sub);
      return li;
    },
    patch(li, prev, m, animate) {
      const pick = (sel) => li.querySelector(`${sel}:not(.xf-ghost)`);
      for (const [sel, key] of [['.srv-title', 'name'], ['.srv-doing', 'doing'], ['.srv-where', 'where'], ['.srv-when', 'since']]) {
        if (!prev || prev[key] !== m[key]) { const n = pick(sel); crossfade(n, () => setText(n, m[key]), animate); }
      }
      const me = pick('.srv-me');
      setText(me, m.me ? 'this device' : '');
      me.hidden = !m.me;
      li.dataset.state = m.state;
      pick('.srv-dev-dot').title = m.state === 'using' ? 'In use' : m.state === 'open' ? 'Open' : 'In the background';
    },
  },
  host: {
    create() {
      const li = el('li', 'srv-host');
      const row = el('div', 'srv-row');
      row.append(el('span', 'hdot'), el('span', 'srv-title'));
      const open = el('button', 'btn small', 'Server');
      open.type = 'button';
      open.addEventListener('click', () => { const h = getHost(li.__model.id); if (h) openServerPage(h); });
      const upd = el('button', 'btn small srv-upd', 'Update');
      upd.type = 'button';
      upd.addEventListener('click', () => { const h = getHost(li.__model.id); if (h) askHostUpdate(h, () => {}, upd); });
      row.append(upd, open);
      const sub = el('div', 'srv-sub');
      sub.append(el('span', 'srv-state'), el('span', 'srv-build'), el('span', 'srv-count'));
      li.append(row, sub);
      return li;
    },
    patch(li, prev, m, animate) {
      li.__model = m;
      const pick = (sel) => li.querySelector(`${sel}:not(.xf-ghost)`);
      const dot = pick('.hdot');
      if (!prev || prev.dot !== m.dot) crossfade(dot, () => { dot.dataset.state = m.dot; }, animate, { through: false });
      for (const [sel, key] of [['.srv-title', 'name'], ['.srv-state', 'state'], ['.srv-build', 'build'], ['.srv-count', 'count']]) {
        if (!prev || prev[key] !== m[key]) { const n = pick(sel); crossfade(n, () => setText(n, m[key]), animate); }
      }
      if (m.color) li.dataset.color = m.color; else delete li.dataset.color;
      pick('.srv-upd').hidden = !m.canUpdate;
      li.querySelector('.btn:not(.srv-upd)').disabled = !m.canOpen;
    },
  },
  mini: {
    create() { const li = el('li', 'srv-mini-row'); li.append(el('span', 'srv-mini-what'), el('span', 'srv-mini-when')); return li; },
    patch(li, prev, m, animate) {
      li.classList.toggle('empty', !m.when);
      for (const [sel, key] of [['.srv-mini-what', 'what'], ['.srv-mini-when', 'when']]) {
        const n = li.querySelector(`${sel}:not(.xf-ghost)`);
        if (!prev || prev[key] !== m[key]) crossfade(n, () => setText(n, m[key]), animate);
      }
    },
  },
};

function fillValue(node, v) {
  node.textContent = '';
  if (v == null) return;
  if (typeof v === 'string') { node.textContent = v; return; }
  for (const p of v) {
    if (p.link) { const a = el('a', '', p.text); a.href = p.text; a.target = '_blank'; a.rel = 'noopener'; node.append(a); }
    else node.append(p.code ? el('code', '', p.text) : document.createTextNode(p.text));
  }
}

function fillViewers(box, viewers) {
  box.textContent = '';
  if (!viewers.length) { box.append(el('span', 'srv-nobody', 'Not open on any device')); return; }
  for (const v of viewers) {
    const chip = el('span', `srv-chip${v.inUse ? ' using' : ''}${v.me ? ' me' : ''}`, v.me ? `${v.name} (this device)` : v.name);
    chip.title = v.inUse ? `${v.name}: the device in use on this session` : `${v.name} has it open`;
    box.append(chip);
  }
}

function drawSessions() {
  const items = data.sessions.map((s) => ({ key: s.id, model: sessionModel(s) }));
  lists.sessions.update(items, DRAW.sess);
  $('#srv-sessions .srv-empty').hidden = items.length > 0;
}

async function closeSession(m) {
  const h = host;
  const yes = await ask({ title: `Close ${m.title}?`, text: 'Whatever runs in it ends. Its devices see it close.', ok: 'Close session', danger: true });
  if (!yes || h !== host) return;
  try {
    const r = await h.api(h.sessionPath(m.sid), { method: 'DELETE' });
    if (!r.ok && r.status !== 404) throw new Error((await r.json().catch(() => ({}))).error || 'The host refused');
  } catch (e) { await ask({ title: 'Could not close it', text: e.message, ok: 'OK' }); }
  hooks.sessionsChanged?.(h);
  poll();
}

// ---------------------------------------------------------------- devices

function drawDevices() {
  const now = hostNow();
  const items = data.devices.map((d) => ({
    key: d.id,
    model: {
      name: d.name,
      doing: deviceDoing(d, data.sessions),
      where: [d.kind && d.kind !== d.name ? d.kind : '', deviceWhere(d)].filter(Boolean).join(' · '),
      since: d.sessions.length ? `since ${when(d.since, now)}` : `seen ${agoWords(d.seen || d.since, now)}`,
      me: d.id === deviceId(),
      state: d.inUse.length ? 'using' : d.visible ? 'open' : 'away',
    },
  }));
  lists.devices.update(items, DRAW.dev);
  $('#srv-devices .srv-empty').hidden = items.length > 0;
}

// ---------------------------------------------------------------- Tailscale

function drawTailscale(animate) {
  const r = reachSummary(data.reach);
  const rows = [];
  rows.push({ k: 'Other devices', v: r.title.replace(/^Other devices /, '').replace(/^./, (c) => c.toUpperCase()), tone: r.tone });
  if (r.tone === 'ok') {
    rows.push({ k: 'Address', v: codeSpans(r.detail) });
    if (r.via) rows.push({ k: 'By way of', v: r.via.charAt(0).toUpperCase() + r.via.slice(1) });
  } else if (r.detail) rows.push({ k: 'Why', v: r.detail });
  rows.push({ k: 'This machine’s Tailscale', v: machineTailscaleWords(data.tailscale?.machine) });
  rows.push({ k: 'Built-in Tailscale', v: builtInWords(data.tailscale?.builtIn) });
  for (const [k, v] of data.tailscale?.builtIn?.rows || []) rows.push({ k, v: codeSpans(v), sub: true });
  lists.tailscale.update(rows.map((m) => ({ key: m.sub ? `b:${m.k}` : m.k, model: m })), DRAW.kv);
  // What to run: the command on a line of its own, to copy.
  const next = $('#srv-tailscale .srv-next');
  const text = r.tone === 'ok' ? '' : r.next;
  if (next.dataset.text === text) return;
  next.dataset.text = text;
  const fill = () => {
    next.textContent = '';
    if (!text) { next.hidden = true; return; }
    next.hidden = false;
    next.append(el('div', 'srv-next-head', 'To fix it'));
    const line = el('div', 'srv-next-line');
    fillValue(line, codeSpans(text));
    next.append(line);
    const cmd = codeSpans(text).find((p) => p.code);
    if (cmd) {
      const b = el('button', 'btn small', 'Copy command');
      b.type = 'button';
      b.addEventListener('click', async () => { try { await navigator.clipboard.writeText(cmd.text); flash(b, 'Copied'); } catch { flash(b, 'Copy failed'); } });
      next.append(b);
    }
  };
  if (next.hidden && text) { fill(); if (animate) { next.hidden = true; show(next); } }
  else if (!text) { if (animate) hide(next, { onDone: fill }); else fill(); }
  else crossfade(next, fill, animate);
}

// ---------------------------------------------------------------- the server

function drawServer() {
  const s = data.server;
  const now = hostNow();
  const wsList = data.workspaces || [];
  const wsVal = wsList.length
    ? wsList.map((w) => w.slug).join(', ')
    : codeSpans('None (veratheon workspace init <slug>)');
  const rows = [
    { k: 'Build', v: s.builtAt ? `${s.build} · built ${when(Date.parse(s.builtAt), now)}` : s.build, mono: true },
    { k: 'Running since', v: `${when(s.startedAt, now)} · up ${uptime(now - s.startedAt)}` },
    { k: 'Port', v: String(s.port), mono: true },
    { k: 'As the service', v: serviceWords(s.service) },
    { k: 'System', v: s.os },
    { k: 'Runtime', v: s.go || s.node || 'unknown', mono: true },
    { k: 'tmux', v: s.tmux || 'unknown', mono: true },
    { k: 'MCP', v: s.mcp?.mounted ? `${s.mcp.endpoint} · veratheon mcp` : 'Off', mono: true },
    { k: 'Workspaces', v: wsVal, mono: wsList.length > 0 },
    { k: 'Settings folder', v: s.configDir, mono: true },
  ];
  lists.server.update(rows.map((m) => ({ key: m.k, model: m })), DRAW.kv);
  const acts = $('#srv-server .srv-actions');
  const u = updateWords(host.update) || (data.update?.state === 'running' ? { text: 'updating…' } : null);
  const behind = outdated({ committedAt: s.committedAt }, hostList());
  const words = u ? u.text : behind ? 'Another host runs newer code' : '';
  const canUpdate = !!s.canUpdate;
  const key = `${canUpdate}|${words}|${host.update?.state || ''}`;
  if (acts.dataset.key === key) return;
  acts.dataset.key = key;
  acts.textContent = '';
  if (canUpdate) {
    const b = el('button', 'btn small', 'Update…');
    b.type = 'button';
    b.title = 'Pull the latest Veratheon here and restart it; its sessions keep running';
    b.disabled = host.update?.state === 'running';
    b.addEventListener('click', () => askHostUpdate(host, () => poll(), b));
    acts.append(b);
  }
  if (words) acts.append(el('span', `srv-act-note${behind && !u ? ' warn' : ''}`, words));
  acts.append(el('span', 'srv-act-note faint', 'Restart: veratheon restart, on the host.'));
}

// ---------------------------------------------------------------- other hosts

function drawHosts() {
  if (!data || !lists.hosts) return;
  // What this page knows of every host (hosts.js: its own polls), and the host shown's own
  // peer list for hosts this page has not met.
  const all = hostList();
  const items = [];
  const STATE = { connected: 'connected', connecting: 'connecting…', update: 'needs update', reload: 'reload to connect' };
  for (const h of all) {
    if (h === host) continue;
    const u = updateWords(h.update);
    items.push({
      key: h.id,
      model: {
        id: h.id, name: h.name, color: h.color || '',
        dot: { connected: 'open', connecting: 'connecting', unreachable: 'closed' }[h.state] || 'idle',
        state: u?.text || (h.state === 'connected' && h.via ? `connected via ${h.via}` : STATE[h.state] || 'unreachable'),
        build: h.build ? `build ${h.build}` : '',
        count: h.state === 'connected' || h.sessions.length ? `${h.sessions.length} session${h.sessions.length === 1 ? '' : 's'}` : '',
        canOpen: h.usable,
        canUpdate: (h.usable || h.state === 'update') && h.state !== 'unreachable' && h.update?.state !== 'running' && (h.state === 'update' || outdated(h, all)),
      },
    });
  }
  for (const p of data.peers || []) {
    if (items.some((i) => i.key === p.id) || p.id === localHost()?.id || p.id === host.id) continue;
    items.push({ key: p.id, model: { id: p.id, name: p.name, color: p.color || '', dot: p.reachable ? 'open' : 'closed', state: p.reachable ? `reached by ${host.name}` : `unreachable from ${host.name}`, build: p.build ? `build ${p.build}` : '', count: '', canOpen: false, canUpdate: false } });
  }
  lists.hosts.update(items, DRAW.host);
  $('#srv-hosts').hidden = !items.length;
}

// ---------------------------------------------------------------- agents

function drawAgents() {
  const a = data.agents || {};
  const now = hostNow();
  lists.agents.update([
    { key: 'control', model: { k: 'Agent control', v: a.enabled ? 'On' : 'Off', tone: a.enabled ? 'ok' : '' } },
    { key: 'typing', model: { k: 'Agents typing in terminals', v: a.terminals ? 'On' : 'Off', tone: a.terminals ? 'ok' : '' } },
  ], DRAW.kv);
  const callers = (a.callers || []).map((c) => ({ key: c.agent, model: { what: c.session ? `${c.agent} · in ${c.session}` : c.agent, when: agoWords(c.at, now) } }));
  lists.callers.update(callers.length ? callers : [{ key: '-', model: { what: 'None today', when: '' } }], DRAW.mini);
  const acts = (a.log || []).slice(0, ACTIONS_SHOWN).map((e) => ({ key: `${e.at}:${e.agent}:${e.action}`, model: { what: `${e.agent}${e.session ? ` · ${e.session}` : ''}: ${e.action}`, when: agoWords(e.at, now) } }));
  lists.actions.update(acts.length ? acts : [{ key: '-', model: { what: 'Nothing since the server started', when: '' } }], DRAW.mini);
}

// ---------------------------------------------------------------- the log

function drawLog() {
  const pre = $('#srv-log-text');
  const lines = data.log || [];
  const sig = lines.length ? `${lines.length}:${lines[lines.length - 1].at}:${lines[lines.length - 1].text}` : '';
  if (pre.dataset.sig === sig) return;
  pre.dataset.sig = sig;
  // Kept at the bottom when it was there; a reader scrolled up stays where they are.
  const atBottom = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 8;
  pre.textContent = '';
  if (!lines.length) pre.append(el('span', 'srv-log-empty', 'Nothing logged yet.'));
  for (const l of lines) {
    const line = el('span', `srv-log-line ${l.level}`, `${logLine(l)}\n`);
    pre.append(line);
  }
  if (atBottom) pre.scrollTop = pre.scrollHeight;
}

// For the tests and the console.
window.tyrantServerPage = { open: openServerPage, close: closeServerPage, get data() { return data; } };
