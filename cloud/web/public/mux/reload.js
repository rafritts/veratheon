// Loading the page again: after a deploy (the update chip) and for a host the page
// was not allowed to reach ("reload to connect"). The page is asked for at a new address (a
// `v` query: the build it is for, or a stamp), so no cache along the way can hand back the
// page it already has; the files it loads are served `no-cache` and asked again. The query is
// taken off the address once the page has loaded (settle).
//
// If the page that comes back is still not the build it was loaded for (a cache that held on
// to it anyway), it is loaded once more, after asking for each of its files again past any
// cache; a mark in sessionStorage says it was, so it never loops.

const MARK = 'veratheon.reload';
const read = () => { try { return JSON.parse(sessionStorage.getItem(MARK) || 'null'); } catch { return null; } };
const write = (v) => { try { v ? sessionStorage.setItem(MARK, JSON.stringify(v)) : sessionStorage.removeItem(MARK); } catch {} };

function go(build) {
  const u = new URL(location.href);
  u.searchParams.set('v', build || Date.now().toString(36));
  location.replace(u.href);
}

// Load the page again, for `build` if it is known.
export function freshReload(build = '') {
  write({ build, hard: false });
  go(build);
}

// The files this page loaded from its own origin, asked for again past every cache, so the
// next load finds them new.
async function refetchOwnFiles() {
  const urls = new Set([new URL(location.pathname || '/', location.href).href]);
  for (const e of performance.getEntriesByType?.('resource') || []) {
    try {
      const u = new URL(e.name);
      if (u.origin === location.origin && !u.pathname.startsWith('/api/') && /\.(js|css|html|svg)$/.test(u.pathname)) urls.add(u.href);
    } catch {}
  }
  // Read to the end: a file cut short is not kept.
  await Promise.all([...urls].map((u) => fetch(u, { cache: 'reload' }).then((r) => r.arrayBuffer()).catch(() => {})));
}

// Once the page has loaded and knows its build (`pageBuild`, what the page itself was served
// as; `serverBuild`, what the server runs now). True if it is loading again (the stale case).
export async function settle(pageBuild, serverBuild) {
  const u = new URL(location.href);
  if (u.searchParams.has('v')) {
    u.searchParams.delete('v');
    try { history.replaceState(history.state, '', u.pathname + u.search + u.hash); } catch {}
  }
  const mark = read();
  if (!mark) return false;
  const stale = !!(pageBuild && serverBuild && pageBuild !== serverBuild);
  if (!stale || mark.hard) { write(null); return false; }
  write({ ...mark, hard: true });
  await refetchOwnFiles();
  go(serverBuild);
  return true;
}
