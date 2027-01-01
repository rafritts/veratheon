import { NextResponse, type NextRequest } from 'next/server';
import {
  escapeHtml,
  extractEmailAddress,
  matchAllowedRecipient,
  sanitizeHeaderLine,
  verifySvixSignature,
} from '@/lib/resend-inbound';

export const dynamic = 'force-dynamic';

const MAX_WEBHOOK_BYTES = 256 * 1024;
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const NO_STORE = { 'Cache-Control': 'no-store, private' };

interface ResendWebhookEvent {
  type?: string;
  data?: {
    email_id?: string;
    from?: string;
    to?: string[];
    subject?: string;
  };
}

interface ReceivedEmailDetail {
  id?: string;
  from?: string;
  to?: string[];
  subject?: string;
  html?: string | null;
  text?: string | null;
  reply_to?: string[] | null;
  headers?: Record<string, string> | null;
}

function hasForwardLoopHeader(headers: Record<string, string> | null | undefined): boolean {
  if (!headers || typeof headers !== 'object') return false;
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() === 'x-veratheon-forwarded' && String(v).trim() !== '') {
      return true;
    }
  }
  return false;
}

export async function POST(req: NextRequest) {
  const webhookSecret = (process.env.RESEND_WEBHOOK_SECRET || '').trim();
  const apiKey = (process.env.RESEND_API_KEY || '').trim();
  const forwardTo = extractEmailAddress(process.env.RESEND_FORWARD_TO || '');

  if (!webhookSecret || !apiKey || !forwardTo) {
    console.error('[webhooks/resend] missing RESEND_WEBHOOK_SECRET, RESEND_API_KEY, or RESEND_FORWARD_TO');
    return NextResponse.json({ error: 'Inbound forwarding not configured' }, { status: 503, headers: NO_STORE });
  }

  const contentLength = Number(req.headers.get('content-length') || '0');
  if (Number.isFinite(contentLength) && contentLength > MAX_WEBHOOK_BYTES) {
    return NextResponse.json({ error: 'Payload too large' }, { status: 413, headers: NO_STORE });
  }

  let rawBody = '';
  try {
    rawBody = await req.text();
  } catch {
    return NextResponse.json({ error: 'Invalid request body' }, { status: 400, headers: NO_STORE });
  }
  if (Buffer.byteLength(rawBody, 'utf8') > MAX_WEBHOOK_BYTES) {
    return NextResponse.json({ error: 'Payload too large' }, { status: 413, headers: NO_STORE });
  }

  const verified = verifySvixSignature({
    rawBody,
    svixId: req.headers.get('svix-id') || '',
    svixTimestamp: req.headers.get('svix-timestamp') || '',
    svixSignature: req.headers.get('svix-signature') || '',
    secret: webhookSecret,
  });
  if (!verified) {
    return NextResponse.json({ error: 'Invalid webhook signature' }, { status: 401, headers: NO_STORE });
  }

  let event: ResendWebhookEvent;
  try {
    event = JSON.parse(rawBody) as ResendWebhookEvent;
  } catch {
    return NextResponse.json({ error: 'Invalid JSON' }, { status: 400, headers: NO_STORE });
  }

  if (event.type !== 'email.received') {
    return NextResponse.json({ ok: true, ignored: true }, { headers: NO_STORE });
  }

  const emailId = typeof event.data?.email_id === 'string' ? event.data.email_id.trim() : '';
  if (!UUID_RE.test(emailId)) {
    return NextResponse.json({ error: 'Invalid email_id' }, { status: 400, headers: NO_STORE });
  }

  const matchedRecipient = matchAllowedRecipient(event.data?.to);
  if (!matchedRecipient) {
    return NextResponse.json({ ok: true, ignored: 'unlisted_recipient' }, { headers: NO_STORE });
  }

  const eventFromAddr = extractEmailAddress(typeof event.data?.from === 'string' ? event.data.from : '');
  if (eventFromAddr.endsWith('@veratheon.com')) {
    return NextResponse.json({ ok: true, ignored: 'loop_guard' }, { headers: NO_STORE });
  }

  const detailRes = await fetch(`https://api.resend.com/emails/receiving/${encodeURIComponent(emailId)}`, {
    headers: { Authorization: `Bearer ${apiKey}` },
    cache: 'no-store',
    signal: AbortSignal.timeout(10_000),
  });
  if (!detailRes.ok) {
    console.error('[webhooks/resend] failed to fetch received email:', detailRes.status);
    return NextResponse.json({ error: 'Could not retrieve inbound email' }, { status: 502, headers: NO_STORE });
  }

  const detail = (await detailRes.json()) as ReceivedEmailDetail;
  if (hasForwardLoopHeader(detail.headers)) {
    return NextResponse.json({ ok: true, ignored: 'loop_header' }, { headers: NO_STORE });
  }

  const origFromRaw = sanitizeHeaderLine(detail.from || event.data?.from || 'unknown');
  const origFromAddr = extractEmailAddress(origFromRaw);
  if (origFromAddr.endsWith('@veratheon.com')) {
    return NextResponse.json({ ok: true, ignored: 'loop_guard' }, { headers: NO_STORE });
  }

  const origSubject = sanitizeHeaderLine(detail.subject || event.data?.subject || '(no subject)');
  const forwardSubject = `[${matchedRecipient}] ${origSubject}`;
  const replyTo =
    (Array.isArray(detail.reply_to) && detail.reply_to.map(extractEmailAddress).find(Boolean)) ||
    origFromAddr ||
    undefined;

  const textBody = typeof detail.text === 'string' ? detail.text : '';
  const htmlBody = typeof detail.html === 'string' ? detail.html : '';

  const textHeader = `Forwarded from ${matchedRecipient}\nFrom: ${origFromRaw}\nSubject: ${origSubject}\n\n---\n\n`;
  const payload: Record<string, unknown> = {
    from: 'Veratheon Mail <noreply@veratheon.com>',
    to: [forwardTo],
    subject: forwardSubject,
    headers: { 'X-Veratheon-Forwarded': '1' },
    text: textHeader + (textBody || '(HTML-only message)'),
  };
  if (replyTo) {
    payload.reply_to = replyTo;
  }
  if (htmlBody) {
    const banner =
      `<div style="margin:0 0 16px;padding:10px 12px;border:1px solid #d4d4d8;border-radius:6px;background:#f4f4f5;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',sans-serif;font-size:12px;color:#27272a;">` +
      `<strong>Forwarded from:</strong> ${escapeHtml(matchedRecipient)}<br>` +
      `<strong>Original sender:</strong> ${escapeHtml(origFromRaw)}<br>` +
      `<strong>Subject:</strong> ${escapeHtml(origSubject)}` +
      `</div>`;
    payload.html = banner + htmlBody;
  }

  const sendRes = await fetch('https://api.resend.com/emails', {
    method: 'POST',
    headers: {
      Authorization: `Bearer ${apiKey}`,
      'Content-Type': 'application/json',
    },
    body: JSON.stringify(payload),
    cache: 'no-store',
    signal: AbortSignal.timeout(10_000),
  });
  if (!sendRes.ok) {
    console.error('[webhooks/resend] failed to forward email:', sendRes.status);
    return NextResponse.json({ error: 'Could not forward email' }, { status: 502, headers: NO_STORE });
  }

  return NextResponse.json({ ok: true, forwarded: true, recipient: matchedRecipient }, { headers: NO_STORE });
}
