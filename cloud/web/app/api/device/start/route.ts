import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, randomToken, randomUserCode, sha256Hex } from '@/lib/crypto';
import { requestOrigin } from '@/lib/origin';
import { checkDurableRateLimit, clientIPKey } from '@/lib/validate';

const TTL_SECONDS = 600;
const PURGE_INTERVAL_MS = 5 * 60 * 1000;
const HOST_ID_RE = /^[A-Za-z0-9_-]{4,64}$/;
const NO_STORE = { 'Cache-Control': 'no-store' };
let lastPurgeAt = 0;

export async function POST(req: NextRequest) {
  const admin = createAdminClient();
  if (!(await checkDurableRateLimit(admin, `dev-start:${clientIPKey(req)}`, 15, 60_000))) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }
  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  const hostId = cleanText(body.host_id, 64);
  const hostName = cleanText(body.host_name, 64) || hostId;
  const os = cleanText(body.os, 64);
  if (!hostId || !HOST_ID_RE.test(hostId)) {
    return NextResponse.json({ error: 'Valid host_id is required' }, { status: 400, headers: NO_STORE });
  }

  const deviceCode = randomToken('vth_dev_', 24);
  const userCode = randomUserCode();
  const expiresAt = new Date(Date.now() + TTL_SECONDS * 1000).toISOString();

  // Throttled best-effort purge of expired device codes (at most once per 5 minutes).
  const nowMs = Date.now();
  if (nowMs - lastPurgeAt > PURGE_INTERVAL_MS) {
    lastPurgeAt = nowMs;
    await admin.from('device_auth_codes').delete().lt('expires_at', new Date(nowMs).toISOString());
  }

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
    return NextResponse.json({ error: 'Could not start link flow' }, { status: 500, headers: NO_STORE });
  }

  const verificationUri = `${requestOrigin(req)}/link`;
  return NextResponse.json(
    {
      device_code: deviceCode,
      user_code: userCode,
      verification_uri: verificationUri,
      verification_uri_complete: `${verificationUri}?code=${encodeURIComponent(userCode)}`,
      expires_in: TTL_SECONDS,
      interval: 2,
    },
    { headers: NO_STORE },
  );
}
