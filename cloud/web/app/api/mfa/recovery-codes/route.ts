import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import {
  countUnusedRecoveryCodes,
  deleteAllRecoveryCodes,
  getMfaStatus,
  replaceRecoveryCodes,
  setMfaPromptDismissed,
} from '@/lib/mfa';
import { checkRateLimit, isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function GET() {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }

  if (!checkRateLimit(`mfa-codes-get:${user.id}`, 30, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required' }, { status: 403, headers: NO_STORE });
  }

  const remaining = mfa.hasMfa ? await countUnusedRecoveryCodes(user.id) : 0;
  return NextResponse.json({ remaining, has_mfa: mfa.hasMfa }, { headers: NO_STORE });
}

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

  if (!checkRateLimit(`mfa-codes:${user.id}`, 8, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (!mfa.hasMfa || mfa.currentLevel !== 'aal2') {
    return NextResponse.json(
      { error: 'Verify your authenticator app before generating recovery codes' },
      { status: 403, headers: NO_STORE },
    );
  }

  try {
    const codes = await replaceRecoveryCodes(user.id);
    await setMfaPromptDismissed(user, false);
    return NextResponse.json({ codes, remaining: codes.length }, { headers: NO_STORE });
  } catch {
    return NextResponse.json({ error: 'Could not generate recovery codes' }, { status: 500, headers: NO_STORE });
  }
}

export async function DELETE(req: NextRequest) {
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

  if (!checkRateLimit(`mfa-codes-del:${user.id}`, 10, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required' }, { status: 403, headers: NO_STORE });
  }

  try {
    await deleteAllRecoveryCodes(user.id);
    // Respect an explicit user decision to disable 2FA so the onboarding prompt doesn't immediately nag them again.
    if (!mfa.hasMfa) {
      await setMfaPromptDismissed(user, true);
    }
    return NextResponse.json({ ok: true }, { headers: NO_STORE });
  } catch {
    return NextResponse.json({ error: 'Could not update recovery codes' }, { status: 500, headers: NO_STORE });
  }
}
