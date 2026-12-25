import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, sha256Hex } from '@/lib/crypto';

export async function POST(req: NextRequest) {
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401 });
  }

  const admin = createAdminClient();
  const { data: revoked, error } = await admin
    .from('host_tokens')
    .update({ revoked_at: new Date().toISOString() })
    .eq('token_hash', sha256Hex(token))
    .is('revoked_at', null)
    .select('user_id, host_id')
    .maybeSingle();

  if (error) {
    return NextResponse.json({ error: 'Could not revoke token' }, { status: 500 });
  }
  if (revoked) {
    await admin
      .from('hosts')
      .update({ browser_token: '', updated_at: new Date().toISOString() })
      .eq('user_id', revoked.user_id)
      .eq('host_id', revoked.host_id);
  }
  return NextResponse.json({ ok: true }, { headers: { 'Cache-Control': 'no-store' } });
}
