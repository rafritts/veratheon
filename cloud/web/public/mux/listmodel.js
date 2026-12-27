// What the session list shows, as plain data: one entry per item of the list
// (a host's heading, a host's "No sessions" line, a session's row), each with a
// key that names it across redraws and the fields it draws. rows.js draws the
// entries and keyed.js / flip.js decide what changed.

import { labelsFor, userName, attentionWords, attentionText } from './labels.js';

// A host's state in words, for its heading.
function hostStateText(h, ago) {
  switch (h.state) {
    case 'connected': return h.via ? `via ${h.via}` : 'connected';
    case 'connecting': return 'connecting…';
    case 'unlinked': return h.tailnetReachable === false ? 'not linked · offline' : 'not linked';
    case 'update': return 'needs update';
    case 'reload': return 'reload to connect';
    default: return h.lastSeen ? `unreachable · seen ${ago(h.lastSeen)}` : 'unreachable';
  }
}

// The state dot's colour for a host state.
const HOST_DOT = { connected: 'open', connecting: 'connecting', unlinked: 'warn', unreachable: 'closed' };

// Actionable troubleshooting hint shown when a host cannot be reached, so the user isn't
// left staring at a bare "unreachable" badge.
export function unreachableTip(h) {
  const name = h?.name || 'this host';
  const origin = h?.origin || '';
  if (h?.forced === 'unreachable') {
    return {
      title: `${name} is not trusted by this host`,
      sub: origin,
      items: [
        'Make sure both machines are signed into the same Tailscale account.',
        'Link both machines to your Veratheon account with `veratheon link`.',
      ],
    };
  }
  return {
    title: `Can’t reach ${name}`,
    sub: origin,
    items: [
      'Is the machine online and Veratheon running? (`veratheon status`)',
      'Is Tailscale connected on both this device and the host?',
      'Check Tailscale Serve and DNS (no firewall or stale `/etc/hosts` entry).',
    ],
  };
}

export function unreachableSummary(h) {
  const name = h?.name || 'this host';
  if (h?.forced === 'unreachable') {
    return `${name} is not trusted by this host. Make sure both machines share the same Tailscale and Veratheon account.`;
  }
  return `Can’t reach ${name}. Check that it’s online, Veratheon is running (veratheon status), and Tailscale is connected on both devices.`;
}

function headModel(h, ago) {
  const words = hostStateText(h, ago);
  let slot;
  if (h.state === 'reload') slot = { kind: 'reload', text: words, title: 'Reload to connect directly to this host.', tip: null };
  else if (h.state === 'unlinked') slot = { kind: 'words', text: words, title: `${h.name} was found on your tailnet but is not linked to your Veratheon account yet.`, tip: null };
  else if (h.state === 'update') slot = { kind: 'words', text: words, title: `${h.name} speaks another version of Veratheon${h.build ? ` (build ${h.build})` : ''}. Update it (or this host) to use it from here.`, tip: null };
  else if (h.state === 'unreachable') slot = { kind: 'words', text: words, title: '', tip: unreachableTip(h) };
  else slot = { kind: 'words', text: words, title: '', tip: null };
  return {
    kind: 'head',
    hostId: h.id,
    state: h.state,
    dot: HOST_DOT[h.state] || 'idle',
    name: h.name,
    color: h.color || '',
    nameTitle: h.local && !h.cloudManaged ? `${h.name} (this page came from here)` : h.via ? `${h.origin}, reached through ${h.via}` : h.origin,
    slot,
    plusLabel: `New session on ${h.name}`,
    plusDisabled: !h.usable || h.state === 'unreachable',
    foot: false, // after the rows, in the flat list
  };
}

// A session's row. ctx: { currentKey, menuKey, stale, host }; host is the name of its host,
// shown as a small label first on the line under the title (the flat list, GAP-0007).
// onHost: { name, color } of its host whenever there is more than one (its tab shows the
// colour, tabModel), or null.
export function rowModel(s, { currentKey = null, menuKey = null, stale = false, host = null, hostColor = '', onHost = null } = {}) {
  const { primary, secondary } = labelsFor(s);
  const att = s.attention || null;
  const parts = [];
  if (host) parts.push({ key: 'host', cls: hostColor ? `sess-host hc-${hostColor}` : 'sess-host', text: host, title: `On ${host}` });
  if (att) parts.push({ key: 'attn', cls: 'sess-attn', text: attentionWords(att) });
  // A line an agent keeps current for the session (SPEC-0015, session op=label).
  if (s.label) parts.push({ key: 'label', cls: 'sess-label', text: s.label, title: 'Set by an agent in this session' });
  if (secondary) parts.push({ key: 'second', cls: s.agent ? 'sess-path' : 'sess-cmd', text: secondary });
  const named = userName(s);
  if (named) parts.push({ key: 'name', cls: 'sess-name', text: named });
  if (s.attached > 1) parts.push({ key: 'devices', cls: 'sess-devices', text: `open on ${s.attached} devices` });
  return {
    kind: 'sess',
    sessionKey: s.key,
    title: primary,
    icon: s.agent ? { id: s.agent.id, icon: s.agent.icon, iconLight: s.agent.iconLight, scale: s.agent.scale, label: s.agent.label } : null,
    dot: att ? 'attn' : s.working ? 'working' : 'idle',
    dotTitle: att ? attentionText(s) : s.working ? 'working' : 'idle',
    // Bumps when the session starts wanting attention again: the dot pulses once for it.
    attnSeq: att ? (att.seq ?? att.at ?? 1) : 0,
    parts,
    preview: s.preview?.length ? [...s.preview] : [],
    current: s.key === currentKey,
    menuOpen: s.key === menuKey,
    stale: !!stale,
    onHost: onHost ? { name: onHost.name, color: onHost.color || '' } : null,
    // Where it is, for a tab's name (tabNames): its directory, the name it was given (tmux's
    // own for a numbered one) and whether an agent runs there.
    where: { path: s.path || '', name: s.name || '', named, agent: !!s.agent },
  };
}

