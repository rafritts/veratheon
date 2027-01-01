# Security Model, Supply Chain & Operations

This document covers Veratheon's defense-in-depth security model across both the Go host binary and Veratheon Cloud, plus how updates, services, the desktop tray, SLSA build attestations, and compile-time guard tests work.

---

## 1. Threat Model & Defense-in-Depth Matrix

Because Veratheon provides live shell access to personal developer machines, every single network and browser boundary is independently enforced:

| Threat | Defenses in Veratheon |
| --- | --- |
| **Unauthorized remote network access** | Go binds strictly to `127.0.0.1:8372` (never `0.0.0.0`). Remote access requires WireGuard-encrypted `tailscale serve`. `checkTailscaleCaller` verifies both `X-Forwarded-For` (owned untagged peer IP) and `Tailscale-User-Login` (matches host's own account) — rejecting shared nodes and other tailnet users with `403`. |
| **DNS rebinding against localhost** | `hostRefusal(r.Host)` (`internal/app/http.go`, `peers/hostnames.go`) allows only `localhost`, `127.0.0.1`, `[::1]`, explicit `VERATHEON_HOSTS`, or this machine's own Tailscale `DNSName` + `CertDomains`. |
| **CSRF / Cross-origin attacks** | **Go host:** `originAccess(r)` + `Sec-Fetch-Site` reject foreign origins and originless mutations (`403`); `/mcp` is strictly direct loopback only. **Cloud:** `isSameOriginRequest` fails closed when both `Origin` and `Sec-Fetch-Site` are absent, and state-changing JSON routes additionally enforce `Content-Type: application/json` (`415`). |
| **WebSocket token leakage in URLs/logs** | Cloud browsers never put long-lived `vth_brw_*` tokens in WS URLs. Instead, `POST /api/ws-ticket` (authenticated via `X-Veratheon-Token` header) mints a 32-byte **single-use, origin-bound 30-second ticket** (`ws_ticket.go`, deleted immediately on first lookup). |
| **XSS / Script injection / Malicious SVGs** | **Exact per-host CSP** on `/app/[slug]` (`script-src 'self'` with zero `'unsafe-inline'`, `connect-src` pinned to exact user `.ts.net` origins). **SVG sandboxing** (`default-src 'none'; style-src 'unsafe-inline'; sandbox`) on all served SVGs and peer relays. Markdown preview escapes all HTML, blocks `javascript:`/`data:`, and never auto-fetches remote images. Agent UI uses exclusively `textContent`. |
| **Malicious Git repositories** | `files/git.go` disables hooks (`core.hooksPath=/dev/null`), fsmonitor, lazy fetches, and external diff protocols, caps output (`4 MiB`) and runtime (`10s`), and runs `guardFilters` to neutralize repo-local `filter.*.clean/smudge/process` commands before running `git diff`. |
| **SSRF via Web Push endpoints** | `push/dial.go` hooks `net.Dialer.Control` to reject loopback, RFC 1918 private, link-local, multicast, CGNAT/Tailscale (`100.64.0.0/10`), and reserved IPv4/IPv6 ranges before connecting, with proxies and redirects disabled. |
| **Session/MFA bypass on Cloud DB** | Every table has RLS enabled. `host_tokens`, `device_auth_codes`, `mfa_recovery_codes`, and `feedback` have `REVOKE ALL` from client roles. `hosts.browser_token` is column-revoked from `authenticated`. Restrictive `public.mfa_satisfied()` RLS policy fails closed on `aal1` JWTs whenever a verified TOTP factor exists. |
| **Account/MFA brute-force & races** | Namespace-isolated sliding-window rate limiter (`validate.ts` — public buckets cannot evict MFA lockout buckets); dual user+IP caps on `/api/mfa/recover` (5/15m user, 15/15m IP); `pg_advisory_xact_lock` on device approval/consumption; constant-time token comparisons (`subtle.ConstantTimeCompare` / `crypto.timingSafeEqual`). |
| **Secret leakage in logs & feedback** | Structured `obs.E` errors and `agenthub.Note` never log terminal output or file contents. Feedback submission runs 9–16 secret regexes plus exact live-token checks before storing or transmitting. |
| **Compromised release binaries** | `veratheon update` and `/install` verify SHA-256 against `checksums.txt`, run a pre-swap smoke test (`<staged> version`), swap atomically, and support `gh attestation verify` against GitHub Actions SLSA build provenance. |

### Token Taxonomy

| Token | Format & Entropy | Where Stored | Scope & Purpose |
| --- | --- | --- | --- |
| **MCP Host Token** | 32B `crypto/rand` base64url | `~/.veratheon/agent.json` (`0600`), rotated every server start | Authenticates loopback `POST /mcp` callers (`veratheon mcp`). |
| **Session Secret** | 24B `crypto/rand` base64url | tmux option `@veratheon_secret` + env `VERATHEON_SESSION_TOKEN` | Proves an MCP caller actually lives inside a given tmux session. |
| **Cloud Host Token** | `vth_host_` + 56 hex chars | Plaintext in `~/.veratheon/cloud.json` (`0600`); **SHA-256 hash only** in Postgres `host_tokens` | Authenticates host `POST /api/hosts/heartbeat`, `/revoke`, and `/feedback`. |
| **Browser Token** | `vth_brw_` + 32B base64url | Generated locally in `cloud.json`; synced to `hosts.browser_token` (column-revoked from client roles) | Authenticates `https://veratheon.com` browser REST calls (`X-Veratheon-Token`) to that Tailscale host. |
| **WebSocket Ticket** | 32B `crypto/rand` base64url | In-memory only on Go host (TTL `30s`, cap `256`, origin-bound, single-use) | Authenticates `wss://.../ws?ticket=...` upgrades without exposing `vth_brw_*` in URLs. |
| **MFA Recovery Codes** | 8× `XXXXX-XXXXX` (50 bits each) | `SHA-256("<userId>:<normalized>")` in `mfa_recovery_codes` | One-time atomic lockout recovery (`consume_mfa_recovery_code`). |

### Real-World Browser Lesson: `Referrer-Policy: no-referrer` and `Origin: null`
An important security-header subtlety learned in production: setting `Referrer-Policy: no-referrer` on pages containing native `<form method="post">` elements (like `/app`'s Sign Out button) causes Chromium-based browsers (Chrome, Brave, Edge) to send **`Origin: null`** even on same-origin POSTs — triggering CSRF `403` refusals.

Veratheon solves this cleanly across two layers:
- Pages with forms (`/app`, `/auth/*`, `/link`, `/app/security`) send `Referrer-Policy: same-origin` (real `Origin` on same-origin POSTs, zero referrer leaked to external sites), while `/app/[slug]` and self-hosted Go HTML (which use zero native form POSTs) keep `Referrer-Policy: no-referrer`.
- Sign-out in `BrandHeader.tsx` and `MfaVerifyCard.tsx` posts via same-origin `fetch('/auth/signout', { method: 'POST', credentials: 'same-origin', headers: { Accept: 'application/json' } })` (sending `{ t: 'veratheon-signout' }` to clear SW metadata first) while retaining standard `303 -> /` form support for non-JS fallback.

---

## 2. Self-Updater (`internal/updater/`, `internal/app/update.go`, `cmd/veratheon/update.go`)

Updating any machine is one command (`veratheon update`) or one click in the Web UI (`POST /api/host/update`), without ever killing running `tmux` sessions:

1. **Zero-rate-limit version discovery (`resolveLatestTag`):** Sends a non-redirecting `HEAD https://github.com/rafritts/veratheon/releases/latest` and parses the `Location: .../tag/vX.Y.Z` header (avoiding GitHub's 60 req/hr unauthenticated API limit; falls back to GitHub API only if needed). The Go server caches checks for `15m` (`?force=1` bypasses).
2. **Hardened HTTPS client (`newSecureClient`):** Requires TLS >= 1.2, max 6 redirects, HTTPS-only redirects pinned to `github.com`, `api.github.com`, `*.github.com`, and `*.githubusercontent.com`.
3. **Same-filesystem staging & verification (`install.go`):**
   - Creates `.veratheon-update-*` (`0700`) inside `filepath.Dir(targetBin)` so the final `os.Rename` is guaranteed atomic on the same filesystem.
   - Downloads `checksums.txt` (`1 MiB` cap), streams `veratheon_<os>_<arch>.tar.gz` (`100 MiB` cap) through an `io.MultiWriter` SHA-256 hasher, and aborts on mismatch.
   - Optional `--verify-attestation` runs `gh attestation verify <tarPath> --repo rafritts/veratheon`.
   - Extracts only exact regular files `veratheon` and optional `veratheon-tray` (`80 MiB` cap each).
   - **Pre-swap smoke test:** Executes `<stagedBin> version` (5s timeout) and verifies exit code `0` and output containing the target release tag before touching the live binary.
   - **Atomic swap:** `chmod 0755` + `os.Rename` over `veratheon` (and sibling `veratheon-tray`).
4. **Zero-downtime-to-tmux restart:**
   - **CLI:** Runs `<newBin> restart`.
   - **UI (`POST /api/host/update`, peers refused with `403`, concurrent updates refused with `409`):** Responds `200 {restarting: true}`, waits `350ms`, then restarts cleanly by service type:
     - `systemd`: `systemctl --user restart --no-block veratheon.service`
     - `launchd`: `s.Close()` + `os.Exit(0)` (respawned immediately by `KeepAlive: true`)
     - standalone: `s.Close()` + in-place `syscall.Exec(targetBin, argv, os.Environ())`
   - Running `veratheon-tray` detects its binary's changed inode/mtime (`selfFile.changed()`) and automatically self-reexecs via `syscall.Exec`.
   - Because shells live in the separate `tmux` daemon (placed in its own transient scope under systemd via `systemd-run --user --scope`), every terminal session stays alive and reconnects seamlessly.

---

## 3. Service Lifecycle, PID Safety & Desktop Tray

### Service Management (`cmd/veratheon/service.go`, `pid.go`, `scripts/install.sh`)
- **macOS (`launchd`):** `~/Library/LaunchAgents/com.veratheon.server.plist` (`RunAtLoad: true`, `KeepAlive: true`, `VERATHEON_SERVICE=launchd`, logs to `~/.veratheon/server.log`).
- **Linux (`systemd --user`):** `~/.config/systemd/user/veratheon.service` (`After=network-online.target`, `Restart=on-failure`, `RestartSec=2`, `VERATHEON_SERVICE=systemd`).
- **Lock & PID safety (`pid.go`):**
  - Exclusive non-blocking `flock` on `~/.veratheon/server.lock` prevents two instances from competing on one config directory.
  - Before signaling `server.pid`, `isVeratheonPID(pid)` verifies the process command line (`/proc/<pid>/cmdline` on Linux, `ps -p <pid> -o args=` on macOS) actually contains `"veratheon"`, preventing signals to recycled OS PIDs.
- **Clean uninstall (`veratheon uninstall`):** Stops tray & removes autostart, unlinks cloud, removes MCP registrations from all 4 agents, stops server & removes launchd/systemd units, runs `tailscale serve --https=<port> off`, removes binaries, optionally purges `~/.veratheon` (with path safety guards refusing `/`, `.`, `$HOME`), and leaves `tmux` sessions untouched.

### Separate-Module Desktop Tray (`cmd/veratheon-tray/`)
- Lives in its own `cmd/veratheon-tray/go.mod` (`fyne.io/systray v1.12.2` + `godbus/dbus/v5`) so Objective-C cgo (`-framework Cocoa` for `NSApplicationActivationPolicyAccessory` on macOS) and D-Bus never enter the pure-Go `veratheon` server binary.
- Polls `GET http://127.0.0.1:<port>/api/host/overview` every `3s` (backing off linearly up to `15s` when stopped), enforces single-instance via `flock` on `~/.veratheon/tray.lock`, renders 5 state icons (`running`, `waiting`, `unreachable`, `unreachable-waiting`, `stopped`), and sends native OS notifications (macOS `osascript` with safe `argv` passing; Linux D-Bus `org.freedesktop.Notifications.Notify`) whenever a session newly enters waiting state.

---

## 4. CI/CD & SLSA Build Provenance (`.github/workflows/release.yml`)

Cutting a release (`make release VERSION=vX.Y.Z` via `scripts/tag-release.sh`) verifies clean `main`, `HEAD == origin/main`, matching `VERSION`, runs `make check`, and pushes an annotated SemVer tag.

GitHub Actions (`.github/workflows/release.yml`, all actions pinned to full commit SHAs, top-level `permissions: {}`) executes four stages:

```mermaid
flowchart LR
    V["1. verify (ubuntu)\nTag == VERSION == package.json\nmake check + go test -race"]
    L["2. build-linux (ubuntu)\nlinux/amd64 + linux/arm64\nCGO_ENABLED=0, -trimpath"]
    M["3. build-macos (macos-15-intel)\ndarwin/arm64 + darwin/amd64\nveratheon CGO=0, tray CGO=1"]
    R["4. release (ubuntu)\nSHA-256 checksums.txt\nSLSA attest-build-provenance\n(4 tarballs + checksums + 8 bins)\ngh release create"]

    V --> L --> R
    V --> M --> R
```

Users can cryptographically verify any installed release binary against the GitHub Actions workflow that built it:
```sh
gh attestation verify ~/.local/bin/veratheon --repo rafritts/veratheon
```

---

## 5. Automated Engineering Guardrails (`make check`)

Rather than relying on code review alone to preserve architectural invariants, `make check` automatically enforces six strict gates on every local check and CI build:

| Gate | Implementation | What It Enforces |
| --- | --- | --- |
| **500-line file cap** | `scripts/check-file-size.sh 500` | Every non-test `.go` file stays `<= 500` lines, forcing clean decomposition by responsibility. |
| **No dumping-ground packages** | `test/guard/shape_test.go` | Fails if any Go package is named `util`, `utils`, `common`, `helpers`, `misc`, or `shared`. |
| **Structured errors & logging** | `test/guard/logging_test.go`, `shape_test.go` | AST-scans `internal/`: forbids `errors.New` (must use `obs.E(code, msg, cause)` with stack capture), forbids `log`/`slog`/`fmt.Print*` outside `internal/obs` and `cmd/` mains, and verifies all `obs.Code` constants live uniquely in `internal/obs/codes.go`. |
| **Terminology precision** | `test/guard/vocabulary_test.go` | AST-scans Go comments/strings and `internal/mcp` text to enforce consistent domain terms (`Grant`, `Rule`, `Convention`) and prevent ambiguous security synonyms (allowlisting only exact HTTP header names like `Content-Security-Policy`). |
| **WCAG AA theme purity** | `web/theme_test.go` | Verifies dark (`#101010`) and light (`#f5f2ec`) themes share identical CSS custom properties, meet `>= 4.5:1` WCAG AA contrast across all UI/ANSI/syntax/diff surfaces, and contain zero hardcoded colors outside `:root`. |
| **Race detector** | CI `verify` job | Runs `go test -race ./internal/... ./cmd/...` before every release build. |
