import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus } from '@/lib/mfa';
import { isSameOriginRequest } from '@/lib/validate';

export async function DELETE(req: NextRequest) {
  if (!isSameOriginRequest(req)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403 });
  }

  let body: { confirm?: string } = {};
  try {
    body = (await req.json()) as { confirm?: string };
  } catch {
    return NextResponse.json({ error: 'Confirmation required' }, { status: 400 });
  }
  if (body.confirm !== 'DELETE') {
    return NextResponse.json({ error: 'Type DELETE to confirm account deletion' }, { status: 400 });
  }

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401 });
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json(
      { error: 'Two-factor authentication required', mfa_required: true },
      { status: 403 },
    );
  }

  const admin = createAdminClient();
  // Revoke host tokens before deleting the auth user so concurrent heartbeats fail immediately.
  await admin.from('host_tokens').delete().eq('user_id', user.id);

  const { error: delErr } = await admin.auth.admin.deleteUser(user.id);
  if (delErr) {
    return NextResponse.json({ error: 'Could not delete account' }, { status: 500 });
  }

  try {
    await supabase.auth.signOut();
  } catch {}

  return NextResponse.json({ ok: true }, { headers: { 'Cache-Control': 'no-store' } });
}
