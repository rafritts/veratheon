import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { cleanText, sha256Hex } from '@/lib/crypto';
import { resolveHostSlug } from '@/lib/hosts';

const VALID_COLORS = new Set(['', 'red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink']);

function bearerToken(req: NextRequest): string {
  const auth = req.headers.get('authorization') || '';
  if (!auth.toLowerCase().startsWith('bearer ')) return '';
  return auth.slice(7).trim();
}

export async function POST(req: NextRequest) {
  const token = bearerToken(req);
  if (!token) {
    return NextResponse.json({ error: 'Missing bearer token' }, { status: 401 });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400 });
  }

  const admin = createAdminClient();
  const tokenHash = sha256Hex(token);
  const { data: tok } = await admin
    .from('host_tokens')
    .select('id, user_id, host_id, revoked_at')
    .eq('token_hash', tokenHash)
    .maybeSingle();

  if (!tok || tok.revoked_at) {
    return NextResponse.json({ error: 'Invalid or revoked host token' }, { status: 401 });
  }

  const name = cleanText(body.name, 64) || tok.host_id;
  const rawColor = cleanText(body.color, 16).toLowerCase();
  const color = VALID_COLORS.has(rawColor) ? rawColor : '';
  const origin = cleanText(body.origin, 240);
  const reachState = cleanText(body.reach_state, 40) || 'unknown';
  const build = cleanText(body.build, 40);
  const os = cleanText(body.os, 64);
  const port = typeof body.port === 'number' && body.port > 0 && body.port < 65536 ? Math.trunc(body.port) : 8372;
  const sessionsCount = typeof body.sessions === 'number' && body.sessions >= 0 ? Math.min(9999, Math.trunc(body.sessions)) : 0;
  const waitingCount = typeof body.waiting === 'number' && body.waiting >= 0 ? Math.min(9999, Math.trunc(body.waiting)) : 0;
  const browserToken = cleanText(body.browser_token, 128);
  const now = new Date().toISOString();

  await admin.from('host_tokens').update({ last_used_at: now }).eq('id', tok.id);

  const slug = await resolveHostSlug(admin, tok.user_id, tok.host_id, name);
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

  const { data: host, error } = await admin
    .from('hosts')
    .upsert(record, { onConflict: 'user_id,host_id' })
    .select('host_id, slug, name, color, origin, last_seen_at')
    .single();

  if (error) {
    return NextResponse.json({ error: 'Could not update host' }, { status: 500 });
  }

  return NextResponse.json({ ok: true, host });
}
