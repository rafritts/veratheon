// Veratheon Cloud PWA service worker.
// Deliberately caches nothing: every request goes straight to the network (and cross-origin
// Tailscale host traffic is never intercepted). Only top-level same-origin navigations get
// a clean offline fallback page when the network is unreachable.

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

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('fetch', (e) => {
  if (e.request.mode !== 'navigate') return;
  const url = new URL(e.request.url);
  if (url.origin !== self.location.origin) return;
  e.respondWith(
    fetch(e.request).catch(
      () =>
        new Response(OFFLINE_HTML, {
          status: 503,
          headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' },
        }),
    ),
  );
});
