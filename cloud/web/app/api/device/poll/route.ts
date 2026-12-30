import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, randomToken, sha256Hex, slugifyHostName } from '@/lib/crypto';
import { checkRateLimit, clientIPKey } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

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
    .select('status, user_id, host_name, expires_at')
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
  if (row.status === 'approved' && row.user_id) {
    // Mint the host token in memory on poll so plaintext tokens never touch Postgres.
    const hostToken = randomToken('vth_host_', 28);
    const tokenHash = sha256Hex(hostToken);
    const baseSlug = slugifyHostName(row.host_name || 'machine');

    const { data: rows, error: rpcErr } = await admin.rpc('consume_approved_device_code', {
      p_device_code_hash: hash,
      p_token_hash: tokenHash,
      p_slug_base: baseSlug,
    });

    if (rpcErr) {
      if (rpcErr.message?.includes('host_limit_reached')) {
        return NextResponse.json(
          { status: 'rejected', error: 'Host limit reached' },
          { status: 409, headers: NO_STORE },
        );
      }
      console.error('[device/poll] consume_approved_device_code failed:', rpcErr.code, rpcErr.message);
      return NextResponse.json({ error: 'Could not finalize link' }, { status: 500, headers: NO_STORE });
    }

    const consumed = Array.isArray(rows) ? rows[0] : rows;
    if (!consumed) {
      return NextResponse.json({ status: 'consumed' }, { status: 410, headers: NO_STORE });
    }

    return NextResponse.json(
      {
        status: 'approved',
        token: hostToken,
        email: consumed.email || '',
      },
      { headers: NO_STORE },
    );
  }

  return NextResponse.json({ status: row.status }, { status: 410, headers: NO_STORE });
}
