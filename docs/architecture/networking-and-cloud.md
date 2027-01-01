# Networking, Zero-Relay Cloud & PWA

This document covers how browsers find and connect to your machines privately over Tailscale, how `veratheon.com` works without ever proxying terminal traffic, how auth/MFA/RLS protect the directory, and how zero-knowledge Web Push and the mobile/desktop PWA operate.

---

## 1. Tailscale Foundation & Automatic HTTPS (`tailscale serve`)

Veratheon never binds a public port or manages TLS certificates itself. Instead, it builds on your personal Tailscale WireGuard tailnet:

1. **Loopback-only Go listener (`internal/app/server.go`):** `veratheon` binds exclusively to `127.0.0.1:8372` (never `0.0.0.0`).
2. **Preflight & MagicDNS check (`internal/mux/peers/preflight.go`):** On `veratheon start`, `veratheon serve`, and `veratheon link`, Veratheon discovers the `tailscale` binary (including Windows `tailscale.exe` via WSL interop), runs `tailscale status --json`, verifies `BackendState == "Running"`, and confirms MagicDNS is enabled (`Self.DNSName != ""`).
3. **Automatic `tailscale serve`:** Veratheon inspects `tailscale serve status --json`. If port `8372` isn't already proxying to its loopback port, it automatically runs:
   ```sh
   tailscale serve --bg --https=8372 http://127.0.0.1:8372
   ```
   Tailscale automatically provisions a trusted Let's Encrypt TLS certificate for `https://<host>.<tailnet>.ts.net:8372` and forwards traffic inside WireGuard while injecting `X-Forwarded-For` and `Tailscale-User-Login`.
4. **WSL2 Mirrored-Networking Port Trick (`internal/mux/peers/origins.go`):** On WSL2 with Windows `tailscale.exe`, both Windows and WSL2 share loopback ports under mirrored networking. Veratheon detects this and binds Go to `127.0.0.1:8373` (`externalPort + 1`) while configuring Windows `tailscale.exe serve --https=8372 http://127.0.0.1:8373` so the external port stays `8372` with zero collision.
5. **Owner-Only Caller Identity (`internal/app/tailnet.go`):** Every request arriving through `tailscale serve` is checked against the machine's own Tailscale user: `Self` must be an untagged personal node (`len(Self.Tags) == 0`), the last IP in `X-Forwarded-For` must belong to an owned untagged peer (`UserID == Self.UserID && !ShareeNode`), and `Tailscale-User-Login` must match `Self`'s login. Shared nodes or other tailnet members are refused with `403`.

---

## 2. Multi-Host Peering: Direct Browser Connections vs. `/peer/<id>` Relay

A single Veratheon tab can show sessions across all of your machines (e.g., Mac mini, Linux desktop, WSL2 laptop) simultaneously.

### Discovery & Trust (`internal/mux/peers/`)
- Every 60s (with exponential startup retries `2s -> 60s`), `peers.Manager` inspects `tailscale status --json` for online peers owned by the same untagged Tailscale user (plus optional manual peers in `~/.veratheon/peers.json`).
- Concurrently probes `GET https://<peer>.ts.net:8372/api/build` (3s timeout, no redirects, 64 KiB cap).
- A peer becomes **trusted** only if not hidden, seen within 3 days, and currently vouched by Tailscale (within a `150s` grace window) or manually added.

### Direct Mode (Default on HTTPS & Cloud)
- When serving `index.html`, the host injects `<meta name="veratheon-peer-origins">` and adds each trusted peer's `https://` and `wss://` origin into its `Content-Security-Policy`.
- The browser (`web/assets/public/hosts.js`) connects **directly** to every peer host (`directOnly = true`). Each peer validates `Origin` against its own `s.peers.IsTrusted(Origin)` list (with a 5s rate-limited on-demand refresh) and emits `Access-Control-Allow-Origin`.

### Relay Fallback (`/peer/<hostID><rest>`)
- When opened locally on `http://127.0.0.1:8372` (loopback HTTP, which remote peers refuse as an `Origin`) or when one-click-linking an unlinked peer from `veratheon.com/app`, requests route through the local/gateway host's `/peer/<id>` relay (`internal/mux/peers/relay.go`, `internal/app/routes.go`).
- Relay security invariants:
  - Strict path validation (`ParseRelayPath`): rejects `\`, `//`, `.`/`..` (raw and percent-decoded), limits HTTP strictly to `/api/*` while **explicitly blocking `/api/agent*`**, and limits WebSockets strictly to `/ws`.
  - No transitive hopping: refuses peer-origin writes and WS upgrades.
  - Strict header allowlists (6 request headers, 14 response headers), sandboxed response CSP, and a `maxRelayUpgrades = 64` cap on hijacked WS tunnels.

