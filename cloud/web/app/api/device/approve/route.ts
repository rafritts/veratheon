import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, randomToken, sha256Hex } from '@/lib/crypto';
import { resolveHostSlug } from '@/lib/hosts';

export async function POST(req: NextRequest) {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return NextResponse.json({ error: 'Sign in first' }, { status: 401 });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400 });
  }

  const userCode = cleanText(body.user_code, 32).toUpperCase();
  if (!userCode) {
    return NextResponse.json({ error: 'Code is required' }, { status: 400 });
  }

  const admin = createAdminClient();
  const { data: row, error } = await admin
    .from('device_auth_codes')
    .select('device_code_hash, host_id, host_name, os, status, expires_at')
    .eq('user_code', userCode)
    .maybeSingle();

  if (error || !row) {
    return NextResponse.json({ error: 'Code not found or expired' }, { status: 404 });
  }
  if (row.status !== 'pending' || new Date(row.expires_at).getTime() < Date.now()) {
    return NextResponse.json({ error: 'Code has already been used or expired' }, { status: 410 });
  }

  const hostToken = randomToken('vth_host_', 28);
  const tokenHash = sha256Hex(hostToken);

  const { error: tokErr } = await admin.from('host_tokens').insert({
    user_id: user.id,
    host_id: row.host_id,
    token_hash: tokenHash,
    label: row.host_name,
  });
  if (tokErr) {
    return NextResponse.json({ error: 'Could not issue host token' }, { status: 500 });
  }

  const slug = await resolveHostSlug(admin, user.id, row.host_id, row.host_name);

  await admin.from('hosts').upsert(
    {
      user_id: user.id,
      host_id: row.host_id,
      slug,
      name: row.host_name,
      os: row.os || '',
      kind: 'self_hosted',
      last_seen_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    },
    { onConflict: 'user_id,host_id' },
  );

  const { error: updErr } = await admin
    .from('device_auth_codes')
    .update({
      status: 'approved',
      user_id: user.id,
      issued_token_once: hostToken,
    })
    .eq('device_code_hash', row.device_code_hash)
    .eq('status', 'pending');

  if (updErr) {
    return NextResponse.json({ error: 'Could not approve code' }, { status: 500 });
  }

  return NextResponse.json({
    ok: true,
    host_id: row.host_id,
    host_name: row.host_name,
  });
}
