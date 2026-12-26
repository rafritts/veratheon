# Bugs

> **Scope:** Functionality that should work, but doesn't.
> Every entry has a **Priority** (`P0` fix now · `P1` fix next · `P2` schedule · `P3` low) and **Severity** (`Critical` · `High` · `Medium` · `Low`).

---

## Open

### BUG-002 — Tagged Tailscale hosts & `VERATHEON_HOSTS` / `VERATHEON_PEERS_FIXED` hit permanent 503
- **Priority:** P1 | **Severity:** High
- **Where:** `internal/app/tailnet.go:62-85, 157-178`, `internal/mux/peers/preflight.go:20-73`
- **Details:** Preflight accepts tagged Tailscale nodes (`len(Self.Tags) > 0`), so startup prints a Tailscale HTTPS URL, but `observeTailscale` leaves `tsKnown = false` and rejects every Tailscale request with `503`. The same `503` happens when `VERATHEON_PEERS_FIXED` disables Tailscale discovery while `VERATHEON_HOSTS` allows non-loopback hosts.

### BUG-004 — Scrollback pagination offset drift on live history growth
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/sessions/history.go:28-85`, `web/assets/public/history.js:281-330`
- **Details:** Initial seed uses `capture-pane -p -e -J` (joined wrapped lines) while `CaptureHistory` captures physical rows by relative `before` offset against live `#{history_size}`. (Transient fetch retry stall fixed in Wave 2.)

### BUG-006 — `files.runGit` silently emits truncated `git status -z` output on 4 MiB cap
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/files/git.go:36-62, 221-226`
- **Details:** When `gitOutCap` (4 MiB) is exceeded, `runGit` returns the partial buffer with `err == nil` and no overflow flag, so `parseStatus` can emit a corrupted trailing path without setting `truncated: true`.

### BUG-007 — `files.Save` checks `TextCap` before CRLF/BOM expansion and scans only first 8 KiB for NUL
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/files/files.go:173-182, 360-409`
- **Details:** Saving a file near `TextCap` with `\n` -> `\r\n` expansion can exceed `TextCap` and subsequently fail `Read()` as `"large"`. `decodeText` only checks the first 8192 bytes for `0x00`, treating binary files with later NULs as editable text. Concurrent saves also lack per-path serialization.

### BUG-008 — Agent detection false positives on `Paths` regexes and interpreter flags
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/agents/agents.go:28-50, 71-97`
- **Details:** `Paths` regexes match against the full `args` string, so `vim`/`grep`/`rg`/`cat`/`git commit` mentioning agent strings match as running agents. Interpreter unwrapping stops at the first non-flag token, missing scripts after value-taking flags (`node --max-old-space-size 4096 ...`) or `env`/`npx`.

### BUG-010 — `fsstore.Get` and `fsblobs.Put` hold global locks across entire I/O transfers
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/storage/fsstore/fsstore.go:172-198, 259-265`, `internal/blobs/fsblobs/fsblobs.go:160-205, 398-405`
- **Details:** `fsstore.Get` holds `s.mu` + OS `.store.lock` across HTTP download streaming; `fsblobs.Put` holds `s.mu` across up to 512 MB disk write + `Sync`. Also `fsstore.Put` updates data before `.meta.json` (ETag desync on crash) and `fsblobs.Handler` returns 500 instead of 400 on short uploads.