---

## 3. Veratheon Cloud: The Zero-Relay Architecture

`https://veratheon.com` runs **Next.js `16.5.3` (App Router)** on **Vercel** backed by **Supabase Auth + Postgres 17** and **Resend SMTP** (`noreply@veratheon.com`).

### Why Zero-Relay?
A traditional cloud terminal proxies every byte through a hosted WebSocket server — creating high bandwidth bills, a single point of latency/failure, and a massive trust liability (the SaaS sees your SSH keys, source code, and shell output).

Veratheon Cloud stores **only a lightweight machine directory** (host name, slug, color, OS, build, Tailscale origin, hashed sync token, RLS-protected `browser_token`, and discovered peer summaries). It **never proxies a single terminal byte**.

### Step 1: Linking a Machine (`veratheon link`, RFC 8628 Device-Code Flow)

```mermaid
sequenceDiagram
    participant CLI as veratheon link (Host)
    participant Cloud as veratheon.com (Next.js + Postgres)
    participant User as Authenticated Browser (aal2)

    CLI->>Cloud: POST /api/device/start {host_id, host_name, os}
    Cloud-->>CLI: {device_code (hashed in DB), user_code "XXXX-XXXX", verification_uri_complete}
    CLI->>User: Opens https://veratheon.com/link?code=XXXX-XXXX
    User->>Cloud: GET /api/device/approve (anti-phishing preview: host name, OS, relink status)
    User->>Cloud: POST /api/device/approve (CSRF + aal2 -> approve_device_code RPC, 50-host cap)
    loop Every 2s until approved (10m TTL)
        CLI->>Cloud: POST /api/device/poll {device_code}
    end
    Cloud->>Cloud: Mint vth_host_<56hex> in memory -> consume_approved_device_code RPC (stores SHA-256 hash only)
    Cloud-->>CLI: {status: "approved", token: "vth_host_...", email}
    CLI->>CLI: Generate local browserToken "vth_brw_<32B>" -> write ~/.veratheon/cloud.json (0600)
    CLI->>Cloud: POST /api/hosts/heartbeat (origin, metadata, browser_token, peers)
```

- Plaintext `vth_host_*` tokens **never touch Postgres** — `/api/device/poll` generates the token in memory, hashes it with SHA-256, atomically consumes the approved code in `consume_approved_device_code`, and returns the plaintext once to the CLI.
- `internal/app/cloud_sync.go` runs a **change-only heartbeat loop** (60s check ticker + immediate push on rename/color/peer change, exponential backoff `15s -> 15m`). It computes a SHA-256 fingerprint of host metadata and skips the HTTP call when nothing changed — keeping Supabase & Vercel usage near zero at idle. It also refuses to overwrite a valid Tailscale origin with empty during laptop sleep/wake blips.
- `/api/hosts/heartbeat` strictly uses `.update()` (never `.upsert()`), preventing a deleted host from resurrecting itself (`401` causes the daemon to stop retrying until `cloud.json` changes).

### Step 2: Build-Time Shell Sync -> Per-Request Exact-Host Injection

1. **Build-time sync (`scripts/sync-cloud-mux.mjs`, `make sync-cloud`):**
   - Bundles the exact same embedded `web/assets/` frontend via `esbuild` into 3 content-hashed immutable assets under `cloud/web/public/mux/`: `boot-<hash>.js`, `style-<hash>.css`, and `app-<hash>.js` (keeping Highlight.js grammars external for lazy loading).
   - Generates `cloud/web/lib/mux-template.ts` (`MUX_SHELL_HTML`) with the inline SVG `#icon-sprite`, bundled font catalog, and a `<!--VERATHEON_HOST_META-->` placeholder.
2. **Per-request rendering (`cloud/web/app/app/[slug]/route.ts`):**
   - Verifies Supabase session + `aal2` MFA + fetches all of the user's linked hosts via `createAdminClient()` (required because `browser_token` is column-revoked from client roles).
   - Builds an **exact, non-wildcard CSP** listing only the validated `https://<host>.ts.net[:port]` and `wss://<host>.ts.net[:port]` origins of that specific user's linked hosts (`script-src 'self'` with **no** `'unsafe-inline'`, `Cache-Control: no-store, private`, `Referrer-Policy: no-referrer`).
   - Injects `<meta name="veratheon-cloud-hosts">` containing each host's Tailscale origin and `vth_brw_*` token.
