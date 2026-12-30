// Hosts: the machines whose sessions this page shows, and the only way the page
// talks to any of them.
//
// One Host object per machine: the one that served the page (origin '', so its requests stay
// relative and same-origin) and each peer the serving host lists. Every request and socket
// for a session goes through its host's api() / url() / wsUrl(), so a peer's session works
// exactly as a local one, with its bytes going straight between this device and that peer.
// Static files (the app, xterm, highlight.js, icons) always come from the serving origin.
//
// When this device cannot reach a peer at its own address but the serving host can,
// the page goes through the serving host's relay instead (/peer/<id>/...). A peer is
// tried directly first; when that fails and the relay answers, the relay is used, and the
// direct way is tried again now and then in the background. A page opened at a loopback
// address uses the relay for every peer from the start: no peer trusts a loopback origin.
//
// A session is known by its host and its tmux id together (sessionKey): ids repeat between
// hosts. With a single host this is the same code with a list of one.

// The version of the host interface this page speaks (hostcfg.InterfaceVersion on the
// server). A host that reports another one, or none, is listed as needing an update and not used.
const INTERFACE_VERSION = 2;

// How long a poll may take before the host counts as not answering, and how many polls in a
// row must fail before it is shown as unreachable (one lost packet should not flash the list).
const POLL_TIMEOUT_MS = 4000;
const FAILS_UNREACHABLE = 2;
// How often a host reached through the relay is tried directly again.
const DIRECT_RETRY_MS = 60000;

// ---------------------------------------------------------------- session keys

const SID_RE = /^\$\d+$/;

export const sessionKey = (hostId, sid) => `${hostId}/${sid}`;

