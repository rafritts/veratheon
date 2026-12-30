import type { NextRequest } from 'next/server';

const ALLOWED_PROD_HOSTS = new Set(['veratheon.com', 'www.veratheon.com']);

function parseConfiguredSiteOrigin(raw: string | undefined): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  try {
    const u = new URL(trimmed);
    if (u.username || u.password) return '';
    const host = u.hostname.toLowerCase();
    const isLocal = host === '127.0.0.1' || host === 'localhost' || host === '::1' || host === '[::1]';
    if (u.protocol === 'https:' || (u.protocol === 'http:' && isLocal)) {
      return u.origin;
    }
  } catch {}
  return '';
}

export function requestOrigin(req: NextRequest): string {
  const configured = parseConfiguredSiteOrigin(process.env.NEXT_PUBLIC_SITE_URL);
  if (configured) return configured;
  const fwdHost = req.headers.get('x-forwarded-host')?.split(',')[0]?.trim().toLowerCase();
  if (process.env.NODE_ENV === 'production' && fwdHost && ALLOWED_PROD_HOSTS.has(fwdHost)) {
    return `https://${fwdHost}`;
  }
  if (process.env.NODE_ENV === 'production') {
    return 'https://veratheon.com';
  }
  return req.nextUrl.origin;
}