3. **Browser direct handoff (`web/assets/public/hosts.js`):**
   - Reads and immediately removes `<meta name="veratheon-cloud-hosts">` from the DOM.
   - Sends REST calls straight to each Tailscale host with `X-Veratheon-Token` + `credentials: 'omit'`.
   - Before any WebSocket upgrade, calls **`POST /api/ws-ticket`** (authenticated via `X-Veratheon-Token` header) to mint a **single-use, origin-bound 30-second ticket** (`wss://<host>.ts.net:8372/ws?ticket=...`), keeping the long-lived `browser_token` out of URLs and browser diagnostics.
   - The Go server emits `Access-Control-Allow-Private-Network: true` on cloud preflights when requested (Chromium Private Network Access for `100.64.0.0/10` Tailscale CGNAT IPs).

---

## 4. Auth, Own-Domain Google OIDC, MFA & Postgres 17 RLS

### Authentication (`cloud/web/app/auth/**`, `cloud/supabase/supabase/config.toml`)
- **Email + Password:** `minimum_password_length = 12`, email confirmation required, delivered from `Veratheon <noreply@veratheon.com>` via **Resend Custom SMTP** (`smtp.resend.com:465`, domain-scoped sending key).
- **GitHub OAuth:** Standard Supabase OAuth PKCE flow returning to `/auth/callback`.
- **Own-Domain Google OIDC (`/auth/google` -> `/auth/google/callback`):**
  - Instead of bouncing users through `https://<ref>.supabase.co/auth/v1/callback` (which displays an ugly `*.supabase.co` domain on Google's consent screen unless paying for a custom Supabase Auth domain), Veratheon runs its own server-side OIDC flow directly on `https://veratheon.com`:
  - `/auth/google` generates a 24-byte `state`, a 24-byte `rawNonce` (sending `SHA-256(rawNonce)` to Google), and PKCE `S256` challenge, storing them in an `HttpOnly; Secure; SameSite=Lax; Path=/auth/google` cookie (10m TTL).
  - `/auth/google/callback` verifies `state` in constant time, exchanges the auth code directly with `https://oauth2.googleapis.com/token`, and hands the verified `id_token` + raw `nonce` to `supabase.auth.signInWithIdToken({ provider: 'google', token, nonce })`.
- **Scoped Sign-Out (`POST /auth/signout`):** Calls `supabase.auth.signOut({ scope: 'local' })` so signing out of a desktop browser doesn't boot your iPhone PWA. Password reset (`/auth/reset`) and MFA recovery (`/api/mfa/recover`) call `signOut({ scope: 'others' })` to invalidate all other sessions.

### TOTP MFA & Recovery Codes (`cloud/web/lib/mfa.ts`)
- Opt-in onboarding (`/auth/mfa/setup`) after sign-in; once enrolled, `aal2` is enforced in **every** Next.js dashboard/API route **and** at the Postgres RLS layer.
- Generates **8 backup recovery codes** (`XXXXX-XXXXX`, 50 bits entropy from a 32-char unambiguous alphabet), stored only as domain-separated hashes `SHA-256("<userId>:<normalized>")`.
- Rotated transactionally (`replace_mfa_recovery_codes` RPC) and consumed atomically (`consume_mfa_recovery_code` RPC). Lockout recovery (`/api/mfa/recover`) has dual rate limits (`5/15m` per user + `15/15m` per IP), removes TOTP factors, wipes remaining codes, and revokes all other sessions.

### Postgres 17 Schema & Defense-in-Depth RLS (`cloud/supabase/supabase/migrations/`)

All 6 tables in `public` have RLS enabled; 4 internal tables (`host_tokens`, `device_auth_codes`, `mfa_recovery_codes`, `feedback`) have `REVOKE ALL` from `anon, authenticated` (strictly `service_role` only):

| Table | Purpose & Access Control |
| --- | --- |
| `public.profiles` | User profile & `mfa_prompt_dismissed_at`. Client `SELECT` limited to `(id, email, display_name)`; writes via `service_role`; restrictive `mfa_satisfied()` RLS. |
| `public.hosts` | Linked host metadata (`CHECK` regex enforces `origin` is `''` or `https://*.ts.net[:port]`). Client `SELECT` allowed on all columns **except `browser_token`**; restrictive `mfa_satisfied()` RLS; writes via `service_role`. |
| `public.host_tokens` | SHA-256 hashes of `vth_host_*` bearer tokens (`revoked_at`, `last_used_at`). Server-only. |
| `public.device_auth_codes` | Pending/approved/consumed RFC 8628 flows (stores only `device_code_hash`). Server-only. |
| `public.mfa_recovery_codes` | Per-user salted SHA-256 hashes of backup codes (`used_at`). Server-only. |
| `public.feedback` | Secret-scrubbed user/agent bug reports (`open`/`acknowledged`/`fixed`/`wontfix`). Server-only. |

Key SQL invariants:
- **`public.mfa_satisfied()`** (restrictive RLS policy): fails closed — returns true only if `auth.jwt()->>'aal' = 'aal2'` OR the user has zero verified factors in `auth.mfa_factors`. Even a buggy Next.js route cannot leak `hosts` or `profiles` to an `aal1` JWT.
- **Advisory locks (`pg_advisory_xact_lock`):** `approve_device_code` and `consume_approved_device_code` lock per-user transactions to prevent race conditions against the **50-host per-user cap** and duplicate slug allocation (also reserving `'security'` so a host can never collide with `/app/security`).

### Static Caching vs. Auth Refresh (`cloud/web/proxy.ts`)
Next.js `proxy.ts` matches **only** authenticated paths (`/app/*`, `/auth/*`, `/link/*`, `/api/*` auth endpoints) and only initializes Supabase when an `sb-*` cookie is present. Marketing pages (`/`, `/docs/[slug]`, `/privacy`, `/terms`) stay purely static/edge-cacheable while `BrandHeader` checks `document.cookie.includes('sb-')` client-side to toggle the header CTA.

---

## 5. Zero-Knowledge Web Push (`internal/mux/push/`, `sw.js`)

Even when installed as a PWA from `https://veratheon.com`, Veratheon Cloud **never** touches Web Push keys, endpoints, or notification text:

1. Each Go host generates its own P-256 VAPID keypair (`~/.veratheon/push.json`, mode `0600`) and signs RFC 8292 ES256 JWTs directly.
2. When you enable notifications in the browser (`web/assets/public/notify.js`), the browser subscribes using one gateway host's VAPID public key (`POST /api/push/subscribe`) and tells every other connected host (`POST /api/push/forward`, `{target: gw.origin}`, verified via `s.peers.IsTrusted`) to forward notifications to that gateway.
3. When a session needs attention (bell, OSC notify, agent idle, or MCP `ask`), the host encrypts the JSON payload using **RFC 8291 (`aes128gcm`)** — ephemeral P-256 ECDH + HKDF + AES-128-GCM — and POSTs it directly to Apple/Mozilla/Google's push endpoint (or forwards over Tailscale to the gateway host's `POST /api/push/peer`).
4. **SSRF protection (`push/dial.go`):** `net.Dialer.Control` inspects the resolved IP before every outbound push connection and **blocks all loopback, RFC 1918 private, link-local, multicast, CGNAT/Tailscale (`100.64.0.0/10`), and reserved ranges**, with proxies and redirects disabled.