### BUG-011 — `stdio.go` head-of-line blocking, 4 MiB scanner abort, and misleading timeout error
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mcp/unified/stdio.go:44-137`
- **Details:** Synchronous line loop blocks `notifications/cancelled` / `ping` / parallel tool calls during long-poll `ask` or `queue op=take`; >4 MiB lines terminate the bridge; any HTTP error (including timeout) tells the caller Veratheon isn't running.

### BUG-012 — Touch Split View / Stage Manager vertical shrink locks UI in `kb-open` mode
- **Priority:** P2 | **Severity:** Medium
- **Where:** `web/assets/public/app.js:829-840, 872-878`
- **Details:** `fullViewportH` never shrinks unless `vvW` changes by >2px; resizing a split-screen window vertically by >140px permanently activates `kb-open` / `clipToCursor()` and suppresses tmux resize.

### BUG-013 — `device op=draft` silently strips newlines in inline autocorrect mode
- **Priority:** P2 | **Severity:** Low
- **Where:** `web/assets/public/app.js:2134-2140, 1415`
- **Details:** `typeDraft()` delegates to `inlineFlush()`, which runs `.replace(/\n/g, '')`.

### BUG-014 — `control.modesAndCursor` emits invalid CSI when `h == 0` or `origin_flag` has `cy < up`
- **Priority:** P3 | **Severity:** Low
- **Where:** `internal/mux/control/seed.go:147-197`
- **Details:** Emits `ESC[1;1r` when `h == 0` and `ESC[0;...H` / negative row when `origin_flag == 1` and `cy < up`.

### BUG-015 — Minor multiplexer & observability bugs
- **Priority:** P3 | **Severity:** Low
- **Details:**
  - `preview.promptSplit` (`internal/mux/preview/preview.go:240-258`) fails to strip prompt sigil on leading spaces (`"$ $ cmd"`).
  - `agenthub.NextLine` (`internal/mux/agenthub/line.go:23-57`) loses bracketed-paste state across 3+ chunk pastes.
  - `hostcfg.DeviceSettings.Put` (`internal/mux/hostcfg/devices.go:59-78, 144-156`) returns live internal map reference and `MachineOf` skips IP canonicalization.
  - `internal/obs/call.go:154-158` `(*Call).Snapshot()` lacks a `c == nil` guard; `internal/logread/tail.go:25-29, 177-185` ignores `--caller` on non-call lines and retains unbounded `partial` slice.
  - `cloud/web/components/AuthForm.tsx:159, 163` leaves stale `notice` when toggling `signin`/`signup`.
  - `web/assets/public/hosts.js:325-331` leaves `#build-id` `"unknown"` if Chrome Local Network Access prompt takes >4s.

---

## Fixed (Wave 2)

- **BUG-001 — `library op=workspace` local settings** (`P0 / High`) — implemented `library.Settings` in `internal/localws/settings.go` and wired `Settings: eng` in `internal/mcp/unified/server.go`.
- **BUG-003 — Attention `clientInput` counting background browser control clients** (`P1 / Medium`) — added `Tracker.SetIgnorePIDs` in `internal/mux/attention/` and wired `s.ControlPIDs` in `internal/app/server.go`.
- **BUG-004 (partial) — Scrollback pagination transient fetch stall** (`P1 / Medium`) — added automatic 1.5s retry on transient fetch errors in `web/assets/public/history.js` (synced to `cloud/web`).
- **BUG-005 — `control.doSend` pane targeting, uninterruptible sleep, and paste buffer leak** (`P1 / Medium`) — targeted `-t vp` consistently, added ctx-aware sleep, and deleted temp paste buffer on failure in `internal/mux/control/input.go`.
- **BUG-009 — `veratheon-tray` exec errors, blocking notifications, `ready()` race, session deep-links, and `--port` forwarding** (`P1 / Medium`) — fixed across `cmd/veratheon-tray/{actions,main,model,notify_darwin,notify_linux}.go`.

---

## Fixed (Wave 1)

- **Startup data race on `s.sessions`** (`P0 / Critical`) — fixed with `atomic.Pointer[sessions.Store]` in `internal/app/server.go`.
- **Multi-process SQLite cache destruction on CLI commands** (`P0 / Critical`) — fixed with registry-only reads, `ExportFromStore`, `OpenCLI` isolated temp cache, and `.registry.lock` in `internal/localws/localws.go`, `cmd/veratheon/{workspace,service}.go`.
- **Broken signed upload/download/export URLs (`Engine.SetBase` never called)** (`P0 / High`) — wired `s.engine.SetBase(...)` in `internal/app/server.go`.
- **Broken MCP `DefaultOp` (`look`/`find`/`batch`), `#ref` bridges, unreachable workspace guides, schema type conflicts, and `op=help` refusal** (`P0 / High`) — fixed in `internal/mcp/unified/{server,enter,guide}.go`.
- **WebSocket reconnect backoff, disabled `seedWatchdog`, and premature green dot** (`P0 / High`) — fixed in `web/assets/public/app.js` and synced to `cloud/web`.
- **`control` output ordering/post-seed flush race, `TitleFilter` `\x1b\x1b\\` swallow, `End()` reset, `scheduleReseed` guard, `SizeCoordinator.Leave` TOCTOU** (`P0 / High`) — fixed in `internal/mux/control/`.
- **`DocMarkdown.tsx` infinite SSR loop on `####` / standalone `|` and `/auth` infinite redirect loop** (`P0 / High`) — fixed in `cloud/web/components/DocMarkdown.tsx`, `cloud/web/lib/validate.ts`.
- **`veratheon serve` `agent.json` clobber / `--port 0` race, `start`/`stop`/`status` & `login` poll bugs, `Server.Close` shutdown/leak bugs** (`P1 / High`) — fixed in `cmd/veratheon/{main,service,cloud}.go`, `internal/app/server.go`.
- **`agenthub.Ask` `Answer` data race & waiter leak, `attention` OSC 99 `p=?` false positives & `quietCheck` post-teardown re-arm, `files` symlink `Diff`/`Changes`, `tmux.cleanEnv` POSIX locale precedence, `agents` Linux `ps -ww`** (`P1 / Medium`) — fixed in `internal/mux/`.
- **`stdio.go` batch response drop, `VERATHEON_FEEDBACK_URL` precedence & sort, `obs.Fail` nil panic, `vthlog errors` filters, `veratheon-tray` Linux self-restart** (`P1 / Medium`) — fixed in `internal/mcp/unified/`, `internal/obs/`, `internal/logread/`, `cmd/veratheon-tray/`.
- **Web & Cloud UI bugs** (`#keybar` swipe guard, unpadded VAPID `atob()`, `reload.js` path, `HostsDashboard` `"0m ago"` / SSR hydration / delete error, `MfaSecurityPanel` hydration / recovery cleanup, `MfaEnrollFlow` StrictMode race / failed recovery warning / `.txt` blank lines, `validateTailscaleOrigin` trailing dot, `"security"` slug collision) — fixed and synced.
