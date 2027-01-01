import { NextResponse, type NextRequest } from 'next/server';
import type { EmailOtpType } from '@supabase/supabase-js';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { requestOrigin } from '@/lib/origin';
import { sanitizeNextPath } from '@/lib/validate';

const ALLOWED_OTP_TYPES = new Set<EmailOtpType>(['recovery', 'signup', 'email_change', 'magiclink', 'invite']);

function redirectNoStore(url: string): NextResponse {
  const res = NextResponse.redirect(url);
  res.headers.set('Cache-Control', 'no-store, private');
  return res;
}

export async function GET(request: NextRequest) {
  const { searchParams } = request.nextUrl;
  const code = searchParams.get('code');
  const tokenHash = searchParams.get('token_hash');
  const rawType = searchParams.get('type') as EmailOtpType | null;
  const next = searchParams.get('next');
  const oauthErr = searchParams.get('error_description') || searchParams.get('error');
  const fallbackNext = rawType === 'recovery' ? '/auth/reset' : '/app';
  const safeNext = sanitizeNextPath(next, fallbackNext);
  const baseOrigin = requestOrigin(request);

  if (oauthErr) {
    return redirectNoStore(`${baseOrigin}/auth?error=oauth`);
  }

  const supabase = await createClient();
  if (code) {
    const { error } = await supabase.auth.exchangeCodeForSession(code);
    if (error) {
      console.warn('[auth/callback] exchangeCodeForSession failed:', error.status || error.code || error.message);
      return redirectNoStore(`${baseOrigin}/auth?error=exchange`);
    }
  } else if (tokenHash && rawType && ALLOWED_OTP_TYPES.has(rawType)) {
    const { error } = await supabase.auth.verifyOtp({ token_hash: tokenHash, type: rawType });
    if (error) {
      console.warn('[auth/callback] verifyOtp failed:', rawType, error.status || error.code || error.message);
      return redirectNoStore(`${baseOrigin}/auth?error=exchange`);
    }
  }

  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (user) {
    const mfa = await getMfaStatus(supabase, user);
    if (mfa.requiresChallenge) {
      return redirectNoStore(`${baseOrigin}/auth/mfa?next=${encodeURIComponent(safeNext)}`);
    }
    if (safeNext !== '/auth/reset' && !mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
      return redirectNoStore(`${baseOrigin}/auth/mfa/setup?next=${encodeURIComponent(safeNext)}`);
    }
  }

  return redirectNoStore(`${baseOrigin}${safeNext}`);
}
