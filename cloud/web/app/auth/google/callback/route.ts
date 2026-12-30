import crypto from 'node:crypto';
import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { requestOrigin } from '@/lib/origin';
import { checkRateLimit, clientIPKey, sanitizeNextPath } from '@/lib/validate';

export const dynamic = 'force-dynamic';

const COOKIE_NAME = 'vth_google_oauth';

function clearOAuthCookie(res: NextResponse, secure: boolean): NextResponse {
  res.headers.set('Cache-Control', 'no-store, private');
  res.cookies.set(COOKIE_NAME, '', {
    httpOnly: true,
    sameSite: 'lax',
    secure,
    path: '/auth/google',
    maxAge: 0,
  });
  return res;
}

function safeEqual(a: string, b: string): boolean {
  const ab = Buffer.from(a);
  const bb = Buffer.from(b);
  return ab.length === bb.length && crypto.timingSafeEqual(ab, bb);
}

export async function GET(request: NextRequest) {
  const baseOrigin = requestOrigin(request);
  const secure = baseOrigin.startsWith('https://');
  const fail = (code: string) => clearOAuthCookie(NextResponse.redirect(`${baseOrigin}/auth?error=${code}`), secure);

  if (!checkRateLimit(`google-cb:${clientIPKey(request)}`, 30, 60_000)) {
    return clearOAuthCookie(
      NextResponse.json({ error: 'Too many requests' }, { status: 429 }),
      secure,
    );
  }

  const clientId = (process.env.GOOGLE_CLIENT_ID || '').trim();
  const clientSecret = (process.env.GOOGLE_CLIENT_SECRET || '').trim();
  if (!clientId || !clientSecret) {
    return fail('oauth');
  }

  const { searchParams } = request.nextUrl;
  if (searchParams.get('error')) {
    return fail('oauth');
  }

  const code = (searchParams.get('code') || '').trim();
  const returnedState = (searchParams.get('state') || '').trim();
  const rawCookie = request.cookies.get(COOKIE_NAME)?.value || '';
  if (!code || !returnedState || !rawCookie) {
    return fail('exchange');
  }

  let saved: { state?: string; nonce?: string; verifier?: string; next?: string };
  try {
    saved = JSON.parse(rawCookie) as { state?: string; nonce?: string; verifier?: string; next?: string };
  } catch {
    return fail('exchange');
  }

  if (
    typeof saved.state !== 'string' ||
    typeof saved.nonce !== 'string' ||
    !saved.state ||
    !saved.nonce ||
    !safeEqual(saved.state, returnedState)
  ) {
    return fail('exchange');
  }

  const safeNext = sanitizeNextPath(saved.next);

  // Exchange authorization code directly with Google on our own domain (never exposing *.supabase.co).
  let idToken = '';
  try {
    const tokenBody = new URLSearchParams({
      code,
      client_id: clientId,
      client_secret: clientSecret,
      redirect_uri: `${baseOrigin}/auth/google/callback`,
      grant_type: 'authorization_code',
    });
    if (typeof saved.verifier === 'string' && saved.verifier) {
      tokenBody.set('code_verifier', saved.verifier);
    }
    const tokenRes = await fetch('https://oauth2.googleapis.com/token', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: tokenBody.toString(),
      cache: 'no-store',
      signal: AbortSignal.timeout(10_000),
    });
    if (!tokenRes.ok) {
      console.error('[auth/google/callback] Google token exchange failed:', tokenRes.status);
      return fail('exchange');
    }
    const tokenJson = (await tokenRes.json()) as { id_token?: string };
    idToken = typeof tokenJson.id_token === 'string' ? tokenJson.id_token : '';
  } catch (err) {
    console.error('[auth/google/callback] Google token exchange threw:', err instanceof Error ? err.name : 'error');
    return fail('exchange');
  }

  if (!idToken) {
    console.error('[auth/google/callback] Google token response missing id_token');
    return fail('exchange');
  }

  const supabase = await createClient();
  const { error: signInErr } = await supabase.auth.signInWithIdToken({
    provider: 'google',
    token: idToken,
    nonce: saved.nonce,
  });
  if (signInErr) {
    console.error('[auth/google/callback] signInWithIdToken failed:', signInErr.status || signInErr.code || signInErr.message);
    return fail('exchange');
  }

  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (user) {
    const mfa = await getMfaStatus(supabase, user);
    if (mfa.requiresChallenge) {
      return clearOAuthCookie(
        NextResponse.redirect(`${baseOrigin}/auth/mfa?next=${encodeURIComponent(safeNext)}`),
        secure,
      );
    }
    if (!mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
      return clearOAuthCookie(
        NextResponse.redirect(`${baseOrigin}/auth/mfa/setup?next=${encodeURIComponent(safeNext)}`),
        secure,
      );
    }
  }

  return clearOAuthCookie(NextResponse.redirect(`${baseOrigin}${safeNext}`), secure);
}
