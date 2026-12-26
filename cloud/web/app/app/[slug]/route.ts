import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { MUX_SHELL_HTML } from '@/lib/mux-template';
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
  .brand { display: inline-flex; align-items: center; gap: 10px; text-decoration: none; color: #f5f2ec; font-weight: 600; font-size: 14px; }
  .brand img { border-radius: 3px; border: 1px solid #2b2b2b; }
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
    <a class="brand" href="/app"><img src="/mark.svg" alt="" width="24" height="16">Veratheon</a>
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
      'Referrer-Policy': 'no-referrer',
      'X-Content-Type-Options': 'nosniff',
      'X-Frame-Options': 'DENY',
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

  if (!user) {
    return NextResponse.redirect(`${requestOrigin(req)}/auth?next=${encodeURIComponent(selfPath)}`);
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.redirect(`${requestOrigin(req)}/auth/mfa?next=${encodeURIComponent(selfPath)}`);
  }
  if (!mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
    return NextResponse.redirect(`${requestOrigin(req)}/auth/mfa/setup?next=${encodeURIComponent(selfPath)}`);
  }

  const admin = createAdminClient();
  const [{ data: host }, { data: allHosts }] = await Promise.all([
    admin
      .from('hosts')
      .select('host_id, slug, name, origin, reach_state, port, browser_token')
      .eq('user_id', user.id)
      .eq('slug', slug)
      .maybeSingle(),
    admin.from('hosts').select('host_id').eq('user_id', user.id),
  ]);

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

  const wsOrigin = `wss://${origin.slice('https://'.length)}`;
  const csp = [
    "default-src 'self'",
    `connect-src 'self' ${origin} ${wsOrigin}`,
    `img-src 'self' data: blob: ${origin}`,
    "style-src 'self' 'unsafe-inline'",
    "script-src 'self'",
    "font-src 'self' data:",
    "base-uri 'none'",
    "object-src 'none'",
    "form-action 'self'",
    "frame-ancestors 'none'",
  ].join('; ');

  const linkedHostIds = (allHosts || [])
    .map((h) => (typeof h.host_id === 'string' ? h.host_id.trim() : ''))
    .filter(Boolean);

  const metaTags = [
    `<meta name="veratheon-host-origin" content="${escHtml(origin)}">`,
    `<meta name="veratheon-host-token" content="${escHtml(host.browser_token)}">`,
    `<meta name="veratheon-host-id" content="${escHtml(host.host_id)}">`,
    `<meta name="veratheon-host-name" content="${escHtml(host.name)}">`,
    `<meta name="veratheon-cloud-back" content="/app">`,
    `<meta name="veratheon-linked-hosts" content="${escHtml(linkedHostIds.join(' '))}">`,
    `<meta name="veratheon-peer-origins" content="">`,
  ].join('\n');

  const html = MUX_SHELL_HTML
    .replace('<!--VERATHEON_HOST_META-->', () => metaTags)
    .replace('<title>Veratheon</title>', () => `<title>${escHtml(host.name)} — Veratheon</title>`);

  return htmlResponse(html, 200, csp);
}
