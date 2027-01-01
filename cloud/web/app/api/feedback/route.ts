import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, cleanText, randomToken, sha256Hex } from '@/lib/crypto';
import { getMfaStatus } from '@/lib/mfa';
import { checkDurableRateLimit, checkRateLimit, clientIPKey, isSameOriginRequest } from '@/lib/validate';

export const dynamic = 'force-dynamic';

const VALID_KINDS = new Set(['bug', 'friction', 'suggestion']);
const VALID_AREAS = new Set(['', 'mcp', 'terminal', 'ui', 'mobile', 'tailscale', 'cli', 'cloud', 'other']);
const NO_STORE = { 'Cache-Control': 'no-store, private' };

// Reject obvious credential / secret leaks so agents cannot accidentally upload keys.
const SECRET_PATTERNS: RegExp[] = [
  /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/,
  /\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b/,
  /\bgithub_pat_[A-Za-z0-9_]{20,}\b/,
  /\bsk-(?:proj-|ant-|live-|test-)?[A-Za-z0-9_-]{20,}\b/,
  /\bvth_(?:host|brw|dev)_[A-Za-z0-9_-]{16,}\b/,
  /\btskey-[A-Za-z0-9_-]{16,}\b/,
  /\b(?:AKIA|ASIA)[0-9A-Z]{16}\b/,
  /\bAIza[0-9A-Za-z_-]{35}\b/,
  /\bsbp_[0-9a-f]{32,}\b/,
  /\bsb_secret_[A-Za-z0-9_-]{20,}\b/,
  /\bglpat-[A-Za-z0-9_-]{20,}\b/,
  /:\/\/[^/\s:@]+:[^/\s:@]+@/,
  /\bbearer\s+[A-Za-z0-9._~+/-]{20,}=*/i,
  /\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/,
  /\bxox[baprs]-[A-Za-z0-9-]{10,}\b/,
  /(?:^|[\s"'`(])\/(?:Users|home)\/[^/\s"'`]+/,
];

function cleanMultiline(v: unknown, max: number): string {
  if (typeof v !== 'string') return '';
  return v
    .replace(/\r\n/g, '\n')
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '')
    .trim()
    .slice(0, max);
}

function containsSecret(...fields: string[]): boolean {
  for (const f of fields) {
    for (const re of SECRET_PATTERNS) {
      if (re.test(f)) return true;
    }
  }
  return false;
}

type CallerAuth =
  | { ok: true; userId: string; viaBearer: boolean }
  | { ok: false; status: 401 | 403; error: string };

async function resolveCaller(req: NextRequest): Promise<CallerAuth> {
  const tok = bearerToken(req);
  if (tok) {
    const admin = createAdminClient();
    const { data: hostTok } = await admin
      .from('host_tokens')
      .select('user_id, revoked_at')
      .eq('token_hash', sha256Hex(tok))
      .maybeSingle();
    if (hostTok && !hostTok.revoked_at) {
      return { ok: true, userId: hostTok.user_id, viaBearer: true };
    }
    return { ok: false, status: 401, error: 'Authentication required (run `veratheon link`)' };
  }
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (!user) {
    return { ok: false, status: 401, error: 'Authentication required (run `veratheon link`)' };
  }
  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    return { ok: false, status: 403, error: 'Two-factor authentication required' };
  }
  return { ok: true, userId: user.id, viaBearer: false };
}

// GET /api/feedback returns maintainer-acknowledged reports plus the caller's own
// open reports so agents can check existing issues without cross-tenant leakage or
// unauthenticated prompt-injection poisoning.
export async function GET(req: NextRequest) {
  if (!checkRateLimit(`fb-get:${clientIPKey(req)}`, 60, 60_000)) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const caller = await resolveCaller(req);
  if (!caller.ok) {
    return NextResponse.json({ error: caller.error }, { status: caller.status, headers: NO_STORE });
  }
  const { userId } = caller;

  const admin = createAdminClient();
  const { data, error } = await admin
    .from('feedback')
    .select('id, kind, area, title, status, created_at')
    .or(`status.eq.acknowledged,and(user_id.eq.${userId},status.eq.open)`)
    .order('created_at', { ascending: false })
    .limit(50);

  if (error) {
    return NextResponse.json({ error: 'Could not load feedback list' }, { status: 500, headers: NO_STORE });
  }

  return NextResponse.json(
    { reports: data ?? [] },
    { headers: NO_STORE },
  );
}

// POST /api/feedback records a product bug/friction report from an authenticated host/user.
export async function POST(req: NextRequest) {
  const admin = createAdminClient();
  if (!(await checkDurableRateLimit(admin, `fb-post:${clientIPKey(req)}`, 20, 60_000))) {
    return NextResponse.json({ error: 'Too many requests' }, { status: 429, headers: NO_STORE });
  }

  const caller = await resolveCaller(req);
  if (!caller.ok) {
    return NextResponse.json({ error: caller.error }, { status: caller.status, headers: NO_STORE });
  }
  if (!caller.viaBearer) {
    if (!isSameOriginRequest(req)) {
      return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
    }
    const ct = req.headers.get('content-type') || '';
    if (!ct.toLowerCase().includes('application/json')) {
      return NextResponse.json({ error: 'Expected application/json' }, { status: 415, headers: NO_STORE });
    }
  }
  const { userId } = caller;
  if (!(await checkDurableRateLimit(admin, `fb-user:${userId}`, 30, 3_600_000))) {
    return NextResponse.json({ error: 'Feedback submission limit reached; try again later' }, { status: 429, headers: NO_STORE });
  }

  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  // Always mint report IDs server-side to prevent collision/overwrite confusion.
  const id = randomToken('fb_', 8);
  const rawKind = cleanText(body.kind, 24).toLowerCase() || 'bug';
  const kind = VALID_KINDS.has(rawKind) ? rawKind : 'bug';
  const rawArea = cleanText(body.area, 24).toLowerCase();
  const area = VALID_AREAS.has(rawArea) ? rawArea : 'other';
  const title = cleanText(body.title, 160);
  const steps = cleanMultiline(body.steps, 2000);
  const expected = cleanMultiline(body.expected, 500);
  const actual = cleanMultiline(body.actual, 500);
  const build = cleanText(body.build, 40);
  const os = cleanText(body.os, 64);
  const agent = cleanText(body.agent, 48);

  if (!title || !steps) {
    return NextResponse.json({ error: 'title and steps are required' }, { status: 400, headers: NO_STORE });
  }

  if (containsSecret(id, title, steps, expected, actual, build, os, agent)) {
    return NextResponse.json(
      { error: 'Refused: report looks like it contains a secret or credential. Remove all keys/tokens/project data and resend only reproduction steps.' },
      { status: 400, headers: NO_STORE },
    );
  }

  const { data, error } = await admin
    .from('feedback')
    .insert({
      id,
      kind,
      area,
      title,
      steps,
      expected,
      actual,
      build,
      os,
      agent,
      user_id: userId,
    })
    .select('id, kind, area, title, status, created_at')
    .single();

  if (error || !data) {
    return NextResponse.json({ error: 'Could not save feedback' }, { status: 500, headers: NO_STORE });
  }

  return NextResponse.json(
    { ok: true, report: data },
    { status: 201, headers: NO_STORE },
  );
}
