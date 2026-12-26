# Gaps

> **Scope:** Functionality that should exist, but doesn't.

---

## Packaging, CI & Operations

- **CI/CD pipelines (`.github/workflows/`)** — No automated checks on push/PR for `make check`, `go test -race`, `make sync-cloud` drift, or `cloud/web` typecheck/build.
- **`Makefile` verification gaps** — `make check` does not run `-race`, does not verify `cloud/web/public/mux` & `mux-template.ts` sync drift against `web/assets/`, and `make build` unconditionally builds `veratheon-tray` even on headless Linux servers (no `build-server` target).
- **`scripts/install.sh` gaps** — Does not check `tmux -V >= 3.4`; skips `make build` if only `bin/veratheon` exists (then fails copying `bin/vthlog`); Linux systemd unit lacks `StandardOutput`/`StandardError` redirection to `~/.veratheon/server.log` (breaking `veratheon logs`) and never runs `systemctl --user enable`; macOS plist write is non-atomic and doesn't reload an already-loaded agent on upgrade.
- **Structured observability (`internal/obs` + `vthlog`) unwired** — `obs.Init` and `obs.Begin` are never called in `cmd/veratheon` or `internal/app`; workspace packages emit raw JSON to stdout while `make logs` (`vthlog errors`) looks for nonexistent `var/log/app.jsonl`.
- **`Dockerfile` overhaul — *(Deferred)*** — Currently uses `golang:1.24` (needs `1.27.4`), `debian:bookworm-slim` (`tmux 3.3a`, needs `3.4+`), lacks Tailscale, omits `-ldflags`, and `ListenAndServe` hardcodes `127.0.0.1` (unreachable via `EXPOSE 8372`). Holding off until we decide container deployment architecture.

## Local Workspace Engine & MCP

- **Orphan blob / expired upload / export sweeper** — Unused uploads (`upload-*`) and exports (`export-*`, up to 512 MB each) accumulate in `~/.veratheon/blobs/` forever despite docs/answers promising 7-day cleanup (`store.DocBlobHashes` is unwired).
- **Local workspace lifecycle hooks unwired in `localws.Open`** — Missing SQLite file size cap (`workspace.Config.Limit`), routine hourly/daily backups (`checkout.Hooks.CopiesDue`), idle cache eviction (`host.Cache.Run`), and 30-day workspace deletion grace reaper.
- **Workspace CLI & MCP management gaps** — `veratheon workspace` CLI only has `init`, `list`, `attach`, `export`; missing `delete`/`remove`, `rename`, `import`, and `info`/`stats`. MCP has no dynamic workspace list/switch verb, and an unknown `VERATHEON_WORKSPACE` slug fails silently as `workspace: none` with no hint.
- **Core verb `op=help about=<op>`** — Advertised in `unified/guide.go:24` for every verb, but only implemented on workspace verbs (missing on all 7 core verbs).
- **Direct Streamable HTTP client identity** — `POST /mcp` runs `Stateless: true`, so `clientInfo.name` from `initialize` is forgotten on subsequent calls (degrading `whoLabel` to `"An agent"`, unlike `veratheon mcp` stdio).

## Veratheon Cloud & Web

- **Missing account & host management flows** — No "Forgot password?" / password reset flow in `AuthForm.tsx`; no account deletion flow (UI or API); no host token management / key rotation / per-token revocation UI; no billing/plan scaffolding yet.
- **`public.user_preferences` unused** — Table and RLS exist in Supabase and are documented, but zero code in `cloud/web/` reads or writes preferences.
- **Missing Next.js App Router standard routes & metadata** — Missing `error.tsx`, `global-error.tsx`, `loading.tsx`, `not-found.tsx`, `robots.ts`, `sitemap.ts`, OpenGraph/Twitter metadata in `layout.tsx`, and `public/favicon.ico`.
- **`/app/[slug]` feature parity with local serving** — Missing `<meta name="veratheon-build">` update prompt (so deployed `/mux/` updates never prompt reload); auth/MFA redirects drop query params (`?panel=server`, `?s=...`); owner custom fonts (`~/.veratheon/fonts/`) unsupported on `/app/[slug]`.

## Automated Test Coverage

- **`cloud/web/` has zero tests** — No unit/integration tests for MFA enroll/verify/recover, `validate.ts`, `DocMarkdown.tsx`, API routes, or Supabase RLS.
- **`cmd/veratheon/` has zero tests** — No tests for CLI dispatch, `start`/`stop`/`status`/`logs`, `login`/`logout`, `workspace`, or `tray`.
- **`web/assets/public/` JS has zero automated tests** — No unit tests for `markdown.js`, `history.js`, `app.js` reconnect/input, `hosts.js`, or browser touch behavior.
- **Thin Go unit test coverage in core packages** — `internal/mux/*` (`preview`, `tty`, `agents`, `attention`, `hostcfg`, `sessions`, `input`, `files`, `tmux`, `agenthub`, `control`, `push`, `peers`), `internal/app` (WS, relay, push, cloud heartbeat, `ListenAndServe`/`Close`), `internal/mcp/unified` (`show`, `notify`, `device`, `ask`, `terminal`, `DefaultOp`, signed URLs, `stdio`), `internal/localws` (only 1 test), and `cmd/veratheon-tray` (`overview`, `login`, `actions`, `platform_unix`).
