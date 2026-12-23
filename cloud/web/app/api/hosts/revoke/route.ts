import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { sha256Hex } from '@/lib/crypto';

export async function POST(req: NextRequest) {
  const auth = req.headers.get('authorization') || '';
  const token = auth.toLowerCase().startsWith('bearer ') ? auth.slice(7).trim() : '';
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