---

## 6. Progressive Web App (PWA) & Mobile/macOS Standalone Engineering

`cloud/web/public/manifest.webmanifest` (`id: "/app"`, `start_url: "/app"`, `display: "standalone"`) and `cloud/web/public/sw.js` turn Veratheon into an installable app on iOS, Android, macOS Safari ("Add to Dock"), Windows, and Linux:

- **Zero app-data caching in `sw.js`:** The Service Worker never intercepts cross-origin Tailscale traffic and never caches authenticated pages or terminal data. Same-origin navigations go straight to network (falling back on offline to an inline CSP-locked `503` page). The only persisted SW entry is the last visited `/app/<slug>` path (`veratheon-sw-meta` cache, validated against `/^\/app\/[A-Za-z0-9_-]+$/`) so tapping a push notification reopens the right host — and signing out or deleting an account posts `{ t: 'veratheon-signout' }` to wipe `veratheon-sw-meta`.
- **iOS WebKit standalone viewport fix (`style.css`, `app.js`):** In iOS standalone PWAs with `viewport-fit=cover`, `height: 100%` and `position: fixed; inset: 0` stop ~57pt short of the home indicator, leaving a dead bar under `#keybar`. Under `@media ((display-mode: standalone) or (display-mode: fullscreen)) and (pointer: coarse)`, Veratheon locks `#app` to `height: 100vh; bottom: auto` when the soft keyboard is closed and switches to exact `visualViewport.height` only when the keyboard opens (`kb > 140px`).
- **macOS Safari Web App safe-area fix (`motion-boot.js`, `app/layout.tsx`):** Detects standalone macOS Safari Web Apps (`Macintosh` + `AppleWebKit` + standalone, non-Chromium/non-touch) and sets `data-mac-webapp="1"`, reserving `40px` top padding so macOS window controls never overlap the header logo or sidebar toggle.
