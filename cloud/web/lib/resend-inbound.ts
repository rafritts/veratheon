import crypto from 'node:crypto';

export const ALLOWED_INBOUND_RECIPIENTS = new Set([
  'support@veratheon.com',
  'privacy@veratheon.com',
  'security@veratheon.com',
]);

const MAX_TIMESTAMP_SKEW_SEC = 300;
const SIMPLE_EMAIL_RE = /^[^\s<>@,;:"()]+@[^\s<>@,;:"()]+\.[^\s<>@,;:"()]+$/;

/**
 * Extracts a bare lowercase email address from either "addr@example.com"
 * or "Display Name <addr@example.com>".
 */
export function extractEmailAddress(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  const angle = /<([^<>]+)>/.exec(trimmed);
  const candidate = (angle ? angle[1] : trimmed).trim().toLowerCase();
  return SIMPLE_EMAIL_RE.test(candidate) ? candidate : '';
}

/**
 * Returns the first allowed @veratheon.com recipient present in the list, or "".
 */
export function matchAllowedRecipient(recipients: unknown): string {
  if (!Array.isArray(recipients)) return '';
  for (const entry of recipients) {
    if (typeof entry !== 'string') continue;
    const addr = extractEmailAddress(entry);
    if (addr && ALLOWED_INBOUND_RECIPIENTS.has(addr)) {
      return addr;
    }
  }
  return '';
}

/**
 * Verifies a Resend / Svix webhook signature with ±5m replay tolerance
 * and constant-time HMAC-SHA256 comparison.
 */
export function verifySvixSignature({
  rawBody,
  svixId,
  svixTimestamp,
  svixSignature,
  secret,
  nowSec = Math.floor(Date.now() / 1000),
}: {
  rawBody: string;
  svixId: string;
  svixTimestamp: string;
  svixSignature: string;
  secret: string;
  nowSec?: number;
}): boolean {
  if (!svixId || !svixTimestamp || !svixSignature || !secret) {
    return false;
  }
  const ts = Number(svixTimestamp);
  if (!Number.isFinite(ts) || !Number.isInteger(ts)) {
    return false;
  }
  if (Math.abs(nowSec - ts) > MAX_TIMESTAMP_SKEW_SEC) {
    return false;
  }

  const keyRaw = secret.startsWith('whsec_') ? secret.slice('whsec_'.length) : secret;
  if (!keyRaw) return false;
  const key = Buffer.from(keyRaw, 'base64');
  if (key.length === 0) return false;

  const expected = crypto
    .createHmac('sha256', key)
    .update(`${svixId}.${svixTimestamp}.${rawBody}`)
    .digest('base64');
  const expectedBuf = Buffer.from(expected);

  for (const part of svixSignature.trim().split(/\s+/)) {
    const [version, sig] = part.split(',', 2);
    if (version !== 'v1' || !sig) continue;
    const gotBuf = Buffer.from(sig);
    if (gotBuf.length === expectedBuf.length && crypto.timingSafeEqual(gotBuf, expectedBuf)) {
      return true;
    }
  }
  return false;
}

export function escapeHtml(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

export function sanitizeHeaderLine(s: string, maxLen = 200): string {
  return s.replace(/[\r\n\u0000-\u001f\u007f]+/g, ' ').trim().slice(0, maxLen);
}
