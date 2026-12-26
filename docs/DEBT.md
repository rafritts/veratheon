# Technical Debt

> **Scope:** Intentional tradeoffs, deferred architectural work, and leftover abstractions we know we will need to change or clean up later.

---

## Intentional / Deferred Decisions

- **Stateless Streamable HTTP MCP (`Stateless: true`)** — Chosen for simplicity on `POST /mcp`, which means direct HTTP clients (unlike `veratheon mcp` stdio) lose `clientInfo.name` after `initialize`. Revisit if direct HTTP MCP clients become primary.
- **Per-isolate in-memory rate limiting on Veratheon Cloud** — Lightweight bounded `Map` in `cloud/web/lib/validate.ts` was chosen to avoid external KV/Redis infra early on. Needs migration to Postgres or Upstash KV before scaling or hardening MFA recovery against distributed brute force (see `SECURITY.md` SEC-005).
- **Cloud static mux shell sync (`scripts/sync-cloud-mux.mjs`)** — Copying `web/assets/` into `cloud/web/public/mux` + `lib/mux-template.ts` keeps local Go zero-dependency and Vercel deploys simple, but relies on regex rewriting (`sync-cloud-mux.mjs:114` only matches double-quoted `svg|png|ico|js|css`) and manual `make sync-cloud`. Needs a CI drift check and cleaner asset manifest rewriting.
- **Process-global `toldColours` map in `internal/mux/control/control.go`** — Keyed only by tmux pane ID (`%N`), ignoring tmux socket if multiple sockets are ever used in one process.

## Refactoring Backlog

- **Frontend monoliths** — `web/assets/public/app.js` (~2.4k LOC), `web/assets/public/files.js` (~1.3k LOC), and `web/assets/public/style.css` (~3.0k LOC) should be split by responsibility when next touched.
- **Duplicated cloud device-code client** — `cmd/veratheon/cloud.go` and `internal/app/cloud.go` share device-code polling logic that can be unified into one helper.
- **Duplicated Next.js auth/MFA redirect ladder** — Repeated across `/app`, `/app/[slug]`, `/app/security`, `/link`, `/auth`, `/auth/mfa`, and `/auth/mfa/setup`; extract a single `requireAuthedUser()` helper.
- **Files near the 500-line Go gate** — `internal/mcp/unified/feedback.go`, `internal/mcp/unified/status.go`, `internal/mux/push/push.go`, `internal/app/server.go`, and `internal/mux/control/control.go`.
- **Minor Go cleanups** — Unused `control.Attachment.exitReason`, `agents.Agent.Scale`, ignored middle `bool` return value on `unified.coreHandler` (`internal/mcp/unified/server.go`), raw `fmt.Errorf` in `internal/app/server.go`, and `hostcfg.WriteJSON` (`fsync`) called under mutexes in `agenthub`, `hostcfg`, `peers`, and `push`.
