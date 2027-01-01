// Veratheon Cloud PWA service worker.
// Caches no app data: every network request goes straight to the network (and cross-origin
// Tailscale host traffic is never intercepted). Handles:
//   1. Clean offline fallback for same-origin navigations.
//   2. Zero-knowledge Web Push notifications pushed directly from your Tailscale hosts.

const META_CACHE = 'veratheon-sw-meta';
const BASE_PATH_KEY = '/__veratheon_app_path';

const OFFLINE_HTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="theme-color" content="#101010">
<title>Offline — Veratheon</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100dvh; display: grid; place-items: center; padding: 24px;
    background: #101010; color: #ece9e2;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", system-ui, sans-serif;
  }
  .card {
    width: 100%; max-width: 420px; border-radius: 12px;
    border: 1px solid #2a2a2a; background: #141414; padding: 26px;
  }
  h1 { margin: 0 0 8px; font-size: 18px; font-weight: 600; color: #fff8dc; }
  p { margin: 0; font-size: 13.5px; line-height: 1.55; color: #9a9d9f; }
  a.btn {
    display: inline-block; margin-top: 18px; padding: 8px 14px; border-radius: 6px;
    border: 1px solid #4d93d9; background: #4d93d9; color: #101010;
    font-size: 13px; font-weight: 600; text-decoration: none;
  }
</style>
</head>
<body>
  <main class="card">
    <h1>You’re offline</h1>
    <p>Veratheon needs a network connection to load your machines and reach them over Tailscale.</p>
    <a class="btn" href="">Try again</a>
  </main>
</body>
</html>`;

const KEY_RE = /^[A-Za-z0-9_-]{8,64}\/\$\d+$/;
const APP_SLUG_RE = /^\/app\/[A-Za-z0-9_-]+$/;
const isAppHostPath = (p) => typeof p === 'string' && APP_SLUG_RE.test(p) && p !== '/app/security';

async function saveBasePath(path) {
  if (!isAppHostPath(path)) return;
  try {
    const cache = await caches.open(META_CACHE);
    await cache.put(BASE_PATH_KEY, new Response(path, { headers: { 'Content-Type': 'text/plain' } }));
  } catch {}
}

async function clearMetaCache() {
  try {
    await caches.delete(META_CACHE);
  } catch {}
}

async function readBasePath() {
  try {
    const cache = await caches.open(META_CACHE);
    const res = await cache.match(BASE_PATH_KEY);
    const txt = res ? (await res.text()).trim() : '';
    if (isAppHostPath(txt)) return txt;
  } catch {}
  return '/app';
}

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('message', (e) => {
  if (e.data?.t === 'veratheon-base' && typeof e.data.path === 'string') {
    e.waitUntil(saveBasePath(e.data.path));
  } else if (e.data?.t === 'veratheon-signout') {
    e.waitUntil(clearMetaCache());
  }
});

self.addEventListener('push', (e) => {
  let m = {};
  try { m = e.data ? e.data.json() : {}; } catch { m = {}; }
  const title = typeof m.title === 'string' && m.title ? m.title : 'Veratheon';
  const key = typeof m.key === 'string' && KEY_RE.test(m.key) ? m.key : '';
  e.waitUntil(
    self.registration.showNotification(title, {
      body: typeof m.body === 'string' ? m.body : '',
      tag: typeof m.tag === 'string' ? m.tag : undefined,
      renotify: !!m.renotify && typeof m.tag === 'string',
      icon: '/icon-192.png',
      data: { key },
    }),
  );
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const rawKey = e.notification.data?.key;
  const key = typeof rawKey === 'string' && KEY_RE.test(rawKey) ? rawKey : '';
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const appWins = wins.filter((c) => {
      try { return isAppHostPath(new URL(c.url).pathname); } catch { return false; }
    });
    const win =
      appWins.find((c) => c.focused) ||
      appWins.find((c) => c.visibilityState === 'visible') ||
      appWins[0];
    if (win) {
      try {
        await win.focus();
        if (key) win.postMessage({ t: 'veratheon-open', key });
        return;
      } catch {}
    }
    const base = await readBasePath();
    const target = key && isAppHostPath(base) ? `${base}?s=${encodeURIComponent(key)}` : base;
    await self.clients.openWindow(target);
  })());
});

self.addEventListener('fetch', (e) => {
  if (e.request.method !== 'GET' || e.request.mode !== 'navigate') return;
  const url = new URL(e.request.url);
  if (url.origin !== self.location.origin) return;
  if (
    url.pathname === '/auth' ||
    url.pathname.startsWith('/auth/') ||
    url.pathname.startsWith('/api/') ||
    url.pathname === '/install'
  ) {
    return;
  }
  e.respondWith(
    fetch(e.request).catch(
      () =>
        new Response(OFFLINE_HTML, {
          status: 503,
          headers: {
            'Content-Type': 'text/html; charset=utf-8',
            'Cache-Control': 'no-store',
            'X-Content-Type-Options': 'nosniff',
            'X-Frame-Options': 'DENY',
            'Referrer-Policy': 'no-referrer',
            'Content-Security-Policy': "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'",
          },
        }),
    ),
  );
});
