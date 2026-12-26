import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, sha256Hex } from '@/lib/crypto';
import { checkRateLimit, clientIPKey } from '@/lib/validate';

export async function POST(req: NextRequest) {
  if (!checkRateLimit(`revoke:${clientIPKey(req)}`, 30, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429 });
  }
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401 });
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
    return NextResponse.json({ error: 'Could not revoke token' }, { status: 500 });
  }
  if (revoked) {
    // Also revoke any earlier tokens for the same host so logout is complete.
    await admin
      .from('host_tokens')
      .update({ revoked_at: now })
      .eq('user_id', revoked.user_id)
      .eq('host_id', revoked.host_id)
      .is('revoked_at', null);

    await admin
      .from('hosts')
      .update({ browser_token: '', updated_at: now })
      .eq('user_id', revoked.user_id)
      .eq('host_id', revoked.host_id);
  }
  return NextResponse.json({ ok: true }, { headers: { 'Cache-Control': 'no-store' } });
}
