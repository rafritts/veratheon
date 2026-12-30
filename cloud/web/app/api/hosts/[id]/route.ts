import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus } from '@/lib/mfa';
import { checkRateLimit, isSameOriginRequest } from '@/lib/validate';

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function DELETE(
  req: NextRequest,
  context: { params: Promise<{ id: string }> },
) {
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
  if (!checkRateLimit(`host-del:${user.id}`, 30, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }
  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required', mfa_required: true }, { status: 403, headers: NO_STORE });
  }

  const { id } = await context.params;
  if (!UUID_RE.test(id)) {
    return NextResponse.json({ error: 'Invalid host id' }, { status: 400, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const { data: host, error: findErr } = await admin
    .from('hosts')
    .select('id, host_id')
    .eq('id', id)
    .eq('user_id', user.id)
    .maybeSingle();

  if (findErr || !host) {
    return NextResponse.json({ error: 'Host not found' }, { status: 404, headers: NO_STORE });
  }

  // Delete tokens first so a concurrent heartbeat cannot resurrect the host.
  const { error: tokErr } = await admin
    .from('host_tokens')
    .delete()
    .eq('user_id', user.id)
    .eq('host_id', host.host_id);
  if (tokErr) {
    return NextResponse.json({ error: 'Could not revoke host credentials' }, { status: 500, headers: NO_STORE });
  }

  const { error: delErr } = await admin
    .from('hosts')
    .delete()
    .eq('id', host.id)
    .eq('user_id', user.id);
  if (delErr) {
    return NextResponse.json({ error: 'Could not delete host' }, { status: 500, headers: NO_STORE });
  }

  return NextResponse.json({ ok: true }, { headers: NO_STORE });
}
