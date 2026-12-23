import type { NextRequest } from 'next/server';

export function requestOrigin(req: NextRequest): string {
  const configured = process.env.NEXT_PUBLIC_SITE_URL?.replace(/\/+$/, '');
  if (configured) return configured;
  const fwdHost = req.headers.get('x-forwarded-host');
  if (process.env.NODE_ENV === 'production' && fwdHost) {
    return `https://${fwdHost}`;
  }
  return req.nextUrl.origin;
}
