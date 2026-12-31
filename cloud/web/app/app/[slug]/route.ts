import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { MUX_SHELL_HTML } from '@/lib/mux-template';
import { APP_BUILD } from '@/lib/build';
import { requestOrigin } from '@/lib/origin';
import { validateBrowserToken, validateTailscaleOrigin } from '@/lib/validate';

export const dynamic = 'force-dynamic';

function escHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/"/g, '&quot;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;');
}

function statusPage({
  title,
  heading,
  body,
  command,
  primaryHref,
  primaryLabel,
  secondaryHref,
  secondaryLabel,
}: {
  title: string;
  heading: string;
  body: string;
  command?: string;
  primaryHref: string;
  primaryLabel: string;
  secondaryHref?: string;
  secondaryLabel?: string;
}): string {
  return `<!DOCTYPE html>
<html lang="en" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${escHtml(title)} — Veratheon</title>
<link rel="icon" href="/mark.svg" type="image/svg+xml">
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; }
  body {
    margin: 0; min-height: 100dvh; display: grid; place-items: center; padding: 24px;
    background: #101010; color: #e2dfd9;
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  }
  .card {
    width: 100%; max-width: 520px; border-radius: 12px;
    border: 1px solid #2b2b2b; background: #171717; padding: 28px;
  }
  .brand-row { display: flex; align-items: center; justify-content: space-between; gap: 10px; }
  .brand { display: inline-flex; align-items: center; gap: 10px; text-decoration: none; color: #f5f2ec; font-weight: 600; font-size: 14px; }
  .brand img { border-radius: 3px; border: 1px solid #2b2b2b; }
  .build { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px; color: #8c8880; padding: 2px 6px; border: 1px solid #2b2b2b; border-radius: 4px; background: #121212; }
  h1 { margin: 18px 0 8px; font-size: 19px; font-weight: 600; color: #f5f2ec; }
  p { margin: 0; font-size: 13.5px; line-height: 1.55; color: #a7a39b; }
  pre {
    margin: 16px 0 0; padding: 12px 14px; border-radius: 8px; overflow-x: auto;
    border: 1px solid #2b2b2b; background: #101010; color: #f5f2ec;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12.5px;
  }
  .actions { margin-top: 20px; display: flex; flex-wrap: wrap; gap: 10px; }
  .btn {
    display: inline-flex; align-items: center; justify-content: center;
    padding: 8px 14px; border-radius: 6px; font-size: 13px; font-weight: 600;
    text-decoration: none; border: 1px solid #2b2b2b; background: #202020; color: #f5f2ec;
  }
  .btn.primary { background: #f5f2ec; color: #101010; border-color: #f5f2ec; }
</style>
</head>
<body>
  <main class="card">
    <div class="brand-row">
      <a class="brand" href="/app"><img src="/mark.svg" alt="" width="24" height="16">Veratheon</a>
      <span class="build">${escHtml(APP_BUILD)}</span>
    </div>
    <h1>${escHtml(heading)}</h1>
    <p>${escHtml(body)}</p>
    ${command ? `<pre><code>${escHtml(command)}</code></pre>` : ''}
    <div class="actions">
      <a class="btn primary" href="${escHtml(primaryHref)}">${escHtml(primaryLabel)}</a>
      ${secondaryHref && secondaryLabel ? `<a class="btn" href="${escHtml(secondaryHref)}">${escHtml(secondaryLabel)}</a>` : ''}
    </div>
  </main>
</body>
</html>`;
}

function htmlResponse(html: string, status: number, csp: string): NextResponse {
  return new NextResponse(html, {
    status,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store, private',
      'Strict-Transport-Security': 'max-age=63072000; includeSubDomains; preload',
      'Content-Security-Policy': csp,
      'Cross-Origin-Opener-Policy': 'same-origin',
      'Referrer-Policy': 'no-referrer',
      'X-Content-Type-Options': 'nosniff',
      'X-Frame-Options': 'DENY',
      'X-Robots-Tag': 'noindex, nofollow',
    },
  });
}

const STATIC_PAGE_CSP =
  "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'none'; frame-ancestors 'none'";

