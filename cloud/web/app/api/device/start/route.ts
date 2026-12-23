import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, randomToken, randomUserCode, sha256Hex } from '@/lib/crypto';

const TTL_SECONDS = 600;

export async function POST(req: NextRequest) {
  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400 });
  }

  const hostId = cleanText(body.host_id, 64);
  const hostName = cleanText(body.host_name, 64) || hostId;
  const os = cleanText(body.os, 64);
  if (!hostId) {
    return NextResponse.json({ error: 'host_id is required' }, { status: 400 });
  }

  const deviceCode = randomToken('vth_dev_', 24);
  const userCode = randomUserCode();
  const expiresAt = new Date(Date.now() + TTL_SECONDS * 1000).toISOString();

  const admin = createAdminClient();
  // Best-effort purge of expired device codes.
  await admin.from('device_auth_codes').delete().lt('expires_at', new Date().toISOString());

  const { error } = await admin.from('device_auth_codes').insert({
    device_code_hash: sha256Hex(deviceCode),
    user_code: userCode,
    host_id: hostId,
    host_name: hostName,
    os,
    status: 'pending',
    expires_at: expiresAt,
  });

  if (error) {
    return NextResponse.json({ error: 'Could not start login flow' }, { status: 500 });
  }

  const origin = process.env.NEXT_PUBLIC_SITE_URL || req.nextUrl.origin;
  const verificationUri = `${origin}/login/device`;
  return NextResponse.json({
    device_code: deviceCode,
    user_code: userCode,
    verification_uri: verificationUri,
    verification_uri_complete: `${verificationUri}?code=${encodeURIComponent(userCode)}`,
    expires_in: TTL_SECONDS,
    interval: 2,
  });
}
