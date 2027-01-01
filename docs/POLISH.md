# Polish

> **Scope:** Functionality that exists and works, but could be better (UX, ergonomics, performance, accessibility, docs accuracy).

---

## CLI & Tray UX

- **`--help` exits non-zero across CLIs** — `veratheon <cmd> --help` (`cmd/veratheon/main.go`) prints `flag: help requested` and exits `1`; `veratheon-tray` exits `2`. Should exit `0` cleanly.
- **Stray positional args silently ignored** — `serve`, `start`, `stop`, `restart`, `status`, `logs`, `link`, `unlink`, `mcp`, and `tray on/off/status` ignore unexpected positional args instead of warning/erroring.
- **CLI help completeness** — `printUsage()` omits `--config-dir`, `--peer-port`, `--tmux-socket`, `--tag`, `--url`, and `--no-browser`.

## Embedded Web UI & Mobile UX

- **Double-seed flicker on initial terminal attach** — `control/control.go` runs `imposeSize()` asynchronously while calling `a.seed()` immediately, seeding at the old size and re-seeding ~300ms later on `%layout-change`.
- **Accessibility polish** — `web/assets/public/index.html` sets `maximum-scale=1, user-scalable=no` (blocks pinch-to-zoom); global `pointerdown`/`mousedown` `e.preventDefault()` on `<button>` in `app.js` keeps the mobile keyboard open when tapping sheet buttons.
- **Frontend performance** — Unbundled JS module waterfall on direct host serving with `Cache-Control: no-cache`; synchronous `placeInline()` layout reads on every `term.onRender`; background `setInterval` timers running in hidden tabs (`agent.js`, `device-sync.js`, `draft-sheet.js`); `files.js` recreating observers on Changes redraw.

## Veratheon Cloud UX & Performance

- **Local Supabase dev redirect** — `cloud/supabase/supabase/config.toml` keeps production-only redirect URLs; add a local dev override if running `supabase start` locally.

## Backend Reliability & Performance

- **HTTP keep-alive reuse & response caching** — Drain remaining response bodies before `Close()` in `internal/app/cloud.go`, `cmd/veratheon/cloud.go`, `cmd/veratheon/service.go`, and `internal/mux/peers/probe.go`; handle weak/multi-value ETags in `internal/app/static.go`; avoid blocking `GET /` for up to 6s in `WhenVouched`.
- **Redundant subprocesses & uncancelled fan-out** — Deduplicate initial `readStatus()` bursts on `%subscription-changed` (`control/input.go`); coalesce concurrent `sessions.Store.List` misses and clone the returned slice (`sessions/list.go`); pass `ctx` into `peers.HostNames.Check` and bound/cancel `peers.Manager.refreshNow` goroutines; serialize `files.Images.Prune()`; make `peers.ReachTracker.ServedAt` deterministic over maps and strip `:443`/trailing dots cleanly.
- **UTF-8 safe truncation** — Avoid byte-offset slicing (`[:N]`) that can split multi-byte runes in `agenthub/hub.go`, `peers/probe.go`, `tmux/tmux.go`, and `files/git.go`.
- **Feedback verb ergonomics** — Make duplicate detection symmetric / Jaccard-based (`internal/mcp/unified/feedback.go`) and track/retry or surface async delivery failures instead of dropping errors silently.
- **MCP error formatting** — Avoid doubled refusal prefixes (`bad_request: refused (bad_request): ...`) and stop leaking raw OS/tmux `cause` strings in core MCP errors (`internal/mcp/unified/server.go`).
- **Status block when outside tmux** — When `sess == nil`, `statusBlock` (`internal/mcp/unified/status.go`) omits open `hub.Devices("")` that are shown when `sess != nil`.
- **Swallowed disk write errors** — `agenthub/hub.go`, `hostcfg/host.go`, `hostcfg/devices.go` discard `WriteJSON` errors under mutex; `files/images.go` ignores `f.Close()` error; `sessions.Create` ignores `rename-session` collision and `send-keys` error.