// ---------------------------------------------------------------- the tab strip

// A session's tab (tabs.js), from its row's model: what fits on a tab, and its name in words
// for a screen reader. What a row shows and a tab cannot (the line under the title, the
// preview) is the row itself, drawn on hover (tabs.js).
export function tabModel(row, name = null) {
  const attn = row.parts.find((p) => p.key === 'attn')?.text || '';
  const host = row.onHost?.name || '';
  const parts = name?.parts || [{ text: row.title, cls: 'main' }];
  const full = name?.full || row.title;
  const said = [name?.said || full, attn, row.stale ? 'host not answering' : '', host ? `on ${host}` : ''].filter(Boolean).join(', ');
  return {
    kind: 'tab',
    sessionKey: row.sessionKey,
    title: parts.map((p) => p.text).join(''),
    parts,
    full,
    icon: row.icon,
    dot: row.dot,
    dotTitle: row.dotTitle,
    attnSeq: row.attnSeq,
    current: row.current,
    menuOpen: row.menuOpen,
    stale: row.stale,
    hostColor: row.onHost?.color || '',
    label: said,
  };
}

// The last folder of a path, as a tab leads with it: ~ and / as themselves.
function leafOf(path) {
  const p = path.replace(/(.)\/+$/, '$1');
  if (p === '~' || p === '/') return p;
  return p.split('/').pop() || p;
}
// The folder it is in, written to go before the leaf ("work/", "~/", "/"), or '' for ~ and /.
function parentOf(path) {
  const segs = path.replace(/(.)\/+$/, '$1').split('/');
  if (segs.length < 2) return '';
  const up = segs[segs.length - 2];
  return up === '' ? '/' : `${up}/`;
}

// What each tab is called, all of them at once, since a name has to tell a tab from the
// others beside it. A shell's tab leads with its folder's own name (api-server, not
// ~/w/api-server), an agent's with its title. Where two would read the same, it gets the
// least that tells them apart: a shell its parent folder first (web/api-server), and then,
// like an agent with a title another has too, the session's own name after it. The full
// path is in the tab's hover card and its accessible name.
// Returns key -> { parts: [{ text, cls }], full, said }: cls 'main' is the name; 'ctx' is the
// parent before it, 'tag' what follows it. When a name has to be cut, the part the tabs
// share goes first and what tells them apart stays (style.css .tab-title).
export function tabNames(rows) {
  const base = new Map();
  for (const r of rows) {
    const w = r.where || { path: '', name: '', named: '', agent: true };
    const main = w.agent ? r.title : (w.path ? leafOf(w.path) : r.title);
    base.set(r.sessionKey, { r, w, main, ctx: '', tag: '' });
  }
  const groups = (pick) => {
    const g = new Map();
    for (const n of base.values()) { const k = pick(n); if (!g.has(k)) g.set(k, []); g.get(k).push(n); }
    return [...g.values()].filter((l) => l.length > 1);
  };
  const said = (n) => `${n.ctx}\u0000${n.main}\u0000${n.tag}`;
  // A shell: the parent folder first, where that separates it.
  for (const same of groups((n) => n.main)) {
    const shells = same.filter((n) => !n.w.agent && n.w.path);
    if (new Set(shells.map((n) => parentOf(n.w.path))).size < 2) continue; // it would not help
    for (const n of shells) n.ctx = parentOf(n.w.path);
  }
  // An agent with another's title: its folder after the title.
  for (const same of groups((n) => n.main)) {
    if (!same.some((n) => n.w.agent)) continue;
    for (const n of same) if (n.w.agent && n.w.path) n.tag = leafOf(n.w.path);
  }
  // Still the same: the session's own name (tmux's number as #3).
  for (const same of groups(said)) {
    for (const n of same) {
      const nm = n.w.named || (n.w.name ? `#${n.w.name}` : '');
      if (nm) n.tag = n.tag ? `${n.tag} · ${nm}` : nm;
    }
  }
  const out = new Map();
  for (const [key, n] of base) {
    const parts = [];
    if (n.ctx) parts.push({ text: n.ctx, cls: 'ctx' });
    parts.push({ text: n.main, cls: 'main' });
    if (n.tag) parts.push({ text: ` · ${n.tag}`, cls: 'tag' });
    const full = n.w.agent ? (n.w.path ? `${n.r.title} (in ${n.w.path})` : n.r.title) : (n.w.path || n.r.title);
    // Read out: the full path, and the session's name where that is what tells it apart.
    const said = !n.w.agent && n.tag ? `${full} (${n.tag})` : full;
    out.set(key, { parts, full, said });
  }
  return out;
}

