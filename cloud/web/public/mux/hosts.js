// Hosts (SPEC-0010): the machines whose sessions this page shows, and the only way the page
// talks to any of them.
//
// One Host object per machine: the one that served the page (origin '', so its requests stay
// relative and same-origin) and each peer the serving host lists. Every request and socket
// for a session goes through its host's api() / url() / wsUrl(), so a peer's session works
// exactly as a local one, with its bytes going straight between this device and that peer.
// Static files (the app, xterm, highlight.js, icons) always come from the serving origin.
//
// When this device cannot reach a peer at its own address but the serving host can (the
// device's name lookup sends it elsewhere; BUG-0013), the page goes through the serving
// host's relay instead (/peer/<id>/..., relay.js on the server): the host's route. A peer is
// tried directly first; when that fails and the relay answers, the relay is used, and the
// direct way is tried again now and then in the background. A page opened at a loopback
// address uses the relay for every peer from the start: no peer trusts a loopback origin.
//
// A session is known by its host and its tmux id together (sessionKey): ids repeat between
// hosts. With a single host this is the same code with a list of one.
//
// The top half of this file is pure (no DOM, no network) so the unit tests run it in Node.

// The version of the host interface this page speaks (host.js INTERFACE_VERSION on the
// server). A host that reports another one, or none, is listed with an update mark and not used.
export const INTERFACE_VERSION = 2;

// How long a poll may take before the host counts as not answering, and how many polls in a
// row must fail before it is shown as unreachable (one lost packet should not flash the list).
export const POLL_TIMEOUT_MS = 4000;
export const FAILS_UNREACHABLE = 2;
// How often a host reached through the relay is tried directly again.
export const DIRECT_RETRY_MS = 60000;

// ---------------------------------------------------------------- session keys

const SID_RE = /^\$\d+$/;

export const sessionKey = (hostId, sid) => `${hostId}/${sid}`;

// { hostId, sid } of a key, or null. Host ids never contain '/', tmux ids never do either.
export function parseKey(key) {
  if (typeof key !== 'string') return null;
  const i = key.lastIndexOf('/');
  if (i <= 0) return null;
  const hostId = key.slice(0, i), sid = key.slice(i + 1);
  return SID_RE.test(sid) ? { hostId, sid } : null;
}

// Before hosts, the last session viewed was stored as a bare tmux id ("$3"), which can only
// have meant a session on the host that served the page. Rewritten once as a key on that
// host, so the owner's last session still opens. Returns whether anything changed.
export function migrateStorage(storage, localId) {
  let changed = false;
  try {
    const raw = storage.getItem('tyrant.last');
    if (raw == null) return false;
    const v = JSON.parse(raw);
    if (typeof v === 'string' && SID_RE.test(v)) {
      storage.setItem('tyrant.last', JSON.stringify(sessionKey(localId, v)));
      changed = true;
    }
  } catch {}
  return changed;
}

// ---------------------------------------------------------------- host state

// What a host is, as the page sees it:
//   connecting   listed, not answered yet
//   connected    its last poll answered
//   unreachable  polls fail, or the host that sent the peer list does not trust it
//   update       it speaks another interface version: listed, never contacted
//   reload       it appeared after the page loaded, so the page's Content-Security-Policy
//                does not let the page reach it (GAP-0006): a reload does
// A host's poll state after one poll: { status, fails, lastSeen }.
export function afterPoll(prev, ok, now) {
  if (ok) return { status: 'connected', fails: 0, lastSeen: now };
  const fails = (prev.fails || 0) + 1;
  // Never answered: still "connecting" until it has failed enough to say otherwise.
  const status = fails >= FAILS_UNREACHABLE ? 'unreachable' : prev.status === 'unreachable' ? 'unreachable' : prev.status || 'connecting';
  return { status, fails, lastSeen: prev.lastSeen || null };
}

