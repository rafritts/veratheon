# Gaps

> **Scope:** Functionality that should exist, but doesn't.

---

## Packaging, CI & Operations

- **CI/CD pipelines (`.github/workflows/`)** — No automated checks on push/PR for `make check`, `go test -race`, `make sync-cloud` drift, or `cloud/web` typecheck/build.
- **`Makefile` verification gaps** — `make check` does not run `-race`, verify `cloud/web/public/mux` & `mux-template.ts` sync drift against `web/assets/`, or type-check `cloud/web/`.
- **`scripts/install.sh` gaps** — Does not check `tmux -V >= 3.4`; macOS plist write is non-atomic and doesn't reload an already-loaded agent on upgrade.

## Multiplexer MCP

- **Core verb `op=help about=<op>`** — Advertised in `unified/guide.go` for every verb, but needs per-operation help detail across all 7 core verbs.
- **Direct Streamable HTTP client identity** — `POST /mcp` runs `Stateless: true`, so `clientInfo.name` from `initialize` is forgotten on subsequent calls (degrading `whoLabel` to `"An agent"`, unlike `veratheon mcp` stdio).

## Veratheon Cloud & Web

- **Missing account & host management flows** — No "Forgot password?" / password reset flow in `AuthForm.tsx`; no account deletion flow (UI or API); no host token management / key rotation / per-token revocation UI; no billing/plan scaffolding yet.
- **Missing Next.js App Router standard routes & metadata** — Missing `error.tsx`, `global-error.tsx`, `loading.tsx`, `not-found.tsx`, `robots.ts`, `sitemap.ts`, OpenGraph/Twitter metadata in `layout.tsx`, and `public/favicon.ico`.
- **`/app/[slug]` feature parity with local serving** — Missing `<meta name="veratheon-build">` update prompt (so deployed `/mux/` updates never prompt reload); owner custom fonts (`~/.veratheon/fonts/`) unsupported on `/app/[slug]`.

## Automated Test Coverage

- **`cloud/web/` has zero tests** — No unit/integration tests for MFA enroll/verify/recover, `validate.ts`, `DocMarkdown.tsx`, API routes, or Supabase RLS.
- **`cmd/veratheon/` has zero tests** — No tests for CLI dispatch, `start`/`stop`/`status`/`logs`, `link`/`unlink`, or `tray`.
- **`web/assets/public/` JS has zero automated tests** — No unit tests for `markdown.js`, `history.js`, `app.js` reconnect/input, `hosts.js`, `inline.js`, `listmodel.js`, or browser touch behavior.
- **Thin Go unit test coverage in core packages** — `internal/mux/*` (`preview`, `tty`, `agents`, `attention`, `hostcfg`, `sessions`, `input`, `files`, `tmux`, `agenthub`, `control`, `push`, `peers`), `internal/app` (WS, relay, push, cloud heartbeat, `ListenAndServe`/`Close`), `internal/mcp/unified` (`show`, `notify`, `device`, `ask`, `terminal`, `DefaultOp`, `stdio`), and `cmd/veratheon-tray` (`overview`, `login`, `actions`, `platform_unix`).
