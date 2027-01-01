# Veratheon Architecture

Veratheon is a self-hosted, single-binary pure-Go **terminal multiplexer web UI** and **7-verb MCP server** backed by real `tmux 3.4+` and exposed privately over **Tailscale**, paired with an optional zero-relay control plane at `https://veratheon.com`.

This documentation explains **how the system actually works under the hood** — every process boundary, network hop, protocol, security invariant, and engineering tradeoff — grounded directly in the codebase.

---

## Documentation Map

| Guide | What You'll Learn |
| --- | --- |
| **[System Overview](README.md)** *(this page)* | Mental model, architecture diagram, tech stack, repository map, and end-to-end request traces |
| **[Terminal Engine & Embedded UI](terminal-engine.md)** | `tmux -C` control mode, atomic seeding, multi-client resize negotiation, input/IME pipeline, DOM scrollback, agent detection, attention signals, hardened file/git browser |
| **[Networking, Zero-Relay Cloud & PWA](networking-and-cloud.md)** | Tailscale Serve & MagicDNS, multi-host direct peering vs relay, RFC 8628 device-code linking, `/app/[slug]` dynamic CSP injection, Supabase Auth/OIDC/MFA/RLS, RFC 8291 Web Push, iOS/macOS PWA |
| **[7-Verb MCP Server](mcp-server.md)** | Stateless Streamable HTTP + stdio bridge, auto-registration across coding agents, all 7 verbs, human-only Grant switches, typing safety interlocks, end-to-end `ask` loop |
| **[Security Model & Operations](security-and-ops.md)** | Threat model, HTTP/WS/CORS/CSP/Tailscale caller guards, token taxonomy, atomic self-updater, SLSA attestations, `launchd`/`systemd` lifecycle, tray companion, compile-time guard tests |
| **[Design Decisions & Tradeoffs](design-decisions.md)** | Why Veratheon chose each architecture (and what it traded away), cost/scaling math, and known limitations |

---

## The 30-Second Mental Model

Veratheon splits into **two completely separate planes** so terminal data never touches a third-party server:

1. **Data Plane (100% on your machines + your Tailscale WireGuard tailnet):**
   - A single static pure-Go binary (`veratheon`) runs on each macOS/Linux host, binds **only to `127.0.0.1:8372`**, and automatically configures `tailscale serve` to expose HTTPS (`https://<host>.<tailnet>.ts.net:8372`).
   - Every terminal session is a real `tmux` session. When a browser attaches, Veratheon spawns `tmux -C` (control mode) and streams output, resize events, file diffs, and agent interactions directly over WebSocket + HTTPS.
   - Coding agents (Antigravity, Claude Code, Codex, Gemini CLI) talk to the same binary on loopback via the **Model Context Protocol (MCP)** (`veratheon mcp` stdio bridge -> `POST http://127.0.0.1:8372/mcp`).
2. **Control Plane (Optional — `https://veratheon.com` on Vercel + Supabase):**
   - Acts strictly as a **bookmark directory, auth gateway, and static PWA shell**.
   - When you open `https://veratheon.com/app/<hostname>`, Next.js verifies your session + MFA, injects that machine's Tailscale origin, a host-generated `browser_token`, and an **exact non-wildcard Content-Security-Policy** pinned to your hosts, then steps completely out of the path.
   - From that point on, your browser opens HTTPS and WSS connections **directly to your Tailscale hosts**. Zero keystrokes, zero scrollback, zero files, and zero push notifications ever transit Vercel or Supabase.

---

## High-Level System Architecture

