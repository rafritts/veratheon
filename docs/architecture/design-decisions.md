# Architectural Decisions & Tradeoffs

Every architecture is a set of deliberate tradeoffs. This page documents the major engineering decisions in Veratheon — **why** each choice was made, **what alternatives were rejected**, **what it costs**, and **what we would evolve at larger scale**.

---

## ADR-01: Real `tmux -C` Control Mode vs. Building a Custom PTY Multiplexer

- **Choice:** Back every session with real `tmux 3.4+` driven via control mode (`tmux -C`).
- **Alternatives rejected:**
  1. *Custom Go PTY manager:* Reinvents detach/reattach, scrollback, copy-mode, window/pane state, and locks users out of native CLI `tmux attach`. Also means restarting Veratheon kills every running terminal.
  2. *Attaching a PTY to `tmux attach`:* Treats the terminal as an opaque byte stream — no structured pane/window events, no `%pause` backpressure, no atomic screen snapshot, and fragile resize behavior.
- **What it buys us:**
  - Sessions survive Veratheon upgrades, restarts, and crashes completely untouched.
  - Users can seamlessly switch between native terminal `tmux attach` and the Veratheon mobile/web PWA on the exact same session.
  - Atomic 5-command screen seeding (`ESC [?2026h ... ESC [?2026l`), deterministic `%layout-change` events, and built-in `pause-after=3` backpressure with zero Go-side ring buffers.
- **What it costs:**
  - Requires `tmux 3.4+` installed on the host (macOS/Linux/WSL2; no native Windows cmd/PowerShell without WSL2).
  - Requires careful protocol handling: octal unescaping, `ESC k` title filtering, `systemd-run --user --scope` on Linux so `systemd` doesn't kill tmux on restart, and working around `capture-pane -J` (joined wrapped lines on initial seed) vs physical rows on lazy scrollback pagination.

---

## ADR-02: Zero-Relay Tailscale Direct Connections vs. Cloud WebSocket Proxy

- **Choice:** Keep `veratheon.com` strictly a lightweight machine directory + static shell; require Tailscale so browsers talk **directly** to each machine over WireGuard HTTPS/WSS.
- **Alternatives rejected:**
  1. *Hosted WebSocket relay (like ngrok / cloud bastion):* High egress bandwidth bills, added round-trip latency, single central failure domain, and the SaaS operator becomes a man-in-the-middle with visibility into every user's shell output, files, and credentials.
  2. *Self-managed port forwarding + Let's Encrypt ACME:* Terrible UX, home NAT/CGNAT failures, exposed public attack surface, and certificate renewal headaches.
- **What it buys us:**
  - **Privacy by architecture:** Terminal I/O, files, git diffs, pasted images, and Web Push payloads never transit Vercel or Supabase.
  - **Dramatically lower operating cost & scale:** Control-plane traffic is only auth logins, static shell loads, and change-only metadata heartbeats — not continuous WebSocket streams. At **10,000 active users**, steady-state usage stays comfortably within Vercel Pro ($20/mo) + Supabase Pro ($25/mo) tiers rather than requiring a fleet of stateful WebSocket relay servers.
  - **Automatic WireGuard encryption, NAT traversal, TLS certs, and caller identity (`Tailscale-User-Login`)** for free.
- **What it costs:**
  - Users must install and run Tailscale with MagicDNS + HTTPS enabled on both the host and client device.
  - Requires handling Chromium Private Network Access (`Access-Control-Allow-Private-Network: true`), exact per-host CSP injection on `/app/[slug]`, and WSL2 mirrored-networking port offsets (`8373` -> `:8372`).

---

## ADR-03: Single Pure-Go Binary (`CGO_ENABLED=0`) + Vanilla ES Modules vs. Electron / React

- **Choice:** Ship `veratheon` as one static pure-Go binary with only 2 direct dependencies (`coder/websocket`, `modelcontextprotocol/go-sdk`), embedding 62 vanilla ES modules + xterm.js via `//go:embed`. Isolate the desktop tray into a separate Go module (`cmd/veratheon-tray`).
- **Alternatives rejected:**
  1. *Node.js / TypeScript backend:* Heavy runtime install, native `node-pty` rebuild failures across OS/arch updates, large `node_modules` supply-chain surface.
  2. *React/SPA for the embedded multiplexer UI:* Adds a JS build step to every local Go build, increases bundle weight on mobile Safari, and fights xterm.js's imperative canvas/DOM lifecycle.
  3. *Native Swift/Electron desktop & mobile apps first:* Months of platform-specific code before validating ergonomics across iOS, macOS, Windows, and Linux.
- **What it buys us:**
  - One-command install (`curl | sh`) and atomic self-update (`veratheon update`) with ~zero runtime dependencies, cross-compiled in CI with SLSA provenance.
  - Works identically on iOS, Android, macOS, Windows, and Linux via PWA (`manifest.webmanifest`) using a single shared frontend codebase synced to Vercel via `make sync-cloud`.
  - Keeping `cmd/veratheon-tray` in a separate `go.mod` preserves `CGO_ENABLED=0` for the server binary while still allowing Cocoa (`NSApplicationActivationPolicyAccessory`) on macOS.
- **What it costs:**
  - Some large vanilla JS files (`app.js`, `files.js`, `style.css`) require discipline to keep modular as features grow.
  - Cloud sync (`scripts/sync-cloud-mux.mjs`) must be run (`make sync-cloud`) whenever `web/assets/` changes.

---

## ADR-04: 7 Coarse MCP Verbs vs. 40+ Granular Tools