export async function GET(
  req: NextRequest,
  context: { params: Promise<{ slug: string }> },
) {
  const { slug: rawSlug } = await context.params;
  const slug = rawSlug.trim().toLowerCase();

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  const selfPath = `/app/${slug}${req.nextUrl.search}`;

  const redirectNoStore = (url: string) => {
    const res = NextResponse.redirect(url);
    res.headers.set('Cache-Control', 'no-store, private');
    res.headers.set('X-Robots-Tag', 'noindex, nofollow');
    return res;
  };

  if (!user) {
    return redirectNoStore(`${requestOrigin(req)}/auth?next=${encodeURIComponent(selfPath)}`);
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return redirectNoStore(`${requestOrigin(req)}/auth/mfa?next=${encodeURIComponent(selfPath)}`);
  }
  if (!mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
    return redirectNoStore(`${requestOrigin(req)}/auth/mfa/setup?next=${encodeURIComponent(selfPath)}`);
  }

  const admin = createAdminClient();
  const { data: allHosts } = await admin
    .from('hosts')
    .select('host_id, slug, name, color, origin, reach_state, build, port, browser_token, last_seen_at')
    .eq('user_id', user.id)
    .order('last_seen_at', { ascending: false });

  const hostsList = allHosts || [];
  const host = hostsList.find((h) => h.slug === slug) || null;

  if (!host) {
    return htmlResponse(
      statusPage({
        title: 'Machine not found',
        heading: 'Machine not found',
        body: `No linked machine matches "${slug}" on your account. Link a host with "veratheon link" or pick one from your dashboard.`,
        primaryHref: '/app',
        primaryLabel: 'Back to Machines',
      }),
      404,
      STATIC_PAGE_CSP,
    );
  }

  const origin = validateTailscaleOrigin(host.origin || '') || '';

  if (!origin) {
    const port = host.port || 8372;
    return htmlResponse(
      statusPage({
        title: host.name,
        heading: `${host.name} doesn’t have an HTTPS address yet`,
        body: 'Veratheon connects your browser directly to your machine over Tailscale HTTPS so terminal I/O never touches our servers. Enable Tailscale Serve on this host, then reload:',
        command: `tailscale serve --bg --https=${port} http://127.0.0.1:${port}`,
        primaryHref: `/app/${encodeURIComponent(host.slug)}`,
        primaryLabel: 'Check again',
        secondaryHref: '/app',
        secondaryLabel: 'Back to Machines',
      }),
      200,
      STATIC_PAGE_CSP,
    );
  }

  if (!host.browser_token || !validateBrowserToken(host.browser_token)) {
    return htmlResponse(
      statusPage({
        title: host.name,
        heading: `${host.name} needs a fresh link`,
        body: 'This host has not synced a browser capability token yet. Restart Veratheon on this machine (or run "veratheon link" again) so it registers a browser token.',
        command: 'veratheon link',
        primaryHref: `/app/${encodeURIComponent(host.slug)}`,
        primaryLabel: 'Retry',
        secondaryHref: '/app',
        secondaryLabel: 'Back to Machines',
      }),
      200,
      STATIC_PAGE_CSP,
    );
  }

  // Every linked host with a valid Tailscale origin and browser token connects directly
  // from the browser — never relayed through another machine.
  const cloudHosts: Array<{
    id: string;
    name: string;
    color: string;
    origin: string;
    token: string;
    build: string;
    lastSeen: number | null;
    local: boolean;
  }> = [];
  const seenHostIds = new Set<string>();
  const orderedHosts = [host, ...hostsList.filter((h) => h.host_id !== host.host_id)];
  for (const h of orderedHosts) {
    if (!h.host_id || seenHostIds.has(h.host_id)) continue;
    const hOrigin = validateTailscaleOrigin(h.origin || '') || '';
    const hToken = h.browser_token && validateBrowserToken(h.browser_token) ? h.browser_token : '';
    if (!hOrigin || !hToken) continue;
    seenHostIds.add(h.host_id);
    const seenMs = h.last_seen_at ? Date.parse(h.last_seen_at) : NaN;
    cloudHosts.push({
      id: h.host_id,
      name: h.name || h.host_id,
      color: h.color || '',
      origin: hOrigin,
      token: hToken,
      build: h.build || '',
      lastSeen: Number.isFinite(seenMs) ? seenMs : null,
      local: h.host_id === host.host_id,
    });
  }

  const allowedOrigins = [...new Set(cloudHosts.map((h) => h.origin))];
  const wsOrigins = allowedOrigins.map((o) => `wss://${o.slice('https://'.length)}`);
  const csp = [
    "default-src 'self'",
    `connect-src 'self' ${allowedOrigins.join(' ')} ${wsOrigins.join(' ')}`,
    `img-src 'self' data: blob: ${allowedOrigins.join(' ')}`,
    "style-src 'self' 'unsafe-inline'",
    "script-src 'self'",
    "font-src 'self' data:",
    "base-uri 'none'",
    "object-src 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join('; ');

  const linkedHostIds = hostsList
    .map((h) => (typeof h.host_id === 'string' ? h.host_id.trim() : ''))
    .filter(Boolean);

  const metaTags = [
    `<meta name="veratheon-build" content="${escHtml(APP_BUILD)}">`,
    `<meta name="veratheon-host-origin" content="${escHtml(origin)}">`,
    `<meta name="veratheon-host-id" content="${escHtml(host.host_id)}">`,
    `<meta name="veratheon-host-name" content="${escHtml(host.name)}">`,
    `<meta name="veratheon-cloud-hosts" content="${escHtml(JSON.stringify(cloudHosts))}">`,
    `<meta name="veratheon-cloud-back" content="/app">`,
    `<meta name="veratheon-linked-hosts" content="${escHtml(linkedHostIds.join(' '))}">`,
    `<meta name="veratheon-peer-origins" content="${escHtml(allowedOrigins.join(' '))}">`,
  ].join('\n');

  const html = MUX_SHELL_HTML
    .replace('<!--VERATHEON_HOST_META-->', () => metaTags)
    .replace('<title>Veratheon</title>', () => `<title>${escHtml(host.name)} — Veratheon</title>`);

  return htmlResponse(html, 200, csp);
}
