import crypto from 'node:crypto';
import test from 'node:test';
import assert from 'node:assert/strict';
import type { NextRequest } from 'next/server';
import {
  sanitizeNextPath,
  validateTailscaleOrigin,
  validateBrowserToken,
  normalizeUserCode,
  isSameOriginRequest,
  checkRateLimit,
  _resetRateLimitForTests,
} from '@/lib/validate';
import {
  extractEmailAddress,
  matchAllowedRecipient,
  verifySvixSignature,
} from '@/lib/resend-inbound';

function fakeReq(headers: Record<string, string>, origin = 'https://veratheon.com'): NextRequest {
  const h = new Headers(headers);
  return {
    headers: h,
    nextUrl: new URL(origin),
  } as unknown as NextRequest;
}

test('sanitizeNextPath permits /auth/reset while blocking other /auth routes and open redirects', () => {
  assert.equal(sanitizeNextPath('/auth/reset'), '/auth/reset');
  assert.equal(sanitizeNextPath('/app/my-box?s=abc/$1'), '/app/my-box?s=abc/$1');
  assert.equal(sanitizeNextPath('/auth'), '/app');
  assert.equal(sanitizeNextPath('/auth/callback?code=123'), '/app');
  assert.equal(sanitizeNextPath('/auth/google'), '/app');
  assert.equal(sanitizeNextPath('/auth/reset/extra'), '/app');
  assert.equal(sanitizeNextPath('//evil.example/path'), '/app');
  assert.equal(sanitizeNextPath('https://evil.example/path'), '/app');
  assert.equal(sanitizeNextPath('/\\evil.example'), '/app');
  assert.equal(sanitizeNextPath('/app\nSet-Cookie: a=1'), '/app');
});

test('validateTailscaleOrigin enforces canonical https://*.ts.net origins', () => {
  assert.equal(validateTailscaleOrigin(''), '');
  assert.equal(
    validateTailscaleOrigin('https://mac-mini.tail123456.ts.net:8372'),
    'https://mac-mini.tail123456.ts.net:8372',
  );
  assert.equal(validateTailscaleOrigin('http://mac-mini.tail123456.ts.net:8372'), null);
  assert.equal(validateTailscaleOrigin('https://user:pass@mac-mini.tail123456.ts.net:8372'), null);
  assert.equal(validateTailscaleOrigin('https://mac-mini.ts.net'), null);
  assert.equal(validateTailscaleOrigin('https://evil.com'), null);
  assert.equal(validateTailscaleOrigin('https://mac-mini.tail123456.ts.net:8372/path'), null);
});

test('validateBrowserToken validates vth_brw_ prefix and length', () => {
  assert.equal(validateBrowserToken('vth_brw_' + 'a'.repeat(43)), true);
  assert.equal(validateBrowserToken('vth_host_' + 'a'.repeat(43)), false);
  assert.equal(validateBrowserToken('vth_brw_short'), false);
});

test('isSameOriginRequest enforces Sec-Fetch-Site and Origin', () => {
  const prevSite = process.env.NEXT_PUBLIC_SITE_URL;
  process.env.NEXT_PUBLIC_SITE_URL = 'https://veratheon.com';
  try {
    assert.equal(
      isSameOriginRequest(fakeReq({ origin: 'https://veratheon.com', 'sec-fetch-site': 'same-origin' })),
      true,
    );
    assert.equal(
      isSameOriginRequest(fakeReq({ origin: 'https://evil.example', 'sec-fetch-site': 'cross-site' })),
      false,
    );
    assert.equal(
      isSameOriginRequest(fakeReq({ origin: 'https://evil.example', 'sec-fetch-site': 'same-origin' })),
      false,
    );
    assert.equal(isSameOriginRequest(fakeReq({})), false);
    assert.equal(isSameOriginRequest(fakeReq({ 'sec-fetch-site': 'same-origin' })), true);
  } finally {
    if (prevSite === undefined) delete process.env.NEXT_PUBLIC_SITE_URL;
    else process.env.NEXT_PUBLIC_SITE_URL = prevSite;
  }
});

test('checkRateLimit isolates namespaces so public floods cannot evict MFA lockouts', () => {
  _resetRateLimitForTests();
  assert.equal(checkRateLimit('mfa-recover-user:victim', 2, 60_000), true);
  assert.equal(checkRateLimit('mfa-recover-user:victim', 2, 60_000), true);
  assert.equal(checkRateLimit('mfa-recover-user:victim', 2, 60_000), false);

  // Flood an unrelated public namespace beyond the per-namespace cap.
  for (let i = 0; i < 3000; i++) {
    checkRateLimit(`dev-start:ip-${i}`, 15, 60_000);
  }

  // MFA lockout counter must remain intact.
  assert.equal(checkRateLimit('mfa-recover-user:victim', 2, 60_000), false);
});

test('normalizeUserCode formats 8-character codes with or without hyphens', () => {
  assert.equal(normalizeUserCode('abcd1234'), 'ABCD-1234');
  assert.equal(normalizeUserCode(' abcd-1234 '), 'ABCD-1234');
  assert.equal(normalizeUserCode('abcd 1234'), 'ABCD-1234');
  assert.equal(normalizeUserCode('short'), 'SHORT');
});

test('resend-inbound verifies Svix signatures and filters allowed recipients', () => {
  const key = Buffer.from('0123456789abcdef0123456789abcdef');
  const secret = `whsec_${key.toString('base64')}`;
  const rawBody = '{"type":"email.received"}';
  const svixId = 'msg_test123';
  const nowSec = 1_800_000_000;
  const sig = crypto.createHmac('sha256', key).update(`${svixId}.${nowSec}.${rawBody}`).digest('base64');

  assert.equal(
    verifySvixSignature({
      rawBody,
      svixId,
      svixTimestamp: String(nowSec),
      svixSignature: `v1,${sig}`,
      secret,
      nowSec: nowSec + 10,
    }),
    true,
  );
  assert.equal(
    verifySvixSignature({
      rawBody: rawBody + ' ',
      svixId,
      svixTimestamp: String(nowSec),
      svixSignature: `v1,${sig}`,
      secret,
      nowSec: nowSec + 10,
    }),
    false,
  );
  assert.equal(
    verifySvixSignature({
      rawBody,
      svixId,
      svixTimestamp: String(nowSec - 600),
      svixSignature: `v1,${sig}`,
      secret,
      nowSec,
    }),
    false,
  );

  assert.equal(extractEmailAddress('Alice <Support@Veratheon.com>'), 'support@veratheon.com');
  assert.equal(matchAllowedRecipient(['random@veratheon.com', 'Privacy <privacy@veratheon.com>']), 'privacy@veratheon.com');
  assert.equal(matchAllowedRecipient(['noreply@veratheon.com', 'spam@veratheon.com']), '');
});
