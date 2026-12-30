import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, cleanText, sha256Hex } from '@/lib/crypto';
import { resolveHostSlug } from '@/lib/hosts';
import { checkRateLimit, clientIPKey, validateBrowserToken, validateTailscaleOrigin } from '@/lib/validate';

const VALID_COLORS = new Set(['', 'red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink']);
const HOST_ID_RE = /^[A-Za-z0-9_-]{4,64}$/;
const NO_STORE = { 'Cache-Control': 'no-store, private' };

interface HeartbeatPeer {
  host_id: string;
  name: string;
  color: string;
  origin: string;
  build: string;
  reachable: boolean;
  cloud_linked?: boolean;
}

function sanitizePeers(raw: unknown): HeartbeatPeer[] | null {
  if (!Array.isArray(raw)) return null;
  const out: HeartbeatPeer[] = [];
  const seen = new Set<string>();
  for (const item of raw) {
    if (out.length >= 32) break;
    if (!item || typeof item !== 'object') continue;
    const p = item as Record<string, unknown>;
    const hostId = cleanText(p.host_id, 64);
    if (!HOST_ID_RE.test(hostId) || seen.has(hostId)) continue;
    const origin = validateTailscaleOrigin(cleanText(p.origin, 240));
    if (!origin) continue;
    const name = cleanText(p.name, 64) || hostId;
    const rawColor = cleanText(p.color, 16).toLowerCase();
    const color = VALID_COLORS.has(rawColor) ? rawColor : '';
    const build = cleanText(p.build, 40);
    const reachable = Boolean(p.reachable);
    const entry: HeartbeatPeer = { host_id: hostId, name, color, origin, build, reachable };
    if (typeof p.cloud_linked === 'boolean') {
      entry.cloud_linked = p.cloud_linked;
    }
    seen.add(hostId);
    out.push(entry);
  }
  return out;
}

export async function POST(req: NextRequest) {
  if (!checkRateLimit(`hb:${clientIPKey(req)}`, 120, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401, headers: NO_STORE });
  }

  const tokenHash = sha256Hex(token);
  if (!checkRateLimit(`hb-tok:${tokenHash.slice(0, 16)}`, 60, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  const admin = createAdminClient();
  const { data: tok } = await admin
    .from('host_tokens')
    .select('id, user_id, host_id, revoked_at')
    .eq('token_hash', tokenHash)
    .maybeSingle();

  if (!tok || tok.revoked_at) {
    return NextResponse.json({ error: 'Invalid or revoked host token' }, { status: 401, headers: NO_STORE });
  }

  const name = cleanText(body.name, 64) || tok.host_id;
  const rawColor = cleanText(body.color, 16).toLowerCase();
  const color = VALID_COLORS.has(rawColor) ? rawColor : '';
  const rawOrigin = cleanText(body.origin, 240);
  const origin = validateTailscaleOrigin(rawOrigin);
  if (origin === null) {
    return NextResponse.json({ error: 'origin must be an https://*.ts.net address' }, { status: 400, headers: NO_STORE });
  }
  const reachState = cleanText(body.reach_state, 40) || 'unknown';
  const build = cleanText(body.build, 40);
  const os = cleanText(body.os, 64);
  const port = typeof body.port === 'number' && body.port > 0 && body.port < 65536 ? Math.trunc(body.port) : 8372;
  const sessionsCount = typeof body.sessions === 'number' && body.sessions >= 0 ? Math.min(9999, Math.trunc(body.sessions)) : 0;
  const waitingCount = typeof body.waiting === 'number' && body.waiting >= 0 ? Math.min(9999, Math.trunc(body.waiting)) : 0;
  const browserToken = cleanText(body.browser_token, 128);
  if (browserToken && !validateBrowserToken(browserToken)) {
    return NextResponse.json({ error: 'Invalid browser_token format' }, { status: 400, headers: NO_STORE });
  }
  const peers = sanitizePeers(body.peers);
  const now = new Date().toISOString();

  const [, slug] = await Promise.all([
    admin.from('host_tokens').update({ last_used_at: now }).eq('id', tok.id),
    resolveHostSlug(admin, tok.user_id, tok.host_id, name),
  ]);
  const record: Record<string, unknown> = {
    user_id: tok.user_id,
    host_id: tok.host_id,
    slug,
    name,
    color,
    origin,
    reach_state: reachState,
    build,
    os,
    port,
    sessions_count: sessionsCount,
    waiting_count: waitingCount,
    last_seen_at: now,
    updated_at: now,
  };
  if (browserToken) {
    record.browser_token = browserToken;
  }
  if (peers !== null) {
    record.peers = peers;
  }

  // Update only an existing host row (never upsert/re-insert) so an in-flight
  // heartbeat cannot resurrect a host deleted via DELETE /api/hosts/[id].
  const { data: host, error } = await admin
    .from('hosts')
    .update(record)
    .eq('user_id', tok.user_id)
    .eq('host_id', tok.host_id)
    .select('host_id, slug, name, color, origin, last_seen_at')
    .maybeSingle();

  if (error) {
    return NextResponse.json({ error: 'Could not update host' }, { status: 500, headers: NO_STORE });
  }
  if (!host) {
    return NextResponse.json({ error: 'Host was removed; run `veratheon link` to re-link' }, { status: 401, headers: NO_STORE });
  }

  return NextResponse.json({ ok: true, host }, { headers: NO_STORE });
}