// The strip's items, from the list's own (listItems), in the list's order: a tab per session,
// then, for each host that is not simply connected (not answering, connecting, needing an
// update or a reload), its heading as one small chip, so trouble with a host is still seen.
// Each tab keeps the row's model too (row), for the hover card.
export function tabItems(items) {
  const tabs = [], hosts = [];
  const names = tabNames(items.filter((i) => i.model.kind === 'sess').map((i) => i.model));
  for (const { key, model } of items) {
    if (model.kind === 'sess') tabs.push({ key, model: tabModel(model, names.get(model.sessionKey)), row: model });
    else if (model.kind === 'head' && (model.state !== 'connected' || model.slot.kind !== 'words')) hosts.push({ key, model: { ...model, foot: true } });
  }
  return { tabs, hosts };
}

// Every item of the list, in order. With one host there are no headings, just its rows.
//   hosts     [{ host, sessions }] in order
//   multi     whether there is more than one host (headings shown)
//   flat      with more than one host, the sessions in this one order (flatOrder) instead
//             of under their hosts: each row names its host, and the hosts' headings (their
//             state, reload, update mark and +) follow the rows, one line each
//   staleOf   session -> whether its host is not answering
//   ago       ms timestamp -> words ("5s ago")
// Returns { items: [{ key, model }], attention } where attention counts the rows (other than
// the one on screen, and not on a host that is not answering) that want the user.
export function listItems({ hosts, multi, flat = null, currentKey = null, menuKey = null, staleOf = () => false, needsLink = () => false, ago = () => '' }) {
  const items = [];
  let attention = 0;
  const all = hosts.map(({ host }) => host).filter(Boolean);
  const byId = new Map(all.map((h) => [h.id, h]));
  const addRow = (s, host, hostColor) => {
    const stale = staleOf(s);
    const onHost = multi ? byId.get(s.hostId) || null : null;
    const model = rowModel(s, { currentKey, menuKey, stale, host, hostColor, onHost });
    if (s.attention && !model.current && !stale) attention++;
    items.push({ key: s.key, model }); // the session key itself, as the row has always been known
  };
  if (multi && flat) {
    const byHost = new Map(hosts.map(({ host }) => [host.id, host]));
    for (const s of flat) addRow(s, byHost.get(s.hostId)?.name || s.hostId, byHost.get(s.hostId)?.color || '');
    for (const { host } of hosts) items.push({ key: `host:${host.id}`, model: { ...headModel(host, ago), foot: true } });
    return { items, attention };
  }
  for (const { host, sessions } of hosts) {
    if (multi) {
      items.push({ key: `host:${host.id}`, model: headModel(host, ago) });
      if (needsLink(host)) {
        items.push({ key: `link:${host.id}`, model: { kind: 'link', hostId: host.id, hostName: host.name } });
      }
      if (!sessions.length && host.state === 'connected') items.push({ key: `empty:${host.id}`, model: { kind: 'empty', text: 'No sessions' } });
    }
    for (const s of sessions) addRow(s, null);
  }
  return { items, attention };
}

// The flat list's order (GAP-0007). Sessions that want the owner come first, the one that
// has waited longest at the top; then the rest, most recent first; then the sessions of
// hosts that are not answering, most recent first. "Recent" is when the session was made or
// last wanted the owner, whichever is later: never its output, so a working agent does not
// keep moving its row, and never opening it, so picking a row does not move it.
//   stale(s)     whether its host is not answering
//   wantedAt(s)  when it started wanting the owner (this device's clock), or null
//   recency(s)   when it was made or last wanted the owner (this device's clock)
// Ties go by key, so the order never jitters.
export function flatOrder(sessions, { stale = () => false, wantedAt = () => null, recency = () => 0 } = {}) {
  const rank = (s) => (stale(s) ? 2 : wantedAt(s) != null ? 0 : 1);
  const byKey = (a, b) => (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
  return sessions
    .map((s) => ({ s, rank: rank(s), wanted: wantedAt(s) || 0, recent: recency(s) || 0 }))
    .sort((a, b) => (a.rank - b.rank) || (a.rank === 0 ? a.wanted - b.wanted : b.recent - a.recent) || byKey(a.s, b.s))
    .map((x) => x.s);
}

// The order to draw while the owner's hand is on the list: the rows already there keep
// their order (shown), and rows new to it go in where the wanted order puts them.
export function holdOrder(shown, wanted) {
  const want = new Set(wanted);
  const out = shown.filter((k) => want.has(k));
  const have = new Set(out);
  wanted.forEach((k, i) => { if (!have.has(k)) out.splice(Math.min(i, out.length), 0, k); });
  return out;
}
