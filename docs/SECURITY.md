# Security

> **Scope:** Security vulnerabilities, auth/isolation gaps, and defense-in-depth hardening.
>
> **Triage Rule (Fix-on-Sight vs. Log-and-Schedule):**
> - **Critical / High (Fix on sight):** Exploitable auth/RLS bypasses, injection/XSS, credential leaks, unauthorized remote access, or broken security invariants. Fix immediately (before deploy/merge) and record a brief resolved entry below for audit history.
> - **Medium / Low (Log and schedule):** Defense-in-depth hardening or architectural upgrades (e.g., CSP nonce migration) that carry migration risk or require infra decisions. Log here with Severity + Priority and schedule deliberately.

---

## Open

### SEC-007 — Next.js App Router `'unsafe-inline'` in Cloud CSP
- **Severity:** Low | **Priority:** P2
- **Where:** `cloud/web/next.config.ts`, `cloud/web/app/layout.tsx`
- **Details:** Next.js App Router emits inline RSC hydration scripts alongside `THEME_BOOT`, requiring `script-src 'self' 'unsafe-inline'` on Next.js pages unless migrating to per-request CSP nonces (which disables static/ISR caching on public pages). Note: `/app/[slug]` already enforces strict `script-src 'self'` with zero `'unsafe-inline'`, and `/mux/icons/agents/*.svg` + `/mark.svg` are sandboxed with `default-src 'none'; style-src 'unsafe-inline'; sandbox`.

### SEC-010 — Remaining defense-in-depth hardening items
- **Severity:** Low | **Priority:** P3
- **Details:**
  - `sessions.Store` mutators (`Rename`, `Kill`, `CaptureText`, `CaptureHistory` in `internal/mux/sessions/`) rely on HTTP route callers (`routes.go`) to enforce `IDRe` and `@veratheon` ownership rather than self-enforcing.
  - `internal/mux/peers/relay.go:222-235` `RelayUpgrade` should clear hijacked `clientConn.SetDeadline(time.Time{})` and pass `r.Context()` to upstream dial.
  - `internal/app/cloud.go:123-125` retains legacy `?token=` WebSocket fallback for older cached pages when `/api/ws-ticket` returns 404; remove once all clients are past `v0.1.7`.

---

## Fixed (Launch Hardening — 2027-01-01)

- **SEC-004 (`isSameOriginRequest`)** — Already fails closed when both `Origin` and `Sec-Fetch-Site` are absent (`cloud/web/lib/validate.ts:64-75`).
- **SEC-005 (Durable cross-isolate rate limiting)** — Added Postgres-backed `private.rate_limits` + `public.consume_rate_limit` (`cloud/supabase/supabase/migrations/20270101000001_launch_hardening.sql`) and wired `checkDurableRateLimit` into `/api/mfa/recover` (`failClosed: true`), `/api/device/start`, `/api/device/approve`, and `/api/feedback`. `clientIPKey()` prioritizes `x-vercel-forwarded-for`, `x-real-ip`, and rightmost `x-forwarded-for`.
- **SEC-006 (Single-use WS tickets)** — Implemented origin-bound 30s single-use tickets at `POST /api/ws-ticket` (`internal/app/ws_ticket.go`, `web/assets/public/hosts.js`).
- **SEC-008 & SEC-009** — `internal/obs/logger.go` removed; P-256 curve/key validation and RFC 8291 bounds implemented in `internal/mux/push/crypto.go`.
- **Supabase Security Advisor hardening (`20270101000001_launch_hardening.sql`)** — Moved `handle_new_user()` and `mfa_satisfied()` into non-exposed `private` schema, wrapped `auth.uid()`/`private.mfa_satisfied()` in scalar subqueries (`auth_rls_initplan`), and added covering FK indexes on `device_auth_codes(user_id)` and `feedback(user_id)`.
- **Tagged Tailscale nodes & static error headers** — Rejected tagged Tailscale nodes at preflight (`internal/mux/peers/preflight.go`) and runtime caller check (`403` in `internal/app/tailnet.go`); added `setSecHeaders` on static 403/404 responses (`internal/app/static.go`).
- **Cross-device Auth email templates & SW bypass** — Pushed branded `token_hash` templates for confirmation, password recovery, and email change to Supabase Auth; bypassed Service Worker navigation interception on `/auth/*`, `/api/*`, and `/install`.

---

## Fixed (Wave 2)

- **SEC-001 — Relinking host token rotation, `"security"` SQL slug reservation, and `/api/hosts/revoke` rate limit** (`Medium`) — updated `approve_device_code` in `cloud/supabase/supabase/migrations/20261225000002_audit_hardening.sql` and `/api/hosts/revoke/route.ts`.
- **SEC-002 — Host deletion vs. heartbeat resurrection window** (`Medium`) — switched `cloud/web/app/api/hosts/heartbeat/route.ts` from `.upsert(...)` to `.update(...)` so deleted hosts can never be resurrected.
- **SEC-003 — Transactional MFA recovery code rotation & checked DB errors** (`Medium`) — added `replace_mfa_recovery_codes` Postgres RPC and checked errors in `cloud/web/lib/mfa.ts`.

---

## Fixed (Wave 1)

- **HTML attribute breakout / DOM injection in embedded Markdown viewer** (`High`) — rejected whitespace in external `safeHref` and excluded `\u0000` from `URL_BARE` in `web/assets/public/markdown.js` (synced to `cloud/web`).
- **Fail-open control/bidi character sanitization in `show op=ref` & `notify op=link ref=`** (`High`) — replaced fail-open `CleanText` check with `sanitizeDisplayText` in `internal/mcp/unified/{enter,show,notify_ask}.go`.
- **MFA `aal2` bypass on `public.profiles` RLS and `/api/feedback` + missing CSRF on `/api/feedback`** (`High`) — enforced `getMfaStatus` + `isSameOriginRequest` + `Content-Type` in `cloud/web/app/api/feedback/route.ts` and added `profiles_require_mfa_if_enrolled` + explicit `REVOKE ALL` on `device_auth_codes`/`feedback` in `cloud/supabase/supabase/migrations/20261225000002_audit_hardening.sql`.
- **Unchecked `deleteFactor` errors & orphaned recovery codes on `/api/mfa/recover`** (`High`) — checked errors and cleared remaining recovery codes in `cloud/web/app/api/mfa/recover/route.ts`.
- **Peer relay `/api/agent` percent-encoding bypass (`/api/%61gent`)** (`Medium`) — percent-decoded path before checking `agentAPIRe`/`dotSegRe`/`/api/` in `internal/mux/peers/relay.go`.
- **`wsMaxClients` TOCTOU cap bypass** (`Medium`) — reserved `wsPending` slot under `wsMu` in `internal/app/ws.go`.
- **Loopback restriction & HTTP method enforcement on `/fsstore/` and `/fsblobs/`** (`Medium`) — locked to direct loopback in `internal/app/http.go` and `GET`/`HEAD` only in `internal/storage/fsstore/fsstore.go`.
