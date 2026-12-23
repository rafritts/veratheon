// The server page's words (SPEC-0018): how what GET /api/host/overview says is put on the
// page. Pure (no DOM, no network), so the unit tests run it in Node.

import { attentionWords } from './labels.js';

const plural = (n, one, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// How long something has been up: "less than a minute", "12 min", "5 h 12 min", "3 days 4 h".
export function uptime(ms) {
  const m = Math.floor(Math.max(0, ms) / 60000);
  if (m < 1) return 'less than a minute';
  if (m < 60) return `${m} min`;
  const h = Math.floor(m / 60);
  if (h < 24) return m % 60 ? `${h} h ${m % 60} min` : `${h} h`;
  const d = Math.floor(h / 24);
  return h % 24 ? `${plural(d, 'day')} ${h % 24} h` : plural(d, 'day');
}

const pad = (n) => String(n).padStart(2, '0');
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];
const dayStart = (t) => { const d = new Date(t); d.setHours(0, 0, 0, 0); return d.getTime(); };

// A moment on this device's clock: "14:02" today, "yesterday 09:10", "3 Mar 14:02", and the
// year when it is not this one.
export function when(ms, now = Date.now()) {
  if (!ms) return '';
  const d = new Date(ms);
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const today = dayStart(now);
  if (ms >= today) return time;
  if (ms >= today - 86400000) return `yesterday ${time}`;
  const date = `${d.getDate()} ${MONTHS[d.getMonth()]}`;
  return new Date(now).getFullYear() === d.getFullYear() ? `${date} ${time}` : `${date} ${d.getFullYear()}`;
}

// What runs in a session: the agent's name, else the program, else "Shell".
const SHELLS = new Set(['zsh', 'bash', 'fish', 'sh', 'dash', 'ksh', 'mksh', 'tcsh', 'csh', 'nu', 'xonsh', 'login', 'elvish']);
export function sessionWhat(s) {
  if (s.agent) return s.agent.label;
  const cmd = String(s.command || '').replace(/^-/, '');
  return cmd && !SHELLS.has(cmd) ? cmd : 'Shell';
}

// The numbers at the top: [{ key, n, label }].
export function stats(ov) {
  const sessions = ov?.sessions || [];
  const waiting = sessions.filter((s) => s.attention).length;
  const devices = (ov?.devices || []).length;
  return [
    { key: 'sessions', n: sessions.length, label: sessions.length === 1 ? 'session' : 'sessions' },
    { key: 'waiting', n: waiting, label: 'waiting for you' },
    { key: 'devices', n: devices, label: devices === 1 ? 'device' : 'devices' },
  ];
}

// Where a device is, in a few words: its Tailscale name and system, "this machine", or the
// host its requests come through. Its tailnet address only when nothing names it.
export function deviceWhere(d) {
  if (d.where === 'this-machine') return 'on this host itself';
  if (d.where === 'relay') return d.via ? `through ${d.via}` : 'through another host';
  if (d.where === 'tailnet' && d.tailscale) return d.tailscale.os ? `${d.tailscale.name} · ${d.tailscale.os}` : d.tailscale.name;
  if (d.address) return `tailnet address ${d.address}`;
  return '';
}

// What a device has open: "Viewing <session>", "Viewing 2 sessions", "No session open".
export function deviceDoing(d, sessions) {
  if (!d.sessions.length) return d.visible ? 'No session open' : 'No session open · in the background';
  if (d.sessions.length > 1) return `Viewing ${d.sessions.length} sessions`;
  const s = sessions.find((x) => x.id === d.sessions[0]);
  return `Viewing ${s ? sessionTitle(s) : 'a session'}`;
}

// A session's title as the sidebar shows it (labels.js labelsFor's primary).
export function sessionTitle(s) {
  if (s.agent) return s.title || baseName(s.path) || s.agent.label;
  return abbrev(s.path) || s.name;
}
function baseName(p) {
  if (!p || p === '~' || p === '/') return p || '';
  return p.replace(/\/+$/, '').split('/').pop();
}
function abbrev(p) {
  if (!p) return '';
  const parts = p.split('/');
  return parts.map((seg, i) => (i === parts.length - 1 || seg === '' || seg === '~' ? seg : seg.startsWith('.') ? seg.slice(0, 2) : [...seg][0])).join('/');
}