// { hostId, sid } of a key, or null. Host ids never contain '/', tmux ids never do either.
function parseKey(key) {
  if (typeof key !== 'string') return null;
  const i = key.lastIndexOf('/');
  if (i <= 0) return null;
  const hostId = key.slice(0, i), sid = key.slice(i + 1);
  return SID_RE.test(sid) ? { hostId, sid } : null;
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
  if (!p || typeof p.id !== 'string' || typeof p.origin !== 'string' || !/^https?:\/\/[^\s/]+$/.test(p.origin)) return null;
  let status = null;
  if (p.interface !== INTERFACE_VERSION) status = 'update';
  else if (allowed && !allowed.has(p.origin)) status = 'reload';
  else if (!p.trusted) status = 'unreachable';
  return { id: p.id, name: String(p.name || p.id), color: typeof p.color === 'string' ? p.color : '', origin: p.origin, build: p.build || '', committedAt: Number.isFinite(p.committedAt) ? p.committedAt : 0, interface: p.interface, lastSeen: p.lastSeen || null, reachable: !!p.reachable, cloudLinked: typeof p.cloudLinked === 'boolean' ? p.cloudLinked : null, forced: status };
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
// them into the page (<meta name="veratheon-peer-origins">), or null when the page has none.
function allowedFromMeta(content) {
  if (typeof content !== 'string') return null;
  return new Set(content.split(/\s+/).filter((o) => /^https?:\/\/[^\s/]+$/.test(o)));
}

// Whether the page was opened at a loopback address (http://127.0.0.1:8372 on the host
// itself): an origin no peer trusts, so peers are reached only through the relay.
function isLoopbackPage(loc) {
  return !!loc && loc.protocol === 'http:' && /^(127(\.\d{1,3}){3}|localhost|\[::1\])$/.test(loc.hostname);
}

// The ways to try a host's list in, as `relay` flags: the serving host and any direct-only
// host (cloud-linked hosts and HTTPS peers) only directly; a relay-only host (loopback
// HTTP page) only through the relay; any other peer the way that worked last, then the other.
function routeOrder(h) {
  if (h.local || h.directOnly) return [false];
  if (h.relayOnly) return [true];
  return h.relay ? [true, false] : [false, true];
}

// The serving host first, then the peers by name (then id, so the order never jitters).
function orderHosts(list) {
  return [...list].sort((a, b) => (b.local - a.local) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base' }) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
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
    this.color = '';          // the owner's colour for it, or none
    this.interface = INTERFACE_VERSION;
    this.cloudLinked = null;      // true/false when reported by the host, null on older builds
    this.cloudManaged = false;    // loaded directly from veratheon.com (Supabase) with its own token
    this.directOnly = false;      // never fall back to relaying through another host
    this.relayHost = null;        // gateway host used for relay (e.g. one-click link of unlinked peer)
    this.tailnetReachable = true; // whether a discovered unlinked peer answered its discovering host
    this.status = 'connecting';
    this.fails = 0;
    this.lastSeen = null;
    this.forced = null;           // a status imposed outside polls (update, reload, unlinked, unreachable)
    this.sessions = [];           // last known list, kept while unreachable
    this.now = 0;                 // the host's clock at that list
    this.relay = false;           // reached through another host's relay (loopback HTTP only)
    this.relayOnly = false;       // never directly (the page's origin is loopback HTTP)
    this.directTriedAt = 0;       // when the direct way was last tried while relayed
    this.update = null;           // latest GET /api/host/update reply
    this.updating = false;        // true while POST /api/host/update + restart is running
  }

  // The name of the host this one is reached through, or null when reached directly.
  get via() {
    if (!this.relay) return null;
    const gw = this.relayHost || local;
    return gw && gw !== this ? gw.name : null;
  }

  // What to show and whether to contact it: the imposed status, else the polls'.
  get state() { return this.forced || this.status; }
  // May be contacted for sessions / server page (an unreachable host is still tried: it may have woken).
  get usable() { return this.state !== 'update' && this.state !== 'reload' && this.state !== 'unlinked'; }
  // Polled for its sessions: not when a forced status says not to (update, reload, unlinked, untrusted).
  get pollable() { return !this.forced; }

  authToken(relay = this.relay) {
    if (relay && !this.local) {
      const gw = this.relayHost || local;
      return gw?.token || '';
    }
    return this.token;
  }

  authHeaders(extra = {}, relay = this.relay) {
    const tok = this.authToken(relay);
    return tok ? { ...extra, 'X-Veratheon-Token': tok } : extra;
  }

  url(path, relay = this.relay) {
    if (relay && !this.local) {
      const gw = this.relayHost || local;
      return `${gw ? gw.origin : ''}/peer/${encodeURIComponent(this.id)}${path}`;
    }
    return this.origin + path;
  }

  wsUrl(path, ticket = '') {
    const gw = this.relayHost || local;
    let full;
    if (this.origin && !this.relay) full = this.origin.replace(/^http/, 'ws') + path;
    else if (this.relay && !this.local && gw?.origin) full = gw.origin.replace(/^http/, 'ws') + `/peer/${encodeURIComponent(this.id)}${path}`;
    else full = `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}${this.url(path)}`;
    if (ticket) {
      full += (full.includes('?') ? '&' : '?') + `ticket=${encodeURIComponent(ticket)}`;
    } else if (ticket === null) {
      const tok = this.authToken(this.relay);
      if (tok) full += (full.includes('?') ? '&' : '?') + `token=${encodeURIComponent(tok)}`;
    }
    return full;
  }

  // Request a single-use, 30s WebSocket ticket via header auth so the long-lived browser
  // token stays out of WebSocket URLs. Falls back to ?token= (returns null) only for older
  // hosts that return 404 on /api/ws-ticket.
  async wsTicket() {
    const tok = this.authToken(this.relay);
    if (!tok) return '';
    const target = (this.relay && !this.local) ? (this.relayHost || local) : this;
    if (!target) return '';
    if (target._noWSTicket) return null;
    const init = {
      method: 'POST',
      cache: 'no-store',
      credentials: 'omit',
      headers: target.authHeaders({}, false),
    };
    if (typeof AbortSignal.timeout === 'function') init.signal = AbortSignal.timeout(POLL_TIMEOUT_MS);
    const r = await fetch(target.url('/api/ws-ticket', false), init);
    if (r.status === 404) {
      target._noWSTicket = true;
      return null;
    }
    if (!r.ok) throw new Error(`HTTP ${r.status}`);
    const data = await r.json();
    if (!data?.ticket) throw new Error('Missing WebSocket ticket');
    return data.ticket;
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
let peerGen = 0;
let loopbackPage = false;  // see isLoopbackPage
let remoteOrigin = '';     // non-empty when served from veratheon.com/app/<slug>
let linkedHostIds = null;  // Set of host_ids linked on veratheon.com (when served from /app/<slug>)
const linkWatchers = new Map();
const PEERS_EVERY_MS = 30000;

function metaContent(name) {
  return (typeof document !== 'undefined' && document.querySelector(`meta[name="${name}"]`)?.getAttribute('content') || '').trim();
}

function linkedFromMeta() {
  if (typeof document === 'undefined') return null;
  const el = document.querySelector('meta[name="veratheon-linked-hosts"]');
  if (!el) return null;
  return new Set((el.getAttribute('content') || '').split(/\s+/).filter(Boolean));
}

export const remoteHostMode = () => !!remoteOrigin;
export const cloudBackUrl = () => metaContent('veratheon-cloud-back');
export const localHost = () => local;

// Whether a peer is missing from Veratheon Cloud while the owner is using Cloud.
// Offline self-hosted setups (never linked to veratheon.com) stay completely quiet.
export function needsCloudLink(h) {
  const cloudActive = !!remoteOrigin || local?.cloudLinked === true;
  if (!cloudActive || !h) return false;
  if (h.state === 'unlinked') return h.tailnetReachable !== false;
  if (h.state !== 'connected' || !h.usable) return false;
  if (h.cloudLinked === true) return false;
  if (h.cloudLinked === false) return true;
  return !!linkedHostIds && !linkedHostIds.has(h.id);
}

function safeVerifyUrl(raw) {
  if (typeof raw !== 'string') return '';
  try {
    const u = new URL(raw);
    if (u.username || u.password) return '';
    if (u.pathname !== '/link') return '';
    const isLocal = /^(127(\.\d{1,3}){3}|localhost|\[::1\])$/.test(u.hostname);
    if (u.protocol === 'https:' && (u.hostname === 'veratheon.com' || u.hostname.endsWith('.veratheon.com') || u.origin === location.origin)) {
      return u.toString();
    }
    if (u.protocol === 'http:' && isLocal && isLoopbackPage(location)) return u.toString();
  } catch {}
  return '';
}

function watchHostLinked(hostId) {
  linkWatchers.get(hostId)?.();
  let stopped = false;
  let timer = 0;
  let ticks = 0;
  const stop = () => {
    stopped = true;
    clearTimeout(timer);
    if (linkWatchers.get(hostId) === stop) linkWatchers.delete(hostId);
  };
  const step = async () => {
    if (stopped) return;
    ticks++;
    if (ticks > 45) { stop(); return; }
    if (document.visibilityState === 'visible') {
      await refreshPeers({ force: true }).catch(() => {});
      if (stopped) return;
      const h = byId.get(hostId);
      if (h?.cloudLinked === true) {
        if (linkedHostIds) linkedHostIds.add(hostId);
        stop();
        hostsChanged();
        return;
      }
    }
    if (!stopped) timer = setTimeout(step, 2500);
  };
  timer = setTimeout(step, 2500);
  linkWatchers.set(hostId, stop);
  return stop;
}

// Start a Veratheon Cloud device-code link flow directly on `host`. For an unlinked peer
// discovered on veratheon.com (which has no cloud browser token yet), only this handshake
// goes through the linked tailnet host that discovered it; once approved, the page reloads
// and talks to the newly linked host directly.
export async function startHostLink(host) {
  const gw = remoteHostMode() && !host.cloudManaged
    ? (host.relayHost?.state === 'connected' ? host.relayHost : hostList().find((h) => h.cloudManaged && h.state === 'connected') || host.relayHost || local)
    : null;
  const r = gw
    ? await gw.api(`/peer/${encodeURIComponent(host.id)}/api/host/cloud/link`, { json: {}, timeout: 15000 })
    : await host.api('/api/host/cloud/link', { json: {}, timeout: 15000 });
  if (r.status === 404) {
    const err = new Error(`Update Veratheon on ${host.name} or run "veratheon link" on that machine.`);
    err.code = 'OLD_BUILD';
    throw err;
  }
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || `Could not start link on ${host.name}`);
  if (data.alreadyLinked) {
    host.cloudLinked = true;
    if (linkedHostIds) linkedHostIds.add(host.id);
    const needsReload = remoteHostMode() && !host.cloudManaged;
    if (needsReload) host.forced = 'reload';
    hostsChanged();
    return { alreadyLinked: true, needsReload };
  }
  const verifyUrl = safeVerifyUrl(data.verification_uri_complete);
  if (!verifyUrl) throw new Error('Host returned an unexpected verification address');
  const stopWatch = watchHostLinked(host.id);
  return { ...data, verification_uri_complete: verifyUrl, stopWatch };
}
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

// The serving host's identity (or, on veratheon.com, all linked hosts from the user's
// account), before anything else. On veratheon.com every linked host gets its own origin
// and browser token and connects directly without ever relying on another machine.
export async function initHosts() {
  remoteOrigin = metaContent('veratheon-host-origin').replace(/\/+$/, '');
  const cloudMeta = typeof document !== 'undefined' ? document.querySelector('meta[name="veratheon-cloud-hosts"]') : null;
  const cloudRaw = (cloudMeta?.getAttribute('content') || '').trim();
  cloudMeta?.remove();
  const tokenMeta = typeof document !== 'undefined' ? document.querySelector('meta[name="veratheon-host-token"]') : null;
  const remoteToken = (tokenMeta?.getAttribute('content') || '').trim();
  tokenMeta?.remove();
  const fallbackId = metaContent('veratheon-host-id') || 'local';
  const fallbackName = metaContent('veratheon-host-name') || 'this host';
  loopbackPage = isLoopbackPage(location);
  linkedHostIds = linkedFromMeta();
  allowedOrigins = allowedFromMeta(document.querySelector('meta[name="veratheon-peer-origins"]')?.getAttribute('content'));

  const bindCspListener = () => {
    // A connect-src refusal means a host the page was not allowed to reach. The page avoids it,
    // but a peer that appeared between page load and the peer list can slip through.
    document.addEventListener('securitypolicyviolation', (e) => {
      let origin = '';
      try { origin = new URL(e.blockedURI).origin.replace(/^ws/, 'http'); } catch { return; }
      for (const h of byId.values()) {
        if (h.origin && h.origin === origin && h.forced !== 'reload') { h.forced = 'reload'; hostsChanged(); }
      }
    });
  };

  let cloudEntries = [];
  if (cloudRaw) {
    try {
      const parsed = JSON.parse(cloudRaw);
      if (Array.isArray(parsed)) cloudEntries = parsed;
    } catch {}
  }

  if (cloudEntries.length) {
    for (const e of cloudEntries) {
      if (!e || typeof e.id !== 'string' || typeof e.origin !== 'string' || typeof e.token !== 'string') continue;
      const origin = e.origin.replace(/\/+$/, '');
      if (!/^https:\/\/[^\s/]+$/.test(origin) || !e.token) continue;
      const isPrimary = e.local === true || (!local && e.id === fallbackId);
      const h = new Host({ id: e.id, name: e.name || e.id, origin, token: e.token, local: isPrimary });
      h.cloudManaged = true;
      h.directOnly = true;
      h.cloudLinked = true;
      h.color = typeof e.color === 'string' ? e.color : '';
      h.build = typeof e.build === 'string' ? e.build : '';
      if (Number.isFinite(e.lastSeen)) h.lastSeen = e.lastSeen;
      byId.set(h.id, h);
      if (isPrimary) local = h;
    }
    if (!local && byId.size) {
      local = byId.values().next().value;
      local.local = true;
    }
    if (local) {
      if (!remoteOrigin) remoteOrigin = local.origin;
      bindCspListener();
      // Refresh each linked host's build/name/color directly in parallel without blocking
      // startup if one machine is offline or asleep.
      for (const h of byId.values()) {
        h.api('/api/build', { timeout: POLL_TIMEOUT_MS })
          .then((r) => (r.ok ? r.json() : null))
          .then((info) => {
            if (!info) return;
            if (info.host?.name) h.name = info.host.name;
            if (info.host) h.color = info.host.color || '';
            if (info.id) h.build = info.id;
            if (Number.isFinite(info.committedAt)) h.committedAt = info.committedAt;
            if (typeof info.host?.cloudLinked === 'boolean') h.cloudLinked = info.host.cloudLinked;
            hostsChanged();
          })
          .catch(() => {});
      }
      return { id: local.build, host: { id: local.id, name: local.name, color: local.color, cloudLinked: true } };
    }
  }

  const probe = new Host({ id: fallbackId, name: fallbackName, origin: remoteOrigin, token: remoteToken, local: true });
  let info = null;
  try {
    const r = await probe.api('/api/build', { timeout: POLL_TIMEOUT_MS });
    if (r.ok) info = await r.json();
  } catch {}
  const id = typeof info?.host?.id === 'string' ? info.host.id : fallbackId;
  local = new Host({ id, name: info?.host?.name || fallbackName, origin: remoteOrigin, token: remoteToken, local: true });
  if (remoteOrigin) {
    local.cloudManaged = true;
    local.directOnly = true;
  }
  local.build = info?.id || '';
  local.committedAt = Number.isFinite(info?.committedAt) ? info.committedAt : 0;
  local.color = info?.host?.color || '';
  local.cloudLinked = typeof info?.host?.cloudLinked === 'boolean' ? info.host.cloudLinked : (remoteOrigin ? true : null);
  byId.set(id, local);
  bindCspListener();
  return info;
}

// Read peer lists.
// - On veratheon.com: linked hosts connect directly from Supabase and never depend on peer
//   discovery; we ask every linked host for /api/peers solely to refresh its own metadata
//   and flag any UNLINKED tailnet machines (or newly linked machines that need a reload).
// - On a host's own URL: read the serving host's peer list (or another connected host's
//   when the serving host is unreachable: GAP-0009).
export async function refreshPeers({ force = false } = {}) {
  if (remoteHostMode()) {
    const allCloud = hostList().filter((h) => h.cloudManaged);
    const active = allCloud.filter((h) => force || h.state !== 'unreachable');
    const targets = active.length ? active : allCloud;
    const replies = (await Promise.all(
      targets.map(async (gw) => {
        const reply = await readPeers(gw, force);
        return reply ? { host: gw, reply } : null;
      }),
    )).filter(Boolean);
    if (!replies.length) return false;
    applyCloudPeers(replies);
    return true;
  }
  const reply = await readPeers(local, force);
  if (reply) { applyPeers(reply); return true; }
  for (const h of hostList()) {
    if (h.local || h.state !== 'connected' || !h.usable) continue;
    const r = await readPeers(h, force);
    if (r && r.self?.id === h.id) { applyOtherPeers(r, h); return true; }
  }
  return false;
}

async function readPeers(h, force = false) {
  try {
    const r = force
      ? await h.api('/api/peers/refresh', { json: {}, timeout: 15000 })
      : await h.api('/api/peers', { timeout: POLL_TIMEOUT_MS });
    return r.ok ? await r.json() : null;
  } catch { return null; }
}

// Bring a host in line with a peer entry (non-cloud mode).
function updateHost(p) {
  let h = byId.get(p.id);
  if (h?.cloudManaged) return;
  if (!h) {
    h = new Host({ id: p.id, name: p.name, origin: p.origin });
    if (loopbackPage) h.relay = h.relayOnly = true;
    else h.directOnly = true;
    byId.set(p.id, h);
  }
  if (h.origin !== p.origin) { h.origin = p.origin; h.status = 'connecting'; h.fails = 0; }
  // A CSP refusal seen on this page outlasts what the list says. Through the relay the
  // page's policy does not matter: the requests are to its own origin.
  const reload = h.forced === 'reload';
  let forced = reload ? 'reload' : p.forced;
  if (forced === 'reload' && h.relayOnly) forced = null;
  Object.assign(h, { name: p.name, color: p.color, build: p.build, committedAt: p.committedAt, interface: p.interface, cloudLinked: p.cloudLinked, forced });
  if (p.cloudLinked === true && linkedHostIds) linkedHostIds.add(h.id);
  if (!p.reachable && p.lastSeen && (!h.lastSeen || p.lastSeen > h.lastSeen)) h.lastSeen = p.lastSeen;
}

// Cloud mode peer discovery: never overwrite or remove cloud-linked hosts; surface only
// unlinked tailnet peers (flagged to link, never relayed for terminals) or newly linked
// peers that require a reload to receive their own token and connect directly.
function applyCloudPeers(replies) {
  const primaryReply = replies.find((x) => x.host === local)?.reply || replies[0].reply;
  peerReply = primaryReply;
  for (const { host: gw, reply } of replies) {
    if (reply.self?.name) gw.name = reply.self.name;
    if (reply.self) gw.color = reply.self.color || '';
    if (reply.self?.build) gw.build = reply.self.build;
    if (Number.isFinite(reply.self?.committedAt)) gw.committedAt = reply.self.committedAt;
    if (typeof reply.self?.cloudLinked === 'boolean') gw.cloudLinked = reply.self.cloudLinked;
  }

  const discovered = new Map();
  for (const { host: gw, reply } of replies) {
    for (const p of reply?.peers || []) {
      if (!p || p.hidden || typeof p.id !== 'string' || typeof p.origin !== 'string' || !/^https?:\/\/[^\s/]+$/.test(p.origin)) continue;
      if (byId.get(p.id)?.cloudManaged) continue;
      if (!p.trusted) continue;
      const prev = discovered.get(p.id);
      const better = !prev || (!prev.p.reachable && p.reachable) || (prev.gw.state !== 'connected' && gw.state === 'connected');
      if (better) discovered.set(p.id, { p, gw });
    }
  }

  for (const [id, h] of [...byId.entries()]) {
    if (!h.cloudManaged && !discovered.has(id)) byId.delete(id);
  }

  for (const [id, { p, gw }] of discovered) {
    let h = byId.get(id);
    if (!h) {
      h = new Host({ id, name: String(p.name || id), origin: p.origin });
      h.directOnly = true;
      byId.set(id, h);
    }
    const isLinked = p.cloudLinked === true || (p.cloudLinked == null && !!linkedHostIds?.has(id));
    let forced;
    if (p.interface !== INTERFACE_VERSION) forced = 'update';
    else if (isLinked) forced = 'reload';
    else forced = 'unlinked';
    Object.assign(h, {
      name: String(p.name || id),
      color: typeof p.color === 'string' ? p.color : '',
      origin: p.origin,
      build: p.build || '',
      committedAt: Number.isFinite(p.committedAt) ? p.committedAt : 0,
      interface: p.interface,
      cloudLinked: isLinked,
      tailnetReachable: !!p.reachable,
      relayHost: gw,
      relay: false,
      relayOnly: false,
      directOnly: true,
      forced,
    });
    if (isLinked && linkedHostIds) linkedHostIds.add(id);
    if (p.lastSeen && (!h.lastSeen || p.lastSeen > h.lastSeen)) h.lastSeen = p.lastSeen;
  }
  hostsChanged();
}

export function applyPeers(reply) {
  peerReply = reply;
  if (reply.self?.name) local.name = reply.self.name;
  if (reply.self) local.color = reply.self.color || '';
  if (reply.self?.build) local.build = reply.self.build;
  if (Number.isFinite(reply.self?.committedAt)) local.committedAt = reply.self.committedAt;
  if (typeof reply.self?.cloudLinked === 'boolean') local.cloudLinked = reply.self.cloudLinked;
  // Without the page's own word (an old page), the first list read is, within a moment,
  // the one the page's policy was made from.
  if (!allowedOrigins) allowedOrigins = new Set((reply.peers || []).filter((p) => !p.hidden).map((p) => p.origin));
  const wanted = peersFromReply(reply, allowedOrigins);
  const ids = new Set(wanted.map((p) => p.id));
  for (const [id, h] of [...byId.entries()]) if (id !== local.id && !h.cloudManaged && !ids.has(id)) byId.delete(id);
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
    const g = ++peerGen;
    clearTimeout(peerTimer);
    if (document.visibilityState === 'visible') await refreshPeers();
    if (g !== peerGen) return;
    peerTimer = setTimeout(tick, PEERS_EVERY_MS);
  };
  peerTimer = setTimeout(tick, PEERS_EVERY_MS);
  document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible') tick(); });
}

// A change asked of the peer list (refresh, add, remove, hide, unhide).
export async function peerAction(op, body = {}) {
  if (remoteHostMode()) {
    if (op === 'refresh') {
      await refreshPeers({ force: true });
      return peerReply;
    }
    const target = (op === 'hide' && body.id && byId.get(body.id)?.relayHost) ||
      (local?.state === 'connected' ? local : hostList().find((h) => h.cloudManaged && h.state === 'connected') || local);
    const r = await target.api(`/api/peers/${op}`, { json: body, timeout: 15000 });
    const data = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(data.error || 'The host refused that');
    await refreshPeers();
    return data;
  }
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

// Ask a host whether a newer verified GitHub Release is available (cached 15 min on the host).
export async function checkHostUpdate(host, { force = false } = {}) {
  if (!host || !host.usable || host.state === 'unreachable') return null;
  try {
    const r = await host.api(`/api/host/update${force ? '?force=1' : ''}`, { timeout: 15000 });
    if (!r.ok) return null;
    const info = await r.json();
    if (!info || typeof info !== 'object') return null;
    host.update = info;
    hostsChanged();
    return info;
  } catch {
    return null;
  }
}

export async function checkAllHostUpdates({ force = false } = {}) {
  const targets = hostList().filter((h) => h.usable && h.state === 'connected');
  await Promise.all(targets.map((h) => checkHostUpdate(h, { force })));
}

// Download, verify SHA-256, atomically install, and restart a host, then wait until it is back.
export async function updateHostBinary(host, { version = '', force = false, onStatus } = {}) {
  if (!host || host.updating) throw new Error('Update already in progress');
  const prevBuild = host.build || '';
  host.updating = true;
  hostsChanged();
  try {
    onStatus?.('Downloading & verifying…');
    const body = {};
    if (version) body.version = version;
    if (force) body.force = true;
    const r = await host.api('/api/host/update', { method: 'POST', json: body, timeout: 180000 });
    const data = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(data.error || `Update failed (HTTP ${r.status})`);
    if (!data.installed) {
      await checkHostUpdate(host, { force: true });
      return data;
    }
    onStatus?.(`Restarting ${host.name}…`);
    // Wait briefly for the server to begin restarting, then poll /api/build until the new build answers.
    await new Promise((res) => setTimeout(res, 900));
    const deadline = Date.now() + 35000;
    let sawDown = false;
    let fresh = null;
    while (Date.now() < deadline) {
      try {
        const br = await host.api('/api/build', { timeout: 2000 });
        if (br.ok) {
          const b = await br.json().catch(() => null);
          if (b?.id && (b.id !== prevBuild || sawDown || (data.to && b.version === data.to))) {
            fresh = b;
            break;
          }
        } else {
          sawDown = true;
        }
      } catch {
        sawDown = true;
      }
      await new Promise((res) => setTimeout(res, 700));
    }
    if (fresh?.id) host.build = fresh.id;
    host.update = {
      ...(host.update || {}),
      current: data.to || fresh?.version || host.update?.current || '',
      latest: data.to || host.update?.latest || '',
      updateAvailable: false,
      canUpdate: true,
      updating: false,
      restarting: false,
    };
    hostsChanged();
    return { ...data, build: fresh?.id || host.build };
  } finally {
    host.updating = false;
    hostsChanged();
  }
}
