import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus } from '@/lib/mfa';
import { cleanText, randomToken, sha256Hex, slugifyHostName } from '@/lib/crypto';
import { checkRateLimit, isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store' };

// GET /api/device/approve?code=... previews the requesting machine before approval
// so the owner can verify host_name and OS (anti-phishing per RFC 8628 §5.4).
export async function GET(req: NextRequest) {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }
  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required', mfa_required: true }, { status: 403, headers: NO_STORE });
  }
  if (!checkRateLimit(`dev-preview:${user.id}`, 30, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const userCode = cleanText(req.nextUrl.searchParams.get('code'), 32).toUpperCase();
  if (!userCode) {
    return NextResponse.json({ error: 'Code is required' }, { status: 400, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const { data: row } = await admin
    .from('device_auth_codes')
    .select('host_id, host_name, os, status, expires_at')
    .eq('user_code', userCode)
    .maybeSingle();

  if (!row || row.status !== 'pending' || new Date(row.expires_at).getTime() < Date.now()) {
    return NextResponse.json({ error: 'Code not found or expired' }, { status: 404, headers: NO_STORE });
  }

  const { data: existing } = await admin
    .from('hosts')
    .select('name')
    .eq('user_id', user.id)
    .eq('host_id', row.host_id)
    .maybeSingle();

  return NextResponse.json(
    {
      host_id: row.host_id,
      host_name: row.host_name,
      os: row.os || '',
      relinking: Boolean(existing),
      existing_name: existing?.name || '',
    },
    { headers: NO_STORE },
  );
}

export async function POST(req: NextRequest) {
  if (!isSameOriginRequest(req)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
  }
  const ct = req.headers.get('content-type') || '';
  if (!ct.toLowerCase().includes('application/json')) {
    return NextResponse.json({ error: 'Expected application/json' }, { status: 415, headers: NO_STORE });
  }

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401, headers: NO_STORE });
  }
  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return NextResponse.json({ error: 'Two-factor authentication required', mfa_required: true }, { status: 403, headers: NO_STORE });
  }
  if (!checkRateLimit(`dev-approve:${user.id}`, 15, 60_000)) {
    return NextResponse.json({ error: 'Too many approval attempts' }, { status: 429, headers: NO_STORE });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  const userCode = cleanText(body.user_code, 32).toUpperCase();
  if (!userCode) {
    return NextResponse.json({ error: 'Code is required' }, { status: 400, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const { data: preview } = await admin
    .from('device_auth_codes')
    .select('host_name, status, expires_at')
    .eq('user_code', userCode)
    .maybeSingle();

  if (!preview) {
    return NextResponse.json({ error: 'Code not found or expired' }, { status: 404, headers: NO_STORE });
  }
  if (preview.status !== 'pending' || new Date(preview.expires_at).getTime() < Date.now()) {
    return NextResponse.json({ error: 'Code has already been used or expired' }, { status: 410, headers: NO_STORE });
  }

  const hostToken = randomToken('vth_host_', 28);
  const tokenHash = sha256Hex(hostToken);
  const baseSlug = slugifyHostName(preview.host_name || 'machine');

  const { data: rows, error: rpcErr } = await admin.rpc('approve_device_code', {
    p_user_code: userCode,
    p_user_id: user.id,
    p_token_hash: tokenHash,
    p_issued_token: hostToken,
    p_slug: baseSlug,
  });

  if (rpcErr) {
    console.error('[device/approve] approve_device_code failed:', rpcErr.code, rpcErr.message);
    return NextResponse.json({ error: 'Could not approve code' }, { status: 500, headers: NO_STORE });
  }

  const approved = Array.isArray(rows) ? rows[0] : rows;
  if (!approved) {
    return NextResponse.json({ error: 'Code has already been used or expired' }, { status: 410, headers: NO_STORE });
  }

  return NextResponse.json(
    {
      ok: true,
      host_id: approved.host_id,
      host_name: approved.host_name,
    },
    { headers: NO_STORE },
  );
}