- **Choice:** Expose exactly 7 orthogonal verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`), each parameterized by `op`, with inline `op=help` and automatic post-mutation ground-truth status blocks.
- **Alternatives rejected:** Exposing one MCP tool per action (`list_sessions`, `create_session`, `rename_session`, `send_keys`, `read_pane`, `open_file`, `open_diff`, `send_toast`, `ask_choice`, `ask_confirm`, ...).
- **What it buys us:**
  - Tiny tool-schema footprint in the LLM's system prompt (saves thousands of tokens on every turn across Claude Code, Codex, Gemini CLI, and Antigravity).
  - Consistent safety semantics: one unified Grant refusal (`obs.NoWriteGrant`), one `withFreshStatus` truth block after every mutation, and self-teaching `op=help` + `veratheon://guide`.
- **What it costs:**
  - Tool schemas have broader optional parameter sets per verb, relying on clear `op` enums and handler-level validation.

---

## ADR-05: Stateless Streamable HTTP (`POST /mcp`) + `veratheon mcp` Stdio Bridge

- **Choice:** Run MCP over stateless Streamable HTTP on loopback `127.0.0.1:8372/mcp` and bridge stdio agents through `veratheon mcp`.
- **What it buys us:**
  - `veratheon mcp` re-reads `~/.veratheon/agent.json` on every request, so **restarting or upgrading `veratheon` never disconnects running coding agents**.
  - Multiple coding agents (in different terminals or IDEs) simultaneously share one live `agenthub` state (device views, ask queue, Grants, attention flags) without multi-process lock contention.
- **What it costs:**
  - Stateless HTTP means direct HTTP clients (outside the stdio bridge, which caches `clientInfo.name` in `X-Veratheon-Client`) don't retain `initialize` metadata across calls.
  - The current stdio bridge processes stdin lines synchronously (tracked in `docs/BUGS.md` as BUG-011: concurrent calls can queue behind a long-poll `ask op=answer`).

---

## ADR-06: Own-Domain Google OIDC vs. Supabase Hosted OAuth Callback

- **Choice:** Implement Google OIDC directly at `https://veratheon.com/auth/google` + `/auth/google/callback` (PKCE `S256` + hashed `nonce` + HttpOnly `state` cookie) and sign into Supabase via `signInWithIdToken`.
- **Why:** Using Supabase's default Google OAuth flow redirects users through `https://<project-ref>.supabase.co/auth/v1/callback`, displaying an unfamiliar `<random-id>.supabase.co` domain on Google's consent screen unless paying extra for a Supabase Custom Domain add-on.
- **What it buys us:** Users see **`veratheon.com`** cleanly on Google's OAuth consent screen at zero extra monthly cost, while still getting Supabase Auth's JWT/refresh/MFA/RLS ecosystem.
- **What it costs:** ~130 lines of carefully audited OIDC state/PKCE/nonce cookie handling in Next.js (`app/auth/google/`).

---

## ADR-07: Single-Use Origin-Bound WS Tickets (`POST /api/ws-ticket`)

- **Choice:** Before opening a cross-origin WebSocket from `veratheon.com`, the browser exchanges its `X-Veratheon-Token` header at `POST /api/ws-ticket` for a 32-byte single-use, origin-bound 30-second ticket (`wss://.../ws?ticket=...`).
- **Why:** The browser WebSocket API cannot set custom `Authorization` or `X-Veratheon-Token` headers during the HTTP Upgrade handshake. Putting long-lived `vth_brw_*` bearer tokens in `?token=` leaks them into browser DevTools HAR exports, diagnostics, and proxy logs.
- **What it buys us:** Even if a WS URL leaks 1 millisecond later, the ticket is already atomically deleted on first use (and expires in 30s, pinned to the minting `Origin`).

---

## ADR-08: Zero-Knowledge Web Push with Peer Forwarding

- **Choice:** Every Go host generates its own VAPID keys and encrypts/delivers RFC 8291 (`aes128gcm`) push notifications directly; in multi-host setups, secondary hosts forward notification envelopes over Tailscale to the gateway host (`POST /api/push/peer`).
- **Why:** Browsers allow only one `PushSubscription` (one VAPID public key) per origin. Without forwarding, either Veratheon Cloud would have to hold a central VAPID key and see all notification text, or only one host could push to the PWA.
- **What it buys us:** Multi-host push notifications on a single `veratheon.com` PWA with **zero** cloud visibility into notification contents or push endpoints.

---

## ADR-09: Known Limitations & What Evolves Next

Being candid about current tradeoffs and bottlenecks is essential for operating (and discussing) any real production system:

1. **In-memory serverless rate limiter (`cloud/web/lib/validate.ts`):** Currently a namespace-isolated in-memory sliding-window `Map` per Vercel isolate. Works well with zero extra infra today (paired with Vercel WAF), but resets on cold starts/horizontal scale. **Next step at scale:** back `/api/mfa/recover` and `/api/device/*` limits with a durable Postgres RPC or Upstash Redis.
2. **Synchronous stdio bridge loop (`internal/mcp/unified/stdio.go`):** A long-polling `ask op=answer` blocks concurrent JSON-RPC lines (like `notifications/cancelled` or parallel tool calls) on that bridge instance. **Next step:** dispatch requests concurrently on goroutines with a mutex-guarded stdout writer and cancel-map keyed by JSON-RPC `id`.
3. **Scrollback offset drift (`internal/mux/sessions/history.go`):** Initial seed uses `capture-pane -J` (joined wrapped lines) while upward pagination fetches physical rows by relative offset against live `#{history_size}`, which can drift slightly if heavy output arrives while paging up.
4. **Static/dynamic sync discipline:** `web/assets/` -> `cloud/web/public/mux` sync currently relies on running `make sync-cloud`. Adding a CI drift check guarantees cloud bundles never fall behind embedded assets.
5. **Frontend modularization:** `app.js`, `files.js`, and `style.css` have grown organically and are candidates for further splitting by responsibility while keeping zero-framework simplicity.
