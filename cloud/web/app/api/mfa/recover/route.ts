import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import {
  deleteAllRecoveryCodes,
  getMfaStatus,
  hashRecoveryCode,
  normalizeRecoveryCode,
  setMfaPromptDismissed,
} from '@/lib/mfa';
import { checkDurableRateLimit, clientIPKey, isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

/**
 * Consumes a single-use recovery code for an aal1 user locked out of their
 * authenticator app, removing their enrolled TOTP factors so they can re-enroll.
 */
export async function POST(req: NextRequest) {
  if (!isSameOriginRequest(req)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
  }
  const ct = req.headers.get('content-type') || '';
  if (!ct.toLowerCase().includes('application/json')) {
    return NextResponse.json({ error: 'Expected application/json' }, { status: 415, headers: NO_STORE });
  }

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const ip = clientIPKey(req);
  const [userAllowed, ipAllowed] = await Promise.all([
    checkDurableRateLimit(admin, `mfa-recover-user:${user.id}`, 5, 15 * 60_000, { failClosed: true }),
    checkDurableRateLimit(admin, `mfa-recover-ip:${ip}`, 15, 15 * 60_000, { failClosed: true }),
  ]);
  if (!userAllowed || !ipAllowed) {
    return NextResponse.json(
      { error: 'Too many recovery attempts. Wait a few minutes and try again.' },
      { status: 429, headers: NO_STORE },
    );
  }

  const mfa = await getMfaStatus(supabase, user);
  if (!mfa.hasMfa) {
    return NextResponse.json({ error: 'Two-factor authentication is not enabled on this account' }, { status: 400, headers: NO_STORE });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  const rawCode = typeof body.code === 'string' ? body.code : '';
  const normalized = normalizeRecoveryCode(rawCode);
  if (normalized.length < 8 || normalized.length > 24) {
    return NextResponse.json({ error: 'Invalid or already-used recovery code' }, { status: 401, headers: NO_STORE });
  }

  const codeHash = hashRecoveryCode(user.id, normalized);
  const { data: consumed, error: rpcErr } = await admin.rpc('consume_mfa_recovery_code', {
    p_user_id: user.id,
    p_code_hash: codeHash,
  });

  if (rpcErr) {
    return NextResponse.json({ error: 'Could not verify recovery code' }, { status: 500, headers: NO_STORE });
  }
  if (!consumed) {
    return NextResponse.json({ error: 'Invalid or already-used recovery code' }, { status: 401, headers: NO_STORE });
  }

  const { data: listed, error: listErr } = await admin.auth.admin.mfa.listFactors({ userId: user.id });
  if (listErr) {
    return NextResponse.json({ error: 'Recovery succeeded, but could not reset authenticator factor' }, { status: 500, headers: NO_STORE });
  }

  for (const factor of listed?.factors ?? []) {
    if (factor.factor_type === 'totp') {
      const { error: delErr } = await admin.auth.admin.mfa.deleteFactor({ id: factor.id, userId: user.id });
      if (delErr) {
        return NextResponse.json(
          { error: 'Recovery code accepted, but could not remove authenticator factor. Please try again or contact support@veratheon.com.' },
          { status: 500, headers: NO_STORE },
        );
      }
    }
  }

  // Invalidate remaining recovery codes since all TOTP factors were reset, revoke other
  // sessions, and prompt re-enrollment.
  try {
    await deleteAllRecoveryCodes(user.id);
    await setMfaPromptDismissed(user, false);
  } catch {
    return NextResponse.json(
      { error: 'Authenticator was reset, but recovery metadata could not be updated. Sign in again to re-enroll.' },
      { status: 500, headers: NO_STORE },
    );
  }

  await supabase.auth.signOut({ scope: 'others' }).catch(() => {});
  console.warn('[mfa/recover] MFA factors reset via recovery code for user:', user.id);

  return NextResponse.json({ ok: true, remaining: 0 }, { headers: NO_STORE });
}
