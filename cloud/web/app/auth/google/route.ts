import crypto from 'node:crypto';
import { NextResponse, type NextRequest } from 'next/server';
import { requestOrigin } from '@/lib/origin';
import { sanitizeNextPath } from '@/lib/validate';

export const dynamic = 'force-dynamic';

const COOKIE_NAME = 'vth_google_oauth';

export async function GET(request: NextRequest) {
  const baseOrigin = requestOrigin(request);
  const clientId = (process.env.GOOGLE_CLIENT_ID || '').trim();
  const clientSecret = (process.env.GOOGLE_CLIENT_SECRET || '').trim();

  if (!clientId || !clientSecret) {
    return NextResponse.redirect(`${baseOrigin}/auth?error=oauth`);
  }

  const safeNext = sanitizeNextPath(request.nextUrl.searchParams.get('next'));
  const state = crypto.randomBytes(24).toString('hex');
  const rawNonce = crypto.randomBytes(24).toString('hex');
  const hashedNonce = crypto.createHash('sha256').update(rawNonce).digest('hex');

  const redirectUri = `${baseOrigin}/auth/google/callback`;
  const params = new URLSearchParams({
    client_id: clientId,
    redirect_uri: redirectUri,
    response_type: 'code',
    scope: 'openid email profile',
    state,
    nonce: hashedNonce,
    prompt: 'select_account',
  });

  const res = NextResponse.redirect(`https://accounts.google.com/o/oauth2/v2/auth?${params.toString()}`);
  res.headers.set('Cache-Control', 'no-store');
  res.cookies.set(
    COOKIE_NAME,
    JSON.stringify({ state, nonce: rawNonce, next: safeNext }),
    {
      httpOnly: true,
      sameSite: 'lax',
      secure: baseOrigin.startsWith('https://'),
      path: '/auth/google',
      maxAge: 600,
    },
  );
  return res;
}
