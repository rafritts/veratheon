// The service worker: notifications only (internal/mux/push on the server, notify.js here).
//
// It shows what a host pushes when a session wants its owner, and a tap on it opens Veratheon
// on that session. It has no fetch handler and caches nothing: every request the app makes
// goes to the network exactly as without it.

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

const KEY_RE = /^[A-Za-z0-9_-]{8,64}\/\$\d+$/;

self.addEventListener('push', (e) => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch { m = {}; }
  const title = typeof m.title === 'string' && m.title ? m.title : 'Veratheon';
  const key = typeof m.key === 'string' && KEY_RE.test(m.key) ? m.key : '';
  e.waitUntil(self.registration.showNotification(title, {
    body: typeof m.body === 'string' ? m.body : '',
    tag: typeof m.tag === 'string' ? m.tag : undefined,
    renotify: !!m.renotify && typeof m.tag === 'string',
    icon: '/icon-192.png',
    data: { key },
  }));
});

// An open Veratheon tab is brought forward and told which session (app.js); otherwise one opens on it.
self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const rawKey = e.notification.data?.key;
  const key = typeof rawKey === 'string' && KEY_RE.test(rawKey) ? rawKey : '';
  const target = key ? `/?s=${encodeURIComponent(key)}` : '/';
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const win = wins.find((c) => c.focused) || wins.find((c) => c.visibilityState === 'visible') || wins[0];
    if (win) {
      try {
        await win.focus();
        if (key) win.postMessage({ t: 'veratheon-open', key });
        return;
      } catch {}
    }
    await self.clients.openWindow(target);
  })());
});
