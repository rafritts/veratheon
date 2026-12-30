import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, sha256Hex } from '@/lib/crypto';
import { checkRateLimit, clientIPKey } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function POST(req: NextRequest) {
  if (!checkRateLimit(`revoke:${clientIPKey(req)}`, 30, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const now = new Date().toISOString();
  const { data: revoked, error } = await admin
    .from('host_tokens')
    .update({ revoked_at: now })
    .eq('token_hash', sha256Hex(token))
    .is('revoked_at', null)
    .select('user_id, host_id')
    .maybeSingle();

  if (error) {
    return NextResponse.json({ error: 'Could not revoke token' }, { status: 500, headers: NO_STORE });
  }
  if (revoked) {
    // Revoke all remaining tokens for this host first so in-flight heartbeats stop immediately.
    const { error: tokErr } = await admin
      .from('host_tokens')
      .update({ revoked_at: now })
      .eq('user_id', revoked.user_id)
      .eq('host_id', revoked.host_id)
      .is('revoked_at', null);
    if (tokErr) {
      return NextResponse.json({ error: 'Could not revoke host tokens' }, { status: 500, headers: NO_STORE });
    }

    const { error: hostErr } = await admin
      .from('hosts')
      .update({ browser_token: '', updated_at: now })
      .eq('user_id', revoked.user_id)
      .eq('host_id', revoked.host_id);
    if (hostErr) {
      return NextResponse.json({ error: 'Could not clear host browser token' }, { status: 500, headers: NO_STORE });
    }
  }
  return NextResponse.json({ ok: true }, { headers: NO_STORE });
}
