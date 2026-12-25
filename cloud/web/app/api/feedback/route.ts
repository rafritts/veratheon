import { NextResponse, type NextRequest } from 'next/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { bearerToken, cleanText, randomToken, sha256Hex } from '@/lib/crypto';

export const dynamic = 'force-dynamic';

const VALID_KINDS = new Set(['bug', 'friction', 'suggestion']);
const VALID_AREAS = new Set(['', 'mcp', 'terminal', 'ui', 'mobile', 'tailscale', 'workspace', 'cli', 'cloud', 'other']);
const ID_RE = /^[A-Za-z0-9_-]{6,64}$/;

// Reject obvious credential / secret leaks so agents cannot accidentally upload keys.
const SECRET_PATTERNS: RegExp[] = [
  /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/,
  /\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b/,
  /\bgithub_pat_[A-Za-z0-9_]{20,}\b/,
  /\bsk-(?:proj-|ant-|live-|test-)?[A-Za-z0-9_-]{20,}\b/,
  /\bvth_(?:host|brw)_[A-Za-z0-9_-]{16,}\b/,
  /\bAKIA[0-9A-Z]{16}\b/,
  /\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/,
  /\bxox[baprs]-[A-Za-z0-9-]{10,}\b/,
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

// GET /api/feedback returns summaries of currently open/recent submitted feedback
// so agents can check existing reports before filing duplicates.
export async function GET() {
  const admin = createAdminClient();
  const { data, error } = await admin
    .from('feedback')
    .select('id, kind, area, title, status, created_at')
    .in('status', ['open', 'acknowledged'])
    .order('created_at', { ascending: false })
    .limit(50);

  if (error) {
    return NextResponse.json({ error: 'Could not load feedback list' }, { status: 500 });
  }

  return NextResponse.json(
    { reports: data ?? [] },
    { headers: { 'Cache-Control': 'no-store' } },
  );
}

// POST /api/feedback records a product bug/friction report from a Veratheon agent.
export async function POST(req: NextRequest) {
  let body: Record<string, unknown> = {};
  try {
    body = (await req.json()) as Record<string, unknown>;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400 });
  }

  const rawId = cleanText(body.id, 64);
  const id = ID_RE.test(rawId) ? rawId : randomToken('fb_', 8);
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
    return NextResponse.json({ error: 'title and steps are required' }, { status: 400 });
  }

  if (containsSecret(title, steps, expected, actual)) {
    return NextResponse.json(
      { error: 'Refused: report looks like it contains a secret or credential. Remove all keys/tokens/project data and resend only reproduction steps.' },
      { status: 400 },
    );
  }

  const admin = createAdminClient();

  // Optional host bearer token: attribute to user_id if valid, never required.
  let userId: string | null = null;
  const tok = bearerToken(req);
  if (tok) {
    const { data: hostTok } = await admin
      .from('host_tokens')
      .select('user_id, revoked_at')
      .eq('token_hash', sha256Hex(tok))
      .maybeSingle();
    if (hostTok && !hostTok.revoked_at) {
      userId = hostTok.user_id;
    }
  }

  const { data, error } = await admin
    .from('feedback')
    .upsert(
      {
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
      },
      { onConflict: 'id', ignoreDuplicates: true },
    )
    .select('id, kind, area, title, status, created_at')
    .maybeSingle();

  if (error) {
    return NextResponse.json({ error: 'Could not save feedback' }, { status: 500 });
  }

  return NextResponse.json({ ok: true, report: data ?? { id, kind, area, title, status: 'open' } }, { status: 201 });
}
