import type { NextRequest } from 'next/server';
import type { SupabaseClient } from '@supabase/supabase-js';
import { requestOrigin } from '@/lib/origin';

const TSNET_HOST_RE = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+\.ts\.net$/;
const BROWSER_TOKEN_RE = /^vth_brw_[A-Za-z0-9_-]{32,120}$/;

/**
 * Validates and canonicalizes a self-hosted Tailscale HTTPS origin.
 * Returns "" for empty input, canonical "https://<host>.ts.net[:port]" if valid,
 * or null if invalid.
 */
export function validateTailscaleOrigin(raw: string): string | null {
  const s = raw.trim();
  if (!s) return '';
  let parsed: URL;
  try {
    parsed = new URL(s);
  } catch {
    return null;
  }
  if (parsed.protocol !== 'https:') return null;
  if (parsed.username || parsed.password) return null;
  if (parsed.pathname !== '/' && parsed.pathname !== '') return null;
  if (parsed.search || parsed.hash) return null;
  const host = parsed.hostname.toLowerCase().replace(/\.$/, '');
  if (!TSNET_HOST_RE.test(host)) return null;
  if (parsed.port) {
    const p = Number(parsed.port);
    if (!Number.isInteger(p) || p < 1 || p > 65535) return null;
  }
  return `https://${host}${parsed.port ? `:${parsed.port}` : ''}`;
}

export function validateBrowserToken(raw: string): boolean {
  return BROWSER_TOKEN_RE.test(raw);
}

/**
 * Normalizes a device-code entry ("ABCD1234", "abcd-1234", "abcd 1234") into
 * canonical "XXXX-XXXX" form when 8 alphanumeric characters are provided.
 */
export function normalizeUserCode(raw: string): string {
  const cleaned = raw.trim().toUpperCase();
  const compact = cleaned.replace(/[^A-Z0-9]/g, '');
  if (compact.length === 8) {
    return `${compact.slice(0, 4)}-${compact.slice(4)}`;
  }
  return cleaned;
}

/**
 * Restricts post-auth redirect targets to safe same-origin relative paths,
 * rejecting backslashes, protocol-relative URLs, and ASCII control characters.
 */
export function sanitizeNextPath(raw: string | null | undefined, fallback = '/app'): string {
  if (!raw || typeof raw !== 'string') return fallback;
  if (raw.includes('\\') || /[\u0000-\u001f\u007f]/.test(raw)) return fallback;
  if (!raw.startsWith('/') || raw.startsWith('//')) return fallback;
  try {
    const parsed = new URL(raw, 'https://veratheon.invalid');
    if (parsed.origin !== 'https://veratheon.invalid') return fallback;
    if (
      (parsed.pathname === '/auth' || parsed.pathname.startsWith('/auth/')) &&
      parsed.pathname !== '/auth/reset'
    ) {
      return fallback;
    }
    return `${parsed.pathname}${parsed.search}${parsed.hash}`;
  } catch {
    return fallback;
  }
}

/**
 * Enforces same-origin CSRF checks for browser-initiated state-changing routes.
 */
export function isSameOriginRequest(req: NextRequest): boolean {
  const sfs = req.headers.get('sec-fetch-site');
  if (sfs && sfs !== 'same-origin' && sfs !== 'none') {
    return false;
  }
  const origin = req.headers.get('origin');
  if (origin) {
    const expected = requestOrigin(req);
    return origin === expected || origin === req.nextUrl.origin;
  }
  return sfs === 'same-origin';
}

export function clientIPKey(req: NextRequest): string {
  const vercelFwd = req.headers.get('x-vercel-forwarded-for');
  if (vercelFwd) {
    const first = vercelFwd.split(',')[0]?.trim();
    if (first) return first;
  }
  const realIp = req.headers.get('x-real-ip')?.trim();
  if (realIp) return realIp;
  const fwd = req.headers.get('x-forwarded-for');
  if (fwd) {
    const parts = fwd.split(',').map((s) => s.trim()).filter(Boolean);
    if (parts.length > 0) return parts[parts.length - 1];
  }
  return 'unknown';
}

type WindowBucket = { count: number; resetAt: number };
const namespaces = new Map<string, Map<string, WindowBucket>>();
const MAX_BUCKETS_PER_NAMESPACE = 2048;
const MAX_NAMESPACES = 64;

/**
 * Lightweight per-instance sliding-window limiter (defense-in-depth alongside Vercel WAF).
 * Buckets are isolated by key prefix ("ns:subject") so high-volume public routes
 * cannot FIFO-evict sensitive auth/MFA lockout counters.
 */
export function checkRateLimit(key: string, limit: number, windowMs: number): boolean {
  const sep = key.indexOf(':');
  const ns = sep > 0 ? key.slice(0, sep) : 'default';
  let buckets = namespaces.get(ns);
  if (!buckets) {
    if (namespaces.size >= MAX_NAMESPACES) {
      const oldestNs = namespaces.keys().next().value;
      if (oldestNs !== undefined) namespaces.delete(oldestNs);
    }
    buckets = new Map<string, WindowBucket>();
    namespaces.set(ns, buckets);
  }

  const now = Date.now();
  if (buckets.size >= MAX_BUCKETS_PER_NAMESPACE) {
    for (const [k, b] of buckets) {
      if (now >= b.resetAt) buckets.delete(k);
    }
    if (buckets.size >= MAX_BUCKETS_PER_NAMESPACE) {
      const oldest = buckets.keys().next().value;
      if (oldest !== undefined) buckets.delete(oldest);
    }
  }
  const cur = buckets.get(key);
  if (!cur || now >= cur.resetAt) {
    buckets.set(key, { count: 1, resetAt: now + windowMs });
    return true;
  }
  if (cur.count >= limit) return false;
  cur.count += 1;
  return true;
}

export function _resetRateLimitForTests(): void {
  namespaces.clear();
}

/**
 * Cross-isolate durable fixed-window rate limiter backed by Postgres
 * (`public.consume_rate_limit`), fronted by the fast per-isolate memory gate.
 */
export async function checkDurableRateLimit(
  admin: SupabaseClient,
  key: string,
  limit: number,
  windowMs: number,
  { failClosed = false }: { failClosed?: boolean } = {},
): Promise<boolean> {
  if (!checkRateLimit(key, limit, windowMs)) {
    return false;
  }
  try {
    const windowSeconds = Math.max(1, Math.ceil(windowMs / 1000));
    const { data, error } = await admin.rpc('consume_rate_limit', {
      p_key: key,
      p_limit: limit,
      p_window_seconds: windowSeconds,
    });
    if (error) {
      console.warn('[rate-limit] consume_rate_limit failed:', error.code || error.message);
      return !failClosed;
    }
    return data !== false;
  } catch {
    return !failClosed;
  }
}
