import type { NextRequest } from 'next/server';

const ALLOWED_PROD_HOSTS = new Set(['veratheon.com', 'www.veratheon.com']);

export function requestOrigin(req: NextRequest): string {
  const configured = process.env.NEXT_PUBLIC_SITE_URL?.replace(/\/+$/, '');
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
