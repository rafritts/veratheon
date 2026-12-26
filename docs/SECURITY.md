# Security

> **Scope:** Security vulnerabilities, auth/isolation gaps, and defense-in-depth hardening.
>
> **Triage Rule (Fix-on-Sight vs. Log-and-Schedule):**
> - **Critical / High (Fix on sight):** Exploitable auth/RLS bypasses, injection/XSS, credential leaks, unauthorized remote access, or broken security invariants. Fix immediately (before deploy/merge) and record a brief resolved entry below for audit history.
> - **Medium / Low (Log and schedule):** Defense-in-depth hardening or architectural upgrades (e.g., short-lived WS tickets, distributed rate limiting, CSP nonce migration) that carry migration risk or require infra decisions. Log here with Severity + Priority and schedule deliberately.

---

## Open

### SEC-004 — `isSameOriginRequest` fails open when both `Sec-Fetch-Site` and `Origin` are absent
- **Severity:** Medium | **Priority:** P2
- **Where:** `cloud/web/lib/validate.ts:58-71`
- **Details:** Defense-in-depth CSRF helper returns `true` when neither header is present; state-changing browser routes should require a matching `Origin` header (or `Sec-Fetch-Site: same-origin`).

### SEC-005 — In-memory serverless rate limiter resets per isolate (affects `/api/mfa/recover` brute-force cap)
- **Severity:** Medium | **Priority:** P2
- **Where:** `cloud/web/lib/validate.ts:73-103`, `cloud/web/app/api/mfa/recover/route.ts:38-39`
- **Details:** `buckets` is a module-level `Map` that resets per Vercel isolate/cold start, and `clientIPKey()` trusts the leftmost `x-forwarded-for` entry. Back MFA recovery rate limiting with a durable store (Postgres RPC or KV/Upstash) and use platform-verified IP headers.

### SEC-006 — Long-lived `browser_token` passed in WebSocket query string
- **Severity:** Low | **Priority:** P2
- **Where:** `web/assets/public/hosts.js:203`, `internal/app/cloud.go`
- **Details:** `wsUrl()` puts long-lived `vth_brw_*` in `?token=...`, risking leakage in browser diagnostics/logs. Migrate to a short-lived single-use WS ticket endpoint or subprotocol handshake.

### SEC-007 — Global `'unsafe-inline'` in Cloud CSP & weaker CSP on `/mux/icons/agents/*.svg`
- **Severity:** Low | **Priority:** P2
- **Where:** `cloud/web/next.config.ts:31`, `cloud/web/app/layout.tsx:17`
- **Details:** `script-src 'self' 'unsafe-inline'` is enabled site-wide solely for the inline `THEME_BOOT` script; moving `THEME_BOOT` to a tiny static asset (or nonce) removes `'unsafe-inline'`. Also serve `/mux/icons/agents/*.svg` with `default-src 'none'; sandbox` matching local Go (`internal/app/static.go:138`).

### SEC-008 — `obs.Init` creates log files `0o644` (world-readable) even in `Dev` mode
- **Severity:** Low | **Priority:** P2
- **Where:** `internal/obs/logger.go:51`
- **Details:** Tighten to `0o600` matching `server.log` and `tray.log`.

### SEC-009 — Web Push crypto & forward-origin validation gaps
- **Severity:** Low | **Priority:** P2
- **Where:** `internal/mux/push/crypto.go:71-91, 113-181`, `internal/mux/push/push.go:89-109, 314-330, 409`
- **Details:** Validate P-256 curve membership in `CleanSubscription`, verify `1 <= d < N` and `d*G == (x, y)` in `ParseVAPIDPrivate`, enforce `len(salt) == 16` & plaintext record bounds in `Encrypt`, validate URL/origin in `AddForward`, and strip default `:443` from VAPID `aud`.

### SEC-010 — Defense-in-depth hardening items
- **Severity:** Low | **Priority:** P3
- **Details:**
  - `sessions.Store` mutators (`Rename`, `Kill`, `CaptureText`, `CaptureHistory` in `internal/mux/sessions/`) should self-enforce `IDRe` and `@veratheon` ownership rather than relying solely on HTTP route callers.
  - `internal/app/static.go` error responses (`403`/`404`) omit `setSecHeaders`.
  - `scripts/install.sh:36-57` interpolates `$PREFIX`/`$HOME` into launchd XML without escaping `&`/`<`.
  - `internal/mux/peers/relay.go:222-235` `RelayUpgrade` should clear hijacked `clientConn.SetDeadline(time.Time{})` and pass `r.Context()` to upstream dial.
  - `cloud/web/lib/origin.ts:6-7` ignores `www.veratheon.com` vs apex when `NEXT_PUBLIC_SITE_URL` is set, risking cookie/CSRF origin mismatch (redirect `www` -> apex at edge/proxy).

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
