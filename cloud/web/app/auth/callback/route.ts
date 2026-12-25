import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { requestOrigin } from '@/lib/origin';
import { sanitizeNextPath } from '@/lib/validate';

export async function GET(request: NextRequest) {
  const { searchParams } = request.nextUrl;
  const code = searchParams.get('code');
  const next = searchParams.get('next');
  const oauthErr = searchParams.get('error_description') || searchParams.get('error');
  const safeNext = sanitizeNextPath(next);
  const baseOrigin = requestOrigin(request);

  if (oauthErr) {
    return NextResponse.redirect(`${baseOrigin}/auth?error=${encodeURIComponent(oauthErr)}`);
  }

  const supabase = await createClient();
  if (code) {
    const { error } = await supabase.auth.exchangeCodeForSession(code);
    if (error) {
      return NextResponse.redirect(`${baseOrigin}/auth?error=${encodeURIComponent(error.message)}`);
    }
  }

  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (user) {
    const mfa = await getMfaStatus(supabase, user);
    if (mfa.requiresChallenge) {
      return NextResponse.redirect(`${baseOrigin}/auth/mfa?next=${encodeURIComponent(safeNext)}`);
    }
    if (!mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
      return NextResponse.redirect(`${baseOrigin}/auth/mfa/setup?next=${encodeURIComponent(safeNext)}`);
    }
  }

  return NextResponse.redirect(`${baseOrigin}${safeNext}`);
}