// Where a session is, under its title (the sidebar's second label): an agent's folder,
// shortened; for a shell (whose title is already its folder) the name it was given, if any.
export function sessionPlace(s) {
  if (s.agent) return abbrev(s.path);
  return /^\d+$/.test(s.name || '') ? '' : s.name || '';
}

export const waitingWords = (s) => (s.attention ? attentionWords(s.attention) : '');

// Whether other devices can reach the host, for the top of the page and the Tailscale
// section: { tone: 'ok' | 'bad' | 'warn' | 'unknown', title, detail, next } from the
// server's reach words (reach.js reachWords, the same words as `tyrant status`).
export function reachSummary(reach) {
  const w = reach?.words;
  if (!w) return { tone: 'unknown', title: 'Not known yet whether other devices can reach this host', detail: '', next: '' };
  if (w.reachable) return { tone: 'ok', title: 'Other devices can reach this host', detail: w.address || 'at the address tailscale serve shows', via: w.via, next: '' };
  if (w.reachable === null) return { tone: 'unknown', title: 'Tailscale was not asked', detail: '', next: '' };
  return { tone: w.maybe || w.yet ? 'warn' : 'bad', title: w.maybe ? 'Other devices may not reach this host' : `Other devices can’t reach this host${w.yet ? ' yet' : ''}`, detail: w.why ? cap(w.why) : '', next: w.next || '' };
}
const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1);

// A line that names commands, cut into text and code: [{ text, code }]. Commands are the
// veratheon and tailscale commands, as reach.go writes them.
const CMD_RE = /(tailscale serve --bg --https=\d+ http:\/\/127\.0\.0\.1:\d+|tailscale serve status|veratheon (?:connect|disconnect|status|start|stop|restart|logs|tray|mcp|workspace init <slug>)|https:\/\/\S+[^.;,\s)])/g;
export function codeSpans(text) {
  const out = [];
  let i = 0;
  for (const m of String(text || '').matchAll(CMD_RE)) {
    if (m.index > i) out.push({ text: text.slice(i, m.index), code: false });
    out.push({ text: m[0], code: !m[0].startsWith('https://'), link: m[0].startsWith('https://') });
    i = m.index + m[0].length;
  }
  if (i < String(text || '').length) out.push({ text: text.slice(i), code: false });
  return out;
}

// How the server was started, in words.
export function serviceWords(kind) {
  if (kind === 'launchd') return 'Yes, as a launchd user agent';
  if (kind === 'systemd') return 'Yes, as a systemd user service';
  return 'No, started by hand';
}

// The machine's own Tailscale, in words.
export function machineTailscaleWords(m) {
  if (!m) return 'Not installed here, or not answering';
  if (m.running) return m.name ? `Running, as ${m.name}` : 'Running';
  return m.state ? `Not running (${m.state})` : 'Not running';
}

// Built-in Tailscale's heading (tailnet-words.js tailnetFacts) without its "Built-in
// Tailscale: " lead, capitalised.
export function builtInWords(b) {
  const h = String(b?.heading || '').replace(/^Built-in Tailscale:\s*/, '');
  return h ? cap(h) : 'Off';
}

// A session's or device's times, in words: "started 3 h ago", "active just now".
export function agoWords(ms, now = Date.now()) {
  if (!ms) return '';
  const s = Math.max(0, Math.round((now - ms) / 1000));
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.max(1, Math.round(s / 60))} min ago`;
  if (s < 86400) return `${Math.round(s / 3600)} h ago`;
  const d = Math.round(s / 86400);
  return `${d} day${d === 1 ? '' : 's'} ago`;
}

// One log line as shown: "14:02:11  text".
export function logLine(l) {
  if (typeof l === 'string') return l;
  if (!l || typeof l.at !== 'number') return String(l?.text ?? '');
  const d = new Date(l.at);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}  ${l.text}`;
}
