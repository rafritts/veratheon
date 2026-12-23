import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, sha256Hex } from '@/lib/crypto';

export async function POST(req: NextRequest) {
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401 });
  }

  const admin = createAdminClient();
  const { error } = await admin
    .from('host_tokens')
    .update({ revoked_at: new Date().toISOString() })
    .eq('token_hash', sha256Hex(token))
    .is('revoked_at', null);

  if (error) {
    return NextResponse.json({ error: 'Could not revoke token' }, { status: 500 });
  }
  return NextResponse.json({ ok: true });
}