```mermaid
flowchart LR
    subgraph Client["User Devices (Desktop / iOS PWA / Browser)"]
        UI["xterm.js v6 + 62 Vanilla ES Modules\n(served from host OR veratheon.com/app/slug)"]
        SW["Service Worker (sw.js)\nWeb Push + Offline fallback"]
    end

    subgraph Cloud["Optional Control Plane (Zero-Relay)"]
        Vercel["Next.js 16 on Vercel\nAuth UI, /app Dashboard,\n/app/[slug] Shell + Exact CSP"]
        SB["Supabase Auth + Postgres 17\nOAuth/OIDC, TOTP MFA,\nRLS Host Directory"]
        Resend["Resend SMTP\nnoreply@veratheon.com"]
        Vercel <--> SB
        SB --> Resend
    end

    subgraph HostA["User Machine A (macOS / Linux / WSL2)"]
        TS["tailscale serve\nhttps://host-a.ts.net:8372\n(WireGuard E2EE + Caller Identity)"]
        Go["veratheon (Pure-Go Binary)\n127.0.0.1:8372\nHTTP/WS · Files/Git · Push · MCP"]
        Tmux["tmux 3.4+ Server\nManaged sessions (@veratheon)"]
        Tray["veratheon-tray\n(Separate Go module)"]
        Agents["Coding Agents\n(Claude / Codex / Gemini / Antigravity)"]

        TS -->|"Loopback HTTP\n+ X-Forwarded-For\n+ Tailscale-User-Login"| Go
        Go <-->|"tmux -C pipes\n+ CLI commands"| Tmux
        Tray -->|"GET /api/host/overview\n(every 3s)"| Go
        Agents <-->|"stdio JSON-RPC\n-> veratheon mcp\n-> POST 127.0.0.1:8372/mcp"| Go
    end

    subgraph HostB["User Machine B (Peer on Same Tailnet)"]
        TSB["tailscale serve\nhttps://host-b.ts.net:8372"]
        GoB["veratheon"]
        TSB --> GoB
    end

    UI -. "1. Login + Fetch Shell HTML\n(Metadata & static assets only)" .-> Vercel
    UI ==>|"2. Direct HTTPS + WSS\n(POST /api/ws-ticket -> wss://?ticket=...)\nTerminal I/O, Files, Diffs, MCP UI"| TS
    UI ==>|"Direct multi-host HTTPS + WSS"| TSB
    Go -. "Change-only metadata heartbeat\n(name, origin, counts — never content)" .-> Vercel
    Go <-->|"Direct peer discovery,\npush forwarding, fallback relay"| TSB
    Go -. "RFC 8291 E2EE Web Push\n(direct to browser push endpoint)" .-> SW
```

---

## Core Design Principles

1. **Non-opinionated ("tmux you want to use"):** Veratheon never wraps shells in a proprietary agent workflow or locks sessions into its own process. Sessions live inside standard `tmux`; if you stop or upgrade Veratheon, your running shells, builds, and agents keep running undisturbed.
2. **BYOS / Zero-Relay Privacy:** Your terminal output, scrollback, files, git diffs, pasted images, and LLM credentials stay on your machines and your private WireGuard tailnet. Even Web Push payloads are encrypted on your host with per-host VAPID keys and sent directly to the browser's push service.
3. **Minimal Dependencies, Single Pure-Go Binary:** The core `veratheon` server (`go.mod`) has **only two direct external dependencies** (`github.com/coder/websocket` and `github.com/modelcontextprotocol/go-sdk`), compiles with `CGO_ENABLED=0`, and embeds its entire frontend via `//go:embed assets`.
4. **Defense in Depth at Every Boundary:** Loopback-only binding, Tailscale caller verification, strict Host/Origin/CORS/`Sec-Fetch-Site` enforcement, single-use origin-bound WebSocket tickets, per-host exact CSP, Postgres restrictive MFA RLS, and AST-enforced repository guard tests.
5. **Human-in-the-Loop Agent Control:** Coding agents can inspect sessions, show files/diffs, and ask tap-choice questions, but **cannot type into terminals** unless the human explicitly flips the host-wide **Grant** switch in Settings — and agents have no API to grant themselves access.

---

## Tech Stack at a Glance

