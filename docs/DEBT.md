# Technical Debt

> **Scope:** Intentional tradeoffs, deferred architectural work, and leftover abstractions we know we will need to change or clean up later.

---

## Intentional / Deferred Decisions

- **Container deployment (`Dockerfile`)** — Intentionally deferred for now. When we revisit containerized Veratheon, we will need to bump Go (`1.27+`), source `tmux 3.4+`, decide how Tailscale or reverse-proxy mode works in containers, add an explicit bind-address option (currently hardcoded `127.0.0.1`), and pass build `-ldflags`.
- **Stateless Streamable HTTP MCP (`Stateless: true`)** — Chosen for simplicity on `POST /mcp`, which means direct HTTP clients (unlike `veratheon mcp` stdio) lose `clientInfo.name` after `initialize`. Revisit if direct HTTP MCP clients become primary.
- **Per-isolate in-memory rate limiting on Veratheon Cloud** — Lightweight `Map` in `cloud/web/lib/validate.ts` was chosen to avoid external KV/Redis infra early on. Needs migration to Postgres or Upstash KV before scaling or hardening MFA recovery against distributed brute force (see `SECURITY.md` SEC-005).
- **Cloud static mux shell sync (`scripts/sync-cloud-mux.mjs`)** — Copying `web/assets/` into `cloud/web/public/mux` + `lib/mux-template.ts` keeps local Go zero-dependency and Vercel deploys simple, but relies on regex rewriting (`sync-cloud-mux.mjs:114` only matches double-quoted `svg|png|ico|js|css`) and manual `make sync-cloud`. Needs a CI drift check and cleaner asset manifest rewriting.
- **Process-global `toldColours` map in `internal/mux/control/control.go:111`** — Keyed only by tmux pane ID (`%N`), ignoring tmux socket if multiple sockets are ever used in one process.

## Leftover Multi-Agent / Fly.io / Supabase Cloud-Workspace Debt

Code remaining from the pre-Tyrant hosted/multi-agent workspace architecture that should be deleted or refactored once confirmed unneeded:

- **`internal/checkout/` multi-machine Fly.io replay/drain machinery** — `Elsewhere` interface, `Hooks.NoCopies`, `Hooks.Missing`, `Drain()`, `Active()`, and `obs.WorkspaceElsewhere` (`manager.go:82-104, 229, 286`, `queue.go:240-260`) are unused in local single-process mode.
- **Dead workspace/org settings fields** — `SettingVisibility`, `VisibilityPrivate`, `VisibilityPublic`, `Public()`, `SettingDemoExtended` (`internal/store/settings.go:81-116`) and `OrganizationID`/`OrganizationSlug`/`OrganizationName`/`OrganizationView` (`internal/store/workspace_settings.go:24-26`, `internal/mcp/library/workspace_read.go:29-34`).
- **Unused helper functions & types** — `answer.Titled` (`internal/mcp/answer/titled.go`), `obs.StdLogger` (`internal/obs/stdlog.go`), `retention.copyOf` (`internal/retention/list.go:67-74`), `guide.Instructions()` / `internal/guide/instructions.md`, `control.Attachment.exitReason`, `agents.Agent.Scale`, and the ignored middle `bool` return value on `unified.coreHandler` (`internal/mcp/unified/server.go:249, 272`).
- **Legacy PAT credential scrubbers** — `vth_pat_` scrubber and `"pat"` key skip in `internal/mcp/server/call.go:50-58` and `internal/workspace/replay.go:67` (current tokens use `vth_host_`/`vth_brw_` or `agent.json`).
- **Raw `fmt.Errorf` in `internal/app/server.go:137, 283`** — Bypasses `obs.E` (not caught by `test/guard/logging_test.go`, which only flags `errors.New`).
- **Redundant `os.Chmod` after `hostcfg.WriteJSON`** — `internal/app/cloud.go:69` and `internal/mcp/unified/feedback.go:361` (`WriteJSON` already sets `0o600` before rename).
