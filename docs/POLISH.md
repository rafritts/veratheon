# Polish

> **Scope:** Functionality that exists and works, but could be better (UX, ergonomics, performance, accessibility, docs accuracy).

---

## CLI & Tray UX

- **`--help` exits non-zero across all CLIs** — `veratheon <cmd> --help` (`cmd/veratheon/main.go:73-76`) prints `flag: help requested` and exits `1`; `veratheon-tray` and `vthlog` exit `2`. Should exit `0` cleanly.
- **Stray positional args silently ignored** — `serve`, `start`, `stop`, `restart`, `status`, `logs`, `login`, `logout`, `mcp`, `tray on/off/status`, and `vthlog` subcommands ignore unexpected positional args instead of warning/erroring.
- **CLI output & help cleanup** — `veratheon version` prints duplicate rev `veratheon <rev> (<rev>)` (`Makefile:7`); `printUsage()` omits `--config-dir`, `--peer-port`, `--tmux-socket`, `--tag`, `--url`, `--no-browser`, and the `ws` alias; `vthlog` `parseSpan` accepts `NaNd`, `Infd`, and negative spans; `cmdLogout` ignores revoke/remove errors; `openBrowserURL` leaves a zombie child until `cmdLogin` exits; `cmdLogin` lacks `--port` and ignores `agent.json`.

## Embedded Web UI & Mobile UX

- **Theme preference not synced between `veratheon.com` and `/app/[slug]`** — Cloud pages use `localStorage['veratheon.theme']` while the mux shell uses `localStorage['veratheon.settings'].theme`, even though both share the `veratheon.com` origin.
- **Double-seed flicker on initial terminal attach** — `control/control.go:149-155` runs `imposeSize()` asynchronously while calling `a.seed()` immediately, seeding at the old size and re-seeding ~300ms later on `%layout-change`.
- **Accessibility polish** — `web/assets/public/index.html:6` sets `maximum-scale=1, user-scalable=no` (blocks pinch-to-zoom); global `pointerdown`/`mousedown` `e.preventDefault()` on `<button>` in `app.js:1181-1183` keeps the mobile keyboard open when tapping sheet buttons; `cloud/web/components/MfaVerifyCard.tsx:117-173` TOTP and recovery inputs lack `<label>`/`aria-label`.

## Veratheon Cloud UX & Performance

- **`/auth/mfa` header links** — `app/auth/mfa/page.tsx:36` renders `Machines` and `Security` nav links for an `aal1` user who gets bounced right back to `/auth/mfa`.
- **Theme icon SSR flash** — `BrandHeader.tsx:14-19` defaults to `'dark'` on SSR, briefly flashing Sun -> Moon in light mode.
- **MFA prompt tone check** — `MfaSetupCard.tsx` uses playful copy (`"RIGHT???"`, `"Yeah, I don't care"`, `"Living dangerously…"`) vs. the calmer technical tone elsewhere in the product.
- **Public pages forced dynamic** — `app/page.tsx`, `app/docs/page.tsx`, and `app/docs/[slug]/page.tsx` call `supabase.auth.getUser()` on every request just for the header nav, preventing static/ISR caching.
- **Unnecessary auth check in `proxy.ts`** — `cloud/web/proxy.ts:34` doesn't exclude `api/feedback`, so bearer-authenticated MCP calls needlessly call `supabase.auth.getUser()`.
- **Local Supabase dev redirect** — `cloud/supabase/supabase/config.toml:17-20` omits `http://localhost:3000/**` for local `supabase start` dev.

## Backend Reliability & Performance

- **HTTP keep-alive reuse & response status consistency** — Drain response bodies before `Close()` in `internal/app/cloud.go:220`, `cmd/veratheon/cloud.go:155`, `cmd/veratheon/service.go:127,139`, `internal/mux/push/push.go:433`, `internal/mux/peers/probe.go:144-148`; use `writeBodyErr` (413 on `TooLarge`) in `internal/app/routes.go:161,195`; handle weak/multi-value ETags in `internal/app/static.go:144,278`; avoid blocking `GET /` for up to 6s in `WhenVouched` (`static.go:104-106`).
- **Redundant subprocesses & uncancelled fan-out** — Deduplicate initial `readStatus()` bursts on `%subscription-changed` (`control/input.go:235-299`); coalesce concurrent `sessions.Store.List` misses and clone the returned slice (`sessions/list.go:18-60`); pass `ctx` into `peers.HostNames.Check` and bound/cancel `peers.Manager.refreshNow` goroutines; serialize `files.Images.Prune()`; make `peers.ReachTracker.ServedAt` deterministic over maps and strip `:443`/trailing dots cleanly.
- **UTF-8 safe truncation** — Avoid byte-offset slicing (`[:N]`) that can split multi-byte runes in `agenthub/hub.go:357`, `peers/probe.go:97,101`, `tmux/tmux.go:113`, and `files/git.go:302`.
- **Feedback verb ergonomics** — Make duplicate detection symmetric / Jaccard-based (`internal/mcp/unified/feedback.go:408-435`) and track/retry or surface async delivery failures instead of dropping errors silently.
- **MCP error formatting** — Avoid doubled refusal prefixes (`bad_request: refused (bad_request): ...`) and stop leaking raw OS/tmux `cause` strings in core MCP errors (`internal/mcp/unified/server.go:273-346`); surface `workspaceBriefing` refusals instead of silently omitting the workspace section (`enter.go:114`).
- **Status block when outside tmux** — When `sess == nil`, `statusBlock` (`internal/mcp/unified/status.go:249-328`) omits open `hub.Devices("")` that are shown when `sess != nil`.
- **Swallowed disk write errors** — `agenthub/hub.go`, `hostcfg/host.go`, `hostcfg/devices.go` discard `WriteJSON` errors under mutex; `files/images.go:153` ignores `f.Close()` error; `sessions.Create` ignores `rename-session` collision and `send-keys` error.

## Docs & Copy Accuracy

- `internal/guide/tyrant.md:20` claims `batch` accepts reads (`internal/mcp/batch/step.go:45` refuses read-only steps).
- `README.md:3` says `"single-binary pure-Go"`, while `make build` builds 3 binaries (`veratheon`, `vthlog`, `veratheon-tray`) and `veratheon-tray` uses CGO on macOS.
- Stale comments citing `"6 core verbs"`, `Chief of Staff`, `on the website`, `visibility=private`, `CODING_PLAN section 4`, `Fly machine id`, and `fly logs --json` across `internal/mcp/unified/server.go`, `internal/mcp/enter/standing.go`, `internal/mcp/watch/overview.go`, `internal/workspace/archived.go`, `internal/obs/`, `internal/logread/`, `internal/membudget/`, and `internal/limits/`.