| Layer | Technology | Key Details |
| --- | --- | --- |
| **Host Server & CLI** | Go `1.27.5` (`CGO_ENABLED=0`) | Only 2 direct deps: `coder/websocket v1.8.17`, `modelcontextprotocol/go-sdk v1.9.1` |
| **Terminal Backend** | System `tmux 3.4+` | Control mode (`tmux -C`), session tagging (`@veratheon`), optional `>=3.5`/`>=3.8` feature detection |
| **Embedded Web UI** | Vanilla ES Modules (62 files) + CSS | xterm.js `v6.0` (+ Fit, WebGL, WebLinks, Unicode11), Highlight.js `v11.12.0` (48 lazy grammars), 8 bundled monospace fonts, zero JS framework |
| **Desktop Tray** | Separate Go module (`cmd/veratheon-tray`) | `fyne.io/systray v1.12.2` + `godbus/dbus v5`; isolated so cgo/Cocoa never contaminates the pure-Go server |
| **Networking** | Tailscale (`tailscale serve` + MagicDNS) | WireGuard E2EE, automatic TLS certs, owner-identity headers, WSL2 mirrored-networking port avoidance (`8373` -> `:8372`) |
| **Cloud Control Plane** | Next.js `16.5.3` + React `19.3.1` + Tailwind `v4` | Hosted on Vercel; `esbuild` bundles embedded UI into content-hashed immutable assets (`make sync-cloud`) |
| **Auth & Directory DB** | Supabase Auth + Postgres `17` + Resend SMTP | GitHub OAuth, own-domain Google OIDC, 12-char password min, TOTP MFA (`aal2`) + recovery codes, restrictive RLS |
| **Release & Supply Chain** | GitHub Actions + SLSA Provenance | Cross-compiled `darwin`/`linux` × `amd64`/`arm64`, SHA-256 `checksums.txt`, `actions/attest-build-provenance` |

---

## Repository Directory Map

```text
veratheon/
├── cmd/
│   ├── veratheon/          # CLI entrypoint (serve, start, stop, status, link, mcp, tray, update, uninstall)
│   └── veratheon-tray/     # Separate Go module for macOS menu bar / Linux tray icon
├── internal/
│   ├── app/                # HTTP/WS server, routing, security guards, ws_ticket, tailnet, cloud sync, push, updater API
│   ├── mux/
│   │   ├── tmux/           # tmux binary discovery, command runner, %output/octal parser, systemd-run scope
│   │   ├── control/        # tmux -C attachment, atomic seeding, SizeCoordinator, input dispatch
│   │   ├── input/          # Escape-sequence & UTF-8 boundary chunking (send-keys -H / -l)
│   │   ├── tty/            # stty -a parser (canonical/echo/password-prompt detection)
│   │   ├── sessions/       # @veratheon session CRUD, parallel list cache, history pagination
│   │   ├── agents/         # Process-tree BFS detector for 10 coding agents
│   │   ├── attention/      # Background tmux -C watcher scanning Bell, OSC 9/99/777, agent idle
│   │   ├── preview/        # 2-line session preview extractor (with Claude Code UI parser)
│   │   ├── agenthub/       # Browser device registry, WS RPC, ask queue, line cleanliness, Grant persistence
│   │   ├── files/          # File browser/editor, optimistic locking, paste images, hardened git diffs
│   │   ├── hostcfg/        # ~/.veratheon atomic JSON persistence, bundled/custom fonts, SVG sprite
│   │   ├── peers/          # Tailscale preflight, peer discovery/probing, Host allowlist, /peer relay
│   │   └── push/           # VAPID JWT, RFC 8291 aes128gcm encryption, SSRF-blocking dialer, forwarding
│   ├── mcp/unified/        # 7-verb MCP server (Streamable HTTP + stdio bridge)
│   ├── updater/            # GitHub Releases check, SHA-256 + optional SLSA verify, smoke test, atomic swap
│   └── obs/                # Structured error codes (obs.E) with stack traces and content-free logging
├── web/
│   ├── embed.go            # //go:embed assets
│   ├── theme_test.go       # Automated WCAG AA (>= 4.5:1) contrast & color-purity verifier
│   └── assets/             # 62 vanilla JS modules, style.css, vendored xterm/hljs, 8 fonts, SVG icons
├── cloud/
│   ├── web/                # Next.js 16 control plane, PWA manifest + sw.js, /app/[slug] shell renderer
│   └── supabase/           # Postgres 17 migrations, RLS policies, SECURITY DEFINER RPCs, Auth config
├── test/guard/             # AST guard tests (vocabulary, logging, obs.E, no dumping-ground packages)
├── scripts/                # sync-cloud-mux.mjs, check-file-size.sh (500-line gate), install.sh, tag-release.sh
└── .github/workflows/      # release.yml (verify -> cross-build -> SHA-256 + SLSA attest -> GitHub Release)
```