// One peer entry of a GET /api/peers reply as the page keeps it, or null when malformed.
// status: null (whatever the page's own polls say), 'update' (another interface version,
// never contacted), 'reload' (not in the page's policy: GAP-0006) or 'unreachable' (the
// host that sent the list does not trust it: it is not vouched for as the owner's, so
// the page does not poll it either). That the sender could not reach it is no reason not
// to try: the page's own polls are the truth for this device (GAP-0009).
function peerEntry(p, allowed) {
  if (!p || typeof p.id !== 'string' || typeof p.origin !== 'string') return null;
  let status = null;
  if (p.interface !== INTERFACE_VERSION) status = 'update';
  else if (allowed && !allowed.has(p.origin)) status = 'reload';
  else if (!p.trusted) status = 'unreachable';
  return { id: p.id, name: String(p.name || p.id), color: typeof p.color === 'string' ? p.color : '', origin: p.origin, build: p.build || '', committedAt: Number.isFinite(p.committedAt) ? p.committedAt : 0, interface: p.interface, lastSeen: p.lastSeen || null, reachable: !!p.reachable, forced: status };
}

// The peers to show, from the serving host's GET /api/peers reply: hidden ones left out.
// `allowed` is the set of origins the page may contact (null when not known: then all may
// be tried).
export function peersFromReply(reply, allowed) {
  const out = [];
  for (const p of reply?.peers || []) {
    if (!p || p.hidden) continue;
    const e = peerEntry(p, allowed);
    if (e) out.push(e);
  }
  return out;
}

// The peers to learn of from another host's GET /api/peers reply, read when the serving
// host cannot be reached. `via` is the host it came from ({ id, origin }): its `self` is a
// peer to this page (at the origin the page already reaches it by), the serving host in its
// list is not, and neither is anything hidden there or on the serving host (`hiddenIds`).
// A reply whose `self` is not the host asked is ignored whole.
export function peersFromOtherHost(reply, via, localId, allowed, hiddenIds = new Set()) {
  const self = reply?.self;
  if (!self || self.id !== via.id) return [];
  const out = [];
  const me = peerEntry({ ...self, origin: via.origin, reachable: true, trusted: true }, allowed);
  if (me) out.push(me);
  for (const p of reply.peers || []) {
    if (!p || p.hidden || p.id === localId || p.id === via.id || hiddenIds.has(p.id)) continue;
    const e = peerEntry(p, allowed);
    if (e && !out.some((x) => x.id === e.id)) out.push(e);
  }
  return out;
}

// The origins the page's Content-Security-Policy lets it reach, as the serving host wrote
// them into the page (<meta name="tyrant-peer-origins">), or null when the page has none.
export function allowedFromMeta(content) {
  if (typeof content !== 'string') return null;
  return new Set(content.split(/\s+/).filter((o) => /^https?:\/\/[^\s/]+$/.test(o)));
}

// Whether the page was opened at a loopback address (http://127.0.0.1:8372 on the host
// itself): an origin no peer trusts, so peers are reached only through the relay.
export function isLoopbackPage(loc) {
  return !!loc && loc.protocol === 'http:' && /^(127(\.\d{1,3}){3}|localhost|\[::1\])$/.test(loc.hostname);
}

// The ways to try a host's list in, as `relay` flags: the serving host only directly; a
// relay-only host (loopback page) only through the relay; any other peer the way that
// worked last, then the other.
export function routeOrder(h) {
  if (h.local) return [false];
  if (h.relayOnly) return [true];
  return h.relay ? [true, false] : [false, true];
}

