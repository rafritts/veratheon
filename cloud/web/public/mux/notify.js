// Notifications on this device (push.js on the host, sw.js here), behind the Notifications
// setting, which is off until the owner turns it on: the browser asks permission only from
// a tap.
//
// On: the page registers the service worker, subscribes with the serving host's key and
// hands the subscription to that host. A browser keeps one subscription per address, made
// with one host's key, so only the serving host can push to it; every other host the page
// knows is asked to pass its own sessions' notifications to the serving host
// (/api/push/forward), which sends them on. Off: the subscription is withdrawn here and on
// the host; the other hosts stop passing theirs on once the serving host says it has no
// devices left.
//
// Where it cannot work, the setting says why in one line rather than being absent.

import * as settings from './settings.js';

const KEY = 'notify';
const ua = navigator.userAgent;
const ios = /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
const standalone = () => navigator.standalone === true || !!window.matchMedia?.('(display-mode: standalone)').matches;

// Why notifications cannot be turned on here, or '' when they can.
export function unavailable() {
  if (typeof document !== 'undefined' && document.querySelector('meta[name="veratheon-host-origin"]')?.getAttribute('content')) {
    return 'Open this host directly at its Tailscale address to enable browser notifications.';
  }
  if (!window.isSecureContext) return 'Needs a secure address: open Veratheon at its https:// address.';
  if (ios && !standalone()) return 'On iPhone and iPad: Share, Add to Home Screen, then turn this on in Veratheon from the Home Screen.';
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || !('Notification' in window)) return 'This browser cannot show notifications from a web page.';
  if (Notification.permission === 'denied') return 'Notifications are blocked for this site: allow them in the browser’s site settings, then turn this on.';
  return '';
}

// The quiet line under the setting: why it is off, or that it failed.
let problem = '';
export const note = () => unavailable() || problem;

let refresh = () => {};
let hosts = { list: () => [], local: () => null };

const b64 = (s) => {
  const norm = s.replace(/-/g, '+').replace(/_/g, '/');
  const raw = atob(norm + '='.repeat((4 - (norm.length % 4)) % 4));
  return Uint8Array.from(raw, (c) => c.charCodeAt(0));
};
const sameKey = (sub, key) => {
  const k = sub.options?.applicationServerKey;
  if (!k) return true; // a browser that does not say: take it as ours
  const a = new Uint8Array(k), b = b64(key);
  return a.length === b.length && a.every((x, i) => x === b[i]);
};

async function registration() {
  await navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' });
  return navigator.serviceWorker.ready;
}

// Subscribed and known to the serving host (and the other hosts asked to pass theirs on).
async function enable() {
  const local = hosts.local();
  if (!local) throw new Error('No host to subscribe with');
  const reg = await registration();
  const r = await local.api('/api/push');
  if (!r.ok) throw new Error('This host cannot send notifications (update it)');
  const { key } = await r.json();
  let sub = await reg.pushManager.getSubscription();
  if (sub && !sameKey(sub, key)) { await sub.unsubscribe().catch(() => {}); sub = null; }
  sub ||= await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64(key) });
  const put = await local.api('/api/push/subscribe', { json: { subscription: sub.toJSON() } });
  if (!put.ok) throw new Error((await put.json().catch(() => ({}))).error || `HTTP ${put.status}`);
  forwardAll();
}

async function disable() {
  asked.clear();
  const reg = await navigator.serviceWorker?.getRegistration('/').catch(() => null);
  const sub = await reg?.pushManager?.getSubscription().catch(() => null);
  if (!sub) return;
  const endpoint = sub.endpoint;
  await sub.unsubscribe().catch(() => {});
  await hosts.local()?.api('/api/push/unsubscribe', { json: { endpoint } }).catch(() => {});
}

// Every other host this page reaches, asked once per visit to pass its sessions on.
const asked = new Set();
function forwardAll() {
  if (!settings.get(KEY) || Notification.permission !== 'granted') return;
  for (const h of hosts.list()) {
    if (h.local || asked.has(h.id) || h.state !== 'connected' || !h.usable) continue;
    asked.add(h.id);
    h.api('/api/push/forward', { json: {} })
      .then((r) => { if (!r.ok) asked.delete(h.id); })
      .catch(() => asked.delete(h.id));
  }
}

// Back off, saying why (set after the switch goes off, which clears the last word).
function failed(e) {
  if (settings.get(KEY)) settings.set(KEY, false);
  problem = e?.message ? `Could not turn on: ${e.message}`
    : !unavailable() && Notification.permission !== 'granted' ? 'The browser did not allow notifications. Try again, or allow them in its site settings.' : '';
  refresh();
}

// hostList, localHost, onHostsChange: from hosts.js. refreshSettings: draw the sheet again.
export function initNotify({ hostList, localHost, onHostsChange, refreshSettings, open }) {
  hosts = { list: hostList, local: localHost };
  refresh = refreshSettings;
  settings.onChange((key, value) => {
    if (key !== KEY) return;
    problem = '';
    if (!value) { disable(); refresh(); return; }
    if (unavailable()) { failed(null); return; }
    // Asked now, inside the tap that turned it on: browsers allow the question only then.
    Notification.requestPermission().then((p) => {
      if (p !== 'granted') { failed(null); return; }
      return enable().then(refresh);
    }).catch(failed);
  });
  // A tap on a notification while Veratheon is open (sw.js).
  navigator.serviceWorker?.addEventListener('message', (e) => {
    if (e.data?.t === 'veratheon-open' && typeof e.data.key === 'string') open(e.data.key);
  });
  onHostsChange(forwardAll);
  // On at the last visit: still subscribed? (The host may have lost it, or the owner may
  // have blocked notifications since.)
  if (settings.get(KEY)) {
    if (unavailable() || Notification.permission !== 'granted') settings.set(KEY, false);
    else enable().catch(failed);
  }
}

// Notifications for sessions nobody needs to look at any more are taken away: once the
// session no longer wants the owner (seen here or on another device), its notification goes.
export async function closeSeen(sessions) {
  if (!settings.get(KEY) || !('serviceWorker' in navigator)) return;
  const reg = await navigator.serviceWorker.getRegistration('/').catch(() => null);
  if (!reg?.getNotifications) return;
  const list = await reg.getNotifications().catch(() => []);
  for (const n of list) {
    const s = sessions.find((x) => x.key === n.data?.key);
    if (s && !s.attention) n.close();
  }
}

// The session a notification opened the page on (sw.js opens /?s=<key>), or null. The
// address is put back to plain / so a reload does not jump back to it.
export function requestedSession() {
  const p = new URLSearchParams(location.search);
  const key = p.get('s');
  if (key == null) return null;
  p.delete('s');
  const q = p.toString();
  history.replaceState(history.state, '', location.pathname + (q ? `?${q}` : '') + location.hash);
  return key;
}