---

## Two End-to-End Walkthroughs

### Trace 1: Opening a Remote Terminal via `https://veratheon.com/app/mac-mini`

1. **Auth & MFA Gate (`cloud/web/proxy.ts`, `cloud/web/app/app/[slug]/route.ts`):**
   - Next.js `proxy.ts` refreshes the Supabase `sb-*` cookie session.
   - `GET /app/mac-mini` verifies `supabase.auth.getUser()`, checks TOTP `aal2` if MFA is enrolled, and queries Postgres via `service_role` to fetch all of the user's linked hosts (including `browser_token`, which is column-revoked from client roles).
2. **Exact-Host Shell Injection (`app/app/[slug]/route.ts`):**
   - Builds a strict per-request CSP whose `connect-src` lists **only** the exact `https://` and `wss://` origins of that user's linked Tailscale hosts (no wildcards, no `'unsafe-inline'` scripts).
   - Injects `<meta name="veratheon-cloud-hosts">` into the pre-synced static shell (`MUX_SHELL_HTML`) and returns it with `Cache-Control: no-store, private`.
3. **Browser Boots & Drops Vercel (`web/assets/public/hosts.js`):**
   - `initHosts()` reads `<meta name="veratheon-cloud-hosts">` into memory and **immediately removes the `<meta>` tag from the DOM**.
   - Browser sends `POST https://mac-mini.tailnet.ts.net:8372/api/ws-ticket` with `X-Veratheon-Token: vth_brw_...` and `credentials: 'omit'`.
4. **Tailscale & Go Auth Checks (`internal/app/{http,tailnet,cloud,ws_ticket}.go`):**
   - `tailscale serve` terminates WireGuard TLS and forwards to `127.0.0.1:8372` with `X-Forwarded-For` and `Tailscale-User-Login`.
   - Go verifies: `Host` matches this machine's Tailscale DNS name -> caller IP & login match the machine's own untagged Tailscale user -> `Origin` matches linked `cloud.json` URL -> `X-Veratheon-Token` constant-time matches `cloud.json`'s `browserToken`.
   - Mints a 32-byte **single-use, origin-bound 30-second WebSocket ticket**.
5. **WebSocket Attach & Atomic Seed (`internal/app/ws.go`, `internal/mux/control/`):**
   - Browser upgrades `wss://mac-mini.tailnet.ts.net:8372/ws?s=$1&ticket=...` (never exposing the long-lived bearer token in a URL).
   - Go consumes and deletes the ticket atomically, enforces the `wsMaxClients = 64` cap, spawns `tmux -C attach-session -f pause-after=3 -t $1`, runs a 5-command atomic snapshot (`display-message` + scrollback + normal/alt screen + pending escape bytes), wraps it in synchronized output (`ESC [?2026h ... ESC [?2026l`), and streams live `%output` frames coalesced at `6 ms / 16 KiB`.

### Trace 2: Typing a Keystroke and Seeing Output

1. User types in xterm.js (raw mode) or the cursor-positioned `#inline-input` textarea (mobile/autocorrect mode, which diffs edits into cursor/backspace sequences via `inline.js`).
2. Browser sends `{"t":"in","d":"ls\r"}` over WebSocket.
3. `control.Attachment.HandleMessage` notifies `attention` & `agenthub` (marking line state `"owner"` so no agent draft can collide), claims window-size ownership (`SizeCoordinator`), exits tmux copy-mode if active, and dispatches through `input.PlanText` -> `tmux send-keys -l -- 'ls'` + `send-keys -H 0d`.
4. `tmux` writes to the shell PTY, the shell writes stdout, `tmux -C` emits `%output %0 <octal-escaped-bytes>`.
5. Go octal-unescapes, filters unsupported `ESC k` screen titles, coalesces up to `6 ms / 16 KiB`, sends a binary WebSocket frame, and xterm.js renders via WebGL (with automatic DOM fallback).
