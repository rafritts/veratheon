import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, sha256Hex } from '@/lib/crypto';
import { checkRateLimit, clientIPKey } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store' };

export async function POST(req: NextRequest) {
  if (!checkRateLimit(`dev-poll:${clientIPKey(req)}`, 60, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }
  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  const deviceCode = cleanText(body.device_code, 128);
  if (!deviceCode) {
    return NextResponse.json({ error: 'device_code is required' }, { status: 400, headers: NO_STORE });
  }

  const hash = sha256Hex(deviceCode);
  const admin = createAdminClient();
  const { data: row, error } = await admin
    .from('device_auth_codes')
    .select('status, user_id, issued_token_once, expires_at')
    .eq('device_code_hash', hash)
    .maybeSingle();

  if (error || !row) {
    return NextResponse.json({ status: 'expired' }, { status: 404, headers: NO_STORE });
  }
  if (new Date(row.expires_at).getTime() < Date.now()) {
    await admin.from('device_auth_codes').delete().eq('device_code_hash', hash);
    return NextResponse.json({ status: 'expired' }, { status: 410, headers: NO_STORE });
  }
  if (row.status === 'pending') {
    return NextResponse.json({ status: 'pending' }, { headers: NO_STORE });
  }
  if (row.status === 'approved' && row.issued_token_once && row.user_id) {
    // Atomically mark consumed and erase the one-time plaintext token.
    const { data: updated } = await admin
      .from('device_auth_codes')
      .update({ status: 'consumed', issued_token_once: null })
      .eq('device_code_hash', hash)
      .eq('status', 'approved')
      .select('user_id')
      .maybeSingle();

    if (!updated) {
      return NextResponse.json({ status: 'consumed' }, { status: 410, headers: NO_STORE });
    }

    const { data: profile } = await admin
      .from('profiles')
      .select('email')
      .eq('id', row.user_id)
      .maybeSingle();

    return NextResponse.json(
      {
        status: 'approved',
        token: row.issued_token_once,
        email: profile?.email || '',
      },
      { headers: NO_STORE },
    );
  }

  return NextResponse.json({ status: row.status }, { status: 410, headers: NO_STORE });
}
