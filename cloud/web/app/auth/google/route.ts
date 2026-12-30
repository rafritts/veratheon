import crypto from 'node:crypto';
import { NextResponse, type NextRequest } from 'next/server';
import { requestOrigin } from '@/lib/origin';
import { checkRateLimit, clientIPKey, sanitizeNextPath } from '@/lib/validate';

export const dynamic = 'force-dynamic';

const COOKIE_NAME = 'vth_google_oauth';

export async function GET(request: NextRequest) {
  const baseOrigin = requestOrigin(request);
  if (!checkRateLimit(`google-start:${clientIPKey(request)}`, 30, 60_000)) {
    return NextResponse.json(
      { error: 'Too many sign-in attempts. Wait a minute and try again.' },
      { status: 429, headers: { 'Cache-Control': 'no-store, private' } },
    );
  }

  const clientId = (process.env.GOOGLE_CLIENT_ID || '').trim();
  const clientSecret = (process.env.GOOGLE_CLIENT_SECRET || '').trim();

  if (!clientId || !clientSecret) {
    const res = NextResponse.redirect(`${baseOrigin}/auth?error=oauth`);
    res.headers.set('Cache-Control', 'no-store, private');
    return res;
  }

  const safeNext = sanitizeNextPath(request.nextUrl.searchParams.get('next'));
  const state = crypto.randomBytes(24).toString('hex');
  const rawNonce = crypto.randomBytes(24).toString('hex');
  const hashedNonce = crypto.createHash('sha256').update(rawNonce).digest('hex');
  const codeVerifier = crypto.randomBytes(32).toString('base64url');
  const codeChallenge = crypto.createHash('sha256').update(codeVerifier).digest('base64url');

  const redirectUri = `${baseOrigin}/auth/google/callback`;
  const params = new URLSearchParams({
    client_id: clientId,
    redirect_uri: redirectUri,
    response_type: 'code',
    scope: 'openid email profile',
    state,
    nonce: hashedNonce,
    code_challenge: codeChallenge,
    code_challenge_method: 'S256',
    prompt: 'select_account',
  });

  const res = NextResponse.redirect(`https://accounts.google.com/o/oauth2/v2/auth?${params.toString()}`);
  res.headers.set('Cache-Control', 'no-store, private');
  res.cookies.set(
    COOKIE_NAME,
    JSON.stringify({ state, nonce: rawNonce, verifier: codeVerifier, next: safeNext }),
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
