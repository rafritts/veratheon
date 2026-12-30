import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus, setMfaPromptDismissed } from '@/lib/mfa';
import { checkRateLimit, isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function POST(req: NextRequest) {
  if (!isSameOriginRequest(req)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
  }

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }

  if (!checkRateLimit(`mfa-dismiss:${user.id}`, 15, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required' }, { status: 403, headers: NO_STORE });
  }

  try {
    await setMfaPromptDismissed(user, true);
    return NextResponse.json({ ok: true }, { headers: NO_STORE });
  } catch {
    return NextResponse.json({ error: 'Could not save preference' }, { status: 500, headers: NO_STORE });
  }
}