// The serving host first, then the peers by name (then id, so the order never jitters).
export function orderHosts(list) {
  return [...list].sort((a, b) => (b.local - a.local) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
}

// Whether a host runs older code than another host here: its commit is older than the
// newest commit any host reports (hosts on builds from before commits were reported say
// nothing, and are never marked by this). The page cannot know what the repository holds
// beyond that, so the newest host here is never marked.
export function outdated(h, hosts) {
  if (!h.committedAt) return false;
  const newest = Math.max(0, ...hosts.map((x) => x.committedAt || 0));
  return h.committedAt < newest;
}

// The words for a host's update in progress (startHostUpdate), or null.
export function updateWords(u) {
  if (!u) return null;
  if (u.state === 'running') return { text: 'updating…', title: 'Updating Veratheon and restarting. Sessions keep running.' };
  if (u.state === 'done') return { text: u.build ? `updated · ${u.build}` : 'updated', title: u.build ? `Now on build ${u.build}` : '' };
  return { text: 'update failed', title: u.message || 'The update did not finish.' };
}

// "just now", "2 min ago", "3 h ago", "4 days ago".
export function ago(ms, now = Date.now()) {
  if (!ms) return '';
  const s = Math.max(0, Math.round((now - ms) / 1000));
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  const d = Math.round(s / 86400);
  return `${d} day${d === 1 ? '' : 's'} ago`;
}

// ---------------------------------------------------------------- Host

export class Host {
  constructor({ id, name, origin = '', token = '', local = false }) {
    this.id = id;
    this.name = name || id;
    this.origin = origin;     // '' for the serving host
    this.token = token;       // per-host browser token when served from veratheon.com/app/<slug>
    this.local = local;
    this.build = '';
    this.committedAt = 0;     // when the commit it runs was made (0: not reported)
    this.color = '';          // the owner's colour for it (host.js HOST_COLORS), or none
    this.update = null;       // an update asked of it from this page: { state, build, message }
    this.interface = INTERFACE_VERSION;
    this.status = 'connecting';
    this.fails = 0;
    this.lastSeen = null;
    this.forced = null;       // a status the peer list imposes (update, reload, unreachable)
    this.sessions = [];       // last known list, kept while unreachable
    this.now = 0;             // the host's clock at that list
    this.relay = false;       // reached through the serving host's relay (BUG-0013)
    this.relayOnly = false;   // never directly (the page's origin is loopback)
    this.directTriedAt = 0;   // when the direct way was last tried while relayed
  }

  // The name of the host this one is reached through, or null when reached directly.
  get via() { return this.relay && local && local !== this ? local.name : null; }

  // What to show and whether to contact it: the peer list's word, else the polls'.
  get state() { return this.forced || this.status; }
  // May be contacted at all (an unreachable host is still tried: it may have woken).
  get usable() { return this.state !== 'update' && this.state !== 'reload'; }
  // Polled for its sessions: not when the peer list says it is out of reach for this page
  // (another version, outside the page policy, or not trusted by the host that listed it).
  get pollable() { return !this.forced; }

  authToken(relay = this.relay) {
    return relay && !this.local ? (local?.token || '') : this.token;
  }

  authHeaders(extra = {}, relay = this.relay) {
    const tok = this.authToken(relay);
    return tok ? { ...extra, 'X-Veratheon-Token': tok } : extra;
  }

  url(path, relay = this.relay) {
    if (relay && !this.local) return `${local ? local.origin : ''}/peer/${encodeURIComponent(this.id)}${path}`;
    return this.origin + path;
  }

  rawUrl(path, relay = this.relay) {
    const base = this.url(path, relay);
    const tok = this.authToken(relay);
    if (!tok) return base;
    return base + (base.includes('?') ? '&' : '?') + `token=${encodeURIComponent(tok)}`;
  }

  wsUrl(path) {
    let full;
    if (this.origin && !this.relay) full = this.origin.replace(/^http/, 'ws') + path;
    else if (this.relay && !this.local && local?.origin) full = local.origin.replace(/^http/, 'ws') + `/peer/${encodeURIComponent(this.id)}${path}`;
    else full = `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}${this.url(path)}`;
    const tok = this.authToken(this.relay);
    if (tok) full += (full.includes('?') ? '&' : '?') + `token=${encodeURIComponent(tok)}`;
    return full;
  }

  // fetch on this host. No credentials ever (the API uses none, and a peer refuses them);
  // a timeout, so a host that hangs fails instead of holding its caller forever.
  api(path, { timeout = 10000, json, ...opts } = {}) {
    const init = { cache: 'no-store', credentials: 'omit', ...opts };
    const hdrs = this.authHeaders(init.headers || {}, this.relay);
    if (Object.keys(hdrs).length) init.headers = hdrs;
    if (json !== undefined) {
      init.method ||= 'POST';
      init.headers = { 'Content-Type': 'application/json', ...init.headers };
      init.body = JSON.stringify(json);
    }
    if (timeout && !init.signal && typeof AbortSignal.timeout === 'function') init.signal = AbortSignal.timeout(timeout);
    return fetch(this.url(path), init);
  }

  sessionPath(sid, rest = '') { return `/api/sessions/${encodeURIComponent(sid)}${rest}`; }
}

// A GET of JSON on a host by one route, or null when it does not answer well.
async function getJson(h, path, relay) {
  try {
    const init = { cache: 'no-store', credentials: 'omit' };
    const hdrs = h.authHeaders({}, relay);
    if (Object.keys(hdrs).length) init.headers = hdrs;
    if (typeof AbortSignal.timeout === 'function') init.signal = AbortSignal.timeout(POLL_TIMEOUT_MS);
    const r = await fetch(h.url(path, relay), init);
    return r.ok ? await r.json() : null;
  } catch { return null; }
}

// Which page this is, said with every session-list read so a host can list the devices that
// have it open without a session (the server page, SPEC-0018): () => { id, name, kind,
// visible }, set by the page (server-page.js); nothing is said until then.
let presence = null;
export function setPresence(fn) { presence = fn; }
export function presenceQuery(p = presence?.()) {
  if (!p?.id) return '';
  const q = new URLSearchParams({ device: p.id, name: p.name || '', kind: p.kind || '', visible: p.visible ? '1' : '0' });
  return `?${q}`;
}

// A host's session list, or null when it cannot be reached by any route. Settles the
// host's route on the way: whichever way answers is the one its requests and sockets use.
export async function fetchList(h) {
  if (h.relay && !h.relayOnly && Date.now() - h.directTriedAt > DIRECT_RETRY_MS) tryDirect(h);
  for (const relay of routeOrder(h)) {
    const data = await getJson(h, `/api/sessions${presenceQuery()}`, relay);
    if (!data) continue;
    if (h.relay !== relay) {
      h.relay = relay;
      if (relay) h.directTriedAt = Date.now();
      hostsChanged();
    }
    return data;
  }
  return null;
}

// While a host is relayed, see in the background whether it answers directly again (as
// itself), and go back to the direct way if so.
function tryDirect(h) {
  h.directTriedAt = Date.now();
  getJson(h, '/api/build', false).then((b) => {
    if (b?.host?.id === h.id && h.relay && !h.relayOnly) { h.relay = false; hostsChanged(); }
  });
}

// ---------------------------------------------------------------- the set of hosts

const byId = new Map();
let local = null;
let allowedOrigins = null; // origins the page's CSP lets it reach (see allowedFromMeta)
let peerReply = null;      // the last GET /api/peers reply, for the settings sheet
const listeners = new Set();
let peerTimer = 0;
let loopbackPage = false;  // see isLoopbackPage
let remoteOrigin = '';     // non-empty when served from veratheon.com/app/<slug>
const PEERS_EVERY_MS = 30000;

function metaContent(name) {
  return (typeof document !== 'undefined' && document.querySelector(`meta[name="${name}"]`)?.getAttribute('content') || '').trim();
}

export const remoteHostMode = () => !!remoteOrigin;
export const cloudBackUrl = () => metaContent('veratheon-cloud-back');
export const localHost = () => local;
export const getHost = (id) => byId.get(id) || null;
export const hostList = () => orderHosts([...byId.values()]);
export const lastPeerReply = () => peerReply;
// Whether there is more than one host to show: decides headings, the host field and names
// in notices. A single host looks exactly as the app did before hosts.
export const multiHost = () => byId.size > 1;
export const connectedCount = () => [...byId.values()].filter((h) => h.state === 'connected').length;

// fn(): the set of hosts or a host's state changed.
export function onHostsChange(fn) { listeners.add(fn); return () => listeners.delete(fn); }
export function hostsChanged() { for (const fn of listeners) fn(); }

// The host of a session key, and its tmux id.
export function sessionRef(key) {
  const k = parseKey(key);
  const host = k && byId.get(k.hostId);
  return host ? { host, sid: k.sid } : null;
}

// The serving host's identity, before anything else (its id is half of every local key).
// When it cannot be asked, a placeholder id keeps the page working on its own origin.
export async function initHosts() {
  remoteOrigin = metaContent('veratheon-host-origin').replace(/\/+$/, '');
  const remoteToken = metaContent('veratheon-host-token');
  const fallbackId = metaContent('veratheon-host-id') || 'local';
  const fallbackName = metaContent('veratheon-host-name') || 'this host';

  const probe = new Host({ id: fallbackId, name: fallbackName, origin: remoteOrigin, token: remoteToken, local: true });
  let info = null;
  try {
    const r = await probe.api('/api/build', { timeout: POLL_TIMEOUT_MS });
    if (r.ok) info = await r.json();
  } catch {}
  const id = typeof info?.host?.id === 'string' ? info.host.id : fallbackId;
  local = new Host({ id, name: info?.host?.name || fallbackName, origin: remoteOrigin, token: remoteToken, local: true });
  loopbackPage = isLoopbackPage(location) || !!remoteOrigin;
  local.build = info?.id || '';
  local.committedAt = Number.isFinite(info?.committedAt) ? info.committedAt : 0;
  local.color = info?.host?.color || '';
  byId.set(id, local);
  allowedOrigins = allowedFromMeta(document.querySelector('meta[name="tyrant-peer-origins"]')?.getAttribute('content'));
  try { migrateStorage(localStorage, id); } catch {}
  // A connect-src refusal means a host the page was not allowed to reach (GAP-0006). The
  // page avoids it, but a peer that appeared between page and peer list slips through.
  document.addEventListener('securitypolicyviolation', (e) => {
    let origin = '';
    try { origin = new URL(e.blockedURI).origin.replace(/^ws/, 'http'); } catch { return; }
    for (const h of byId.values()) {
      if (h.origin && h.origin === origin && h.forced !== 'reload') { h.forced = 'reload'; hostsChanged(); }
    }
  });
  return info;
}

// Read the serving host's peer list and bring the set of hosts in line with it. When the
// serving host cannot be reached (it may be asleep while its peers work on), the hosts
// already known are kept, and any peer that answers is asked for its own list instead, to
// learn of changes (GAP-0009).
export async function refreshPeers() {
  const reply = await readPeers(local);
  if (reply) { applyPeers(reply); return true; }
  for (const h of hostList()) {
    if (h.local || h.state !== 'connected' || !h.usable) continue;
    const r = await readPeers(h);
    if (r && r.self?.id === h.id) { applyOtherPeers(r, h); return true; }
  }
  return false;
}

async function readPeers(h) {
  try {
    const r = await h.api('/api/peers', { timeout: POLL_TIMEOUT_MS });
    return r.ok ? await r.json() : null;
  } catch { return null; }
}

// Bring a host in line with a peer entry (peersFromReply / peersFromOtherHost).
function updateHost(p) {
  let h = byId.get(p.id);
  if (!h) {
    h = new Host({ id: p.id, name: p.name, origin: p.origin });
    if (loopbackPage) h.relay = h.relayOnly = true;
    byId.set(p.id, h);
  }
  if (h.origin !== p.origin) { h.origin = p.origin; h.status = 'connecting'; h.fails = 0; }
  // A CSP refusal seen on this page outlasts what the list says. Through the relay the
  // page's policy does not matter: the requests are to its own origin.
  const reload = h.forced === 'reload';
  let forced = reload ? 'reload' : p.forced;
  if (forced === 'reload' && h.relayOnly) forced = null;
  Object.assign(h, { name: p.name, color: p.color, build: p.build, committedAt: p.committedAt, interface: p.interface, forced });
  if (!p.reachable && p.lastSeen && (!h.lastSeen || p.lastSeen > h.lastSeen)) h.lastSeen = p.lastSeen;
}

export function applyPeers(reply) {
  peerReply = reply;
  if (reply.self?.name) local.name = reply.self.name;
  if (reply.self) local.color = reply.self.color || '';
  if (reply.self?.build) local.build = reply.self.build;
  if (Number.isFinite(reply.self?.committedAt)) local.committedAt = reply.self.committedAt;
  // Without the page's own word (an old page), the first list read is, within a moment,
  // the one the page's policy was made from.
  if (!allowedOrigins) allowedOrigins = new Set((reply.peers || []).filter((p) => !p.hidden).map((p) => p.origin));
  const wanted = peersFromReply(reply, allowedOrigins);
  const ids = new Set(wanted.map((p) => p.id));
  for (const id of [...byId.keys()]) if (id !== local.id && !ids.has(id)) byId.delete(id);
  for (const p of wanted) updateHost(p);
  hostsChanged();
}

// Another host's list, read while the serving host is away: hosts are added and updated,
// never removed (that host may simply not know one yet).
export function applyOtherPeers(reply, via) {
  const hidden = new Set(peerReply?.hidden || []);
  for (const p of peersFromOtherHost(reply, via, local.id, allowedOrigins, hidden)) updateHost(p);
  hostsChanged();
}

// Re-read the peer list now and then, and whenever the tab comes back.
export function startPeerRefresh() {
  const tick = async () => {
    clearTimeout(peerTimer);
    if (document.visibilityState === 'visible') await refreshPeers();
    peerTimer = setTimeout(tick, PEERS_EVERY_MS);
  };
  peerTimer = setTimeout(tick, PEERS_EVERY_MS);
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') tick(); });
}

// A change asked of the serving host's peer list (refresh, add, remove, hide, unhide).
export async function peerAction(op, body = {}) {
  const r = await local.api(`/api/peers/${op}`, { json: body, timeout: 15000 });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || 'The host refused that');
  applyPeers(data);
  return data;
}

