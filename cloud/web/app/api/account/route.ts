import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus } from '@/lib/mfa';
import { checkRateLimit, isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function DELETE(req: NextRequest) {
  if (!isSameOriginRequest(req)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
  }

  let body: { confirm?: string } = {};
  try {
    body = (await req.json()) as { confirm?: string };
  } catch {
    return NextResponse.json({ error: 'Confirmation required' }, { status: 400, headers: NO_STORE });
  }
  if (body.confirm !== 'DELETE') {
    return NextResponse.json({ error: 'Type DELETE to confirm account deletion' }, { status: 400, headers: NO_STORE });
  }

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }

  if (!checkRateLimit(`acct-del:${user.id}`, 5, 15 * 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json(
      { error: 'Two-factor authentication required', mfa_required: true },
      { status: 403, headers: NO_STORE },
    );
  }

  const admin = createAdminClient();
  const now = new Date().toISOString();
  // Mark host tokens revoked before deleting the auth user so concurrent heartbeats
  // stop immediately; rows cascade-delete cleanly once deleteUser succeeds.
  const { error: revErr } = await admin
    .from('host_tokens')
    .update({ revoked_at: now })
    .eq('user_id', user.id)
    .is('revoked_at', null);
  if (revErr) {
    console.error('[account/delete] revoke host_tokens failed:', revErr.code, revErr.message);
    return NextResponse.json({ error: 'Could not revoke host credentials' }, { status: 500, headers: NO_STORE });
  }

  const { error: delErr } = await admin.auth.admin.deleteUser(user.id);
  if (delErr) {
    console.error('[account/delete] deleteUser failed:', delErr.status || delErr.code || delErr.message);
    return NextResponse.json({ error: 'Could not delete account' }, { status: 500, headers: NO_STORE });
  }

  try {
    await supabase.auth.signOut({ scope: 'local' });
  } catch {}

  return NextResponse.json({ ok: true }, { headers: NO_STORE });
}