// A host's name or colour, from whichever door the page came through (they are the host's
// own settings): { name } or { color }.
export async function setHostLook(host, look) {
  const r = await host.api('/api/host', { method: 'PUT', json: look });
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || 'Could not change the host');
  host.name = data.name;
  host.color = data.color || '';
  hostsChanged();
}
export const renameHost = (host, name) => setHostLook(host, { name });

// The owner's go-ahead, in Tyrant's own dialog (ask.js, loaded when asked: this module also
// runs under Node for its tests), then the update (from a heading's update mark or the Hosts
// list).
export async function askHostUpdate(h, after, from = null) {
  if (!h || h.update?.state === 'running') return;
  const { ask } = await import('./ask.js');
  const yes = await ask({
    title: `Update ${h.name}?`,
    text: 'It updates Veratheon and restarts. Its sessions keep running.',
    ok: 'Update',
    from,
  });
  if (!yes || h.update?.state === 'running') return;
  startHostUpdate(h, { onDone: () => { refreshPeers(); after?.(); } });
}

// Ask a host to update itself (`tyrant update` on it: update.js on the server), then follow
// it until it says how it went. Nothing is sent but the request: the host decides what runs.
// The host restarts on the way, so a few unanswered reads are expected.
const UPDATE_POLL_MS = 2000;
const UPDATE_GIVE_UP_MS = 16 * 60_000;
const UPDATE_SHOWN_MS = 60_000;
export async function startHostUpdate(h, { onDone } = {}) {
  if (h.update?.state === 'running') return;
  const show = (u) => { h.update = u; hostsChanged(); };
  const failed = (message) => {
    show({ state: 'failed', message });
    setTimeout(() => { if (h.update?.state === 'failed') show(null); }, 5 * UPDATE_SHOWN_MS);
  };
  let r, data = {};
  try {
    r = await h.api('/api/host/update', { method: 'POST', timeout: 15000 });
    data = await r.json().catch(() => ({}));
  } catch { return failed(`${h.name} did not answer.`); }
  if (r.status === 404 || r.status === 405 || r.status === 501) return failed(data.error || `${h.name} does not support in-app updates; rebuild or reinstall veratheon on it.`);
  if (!r.ok && r.status !== 409) return failed(data.error || `${h.name} refused the update.`);
  const startedAt = data.startedAt;
  show({ state: 'running' });
  const until = Date.now() + UPDATE_GIVE_UP_MS;
  while (Date.now() < until) {
    await new Promise((res) => setTimeout(res, UPDATE_POLL_MS));
    let s = null;
    try {
      const q = await h.api('/api/host/update', { timeout: 5000 });
      s = q.ok ? await q.json() : null;
    } catch {}
    if (!s || s.state === 'running' || (startedAt && s.startedAt !== startedAt)) continue;
    if (s.state === 'done') {
      show({ state: 'done', build: s.build });
      setTimeout(() => { if (h.update?.state === 'done') show(null); }, UPDATE_SHOWN_MS);
      onDone?.(h);
      return;
    }
    const lines = (s.output || '').trim().split('\n').slice(-3).join(' ');
    return failed(lines ? `The update failed: ${lines}` : 'The update failed.');
  }
  failed('No word from the update after a quarter of an hour.');
}
