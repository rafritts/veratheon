# Bugs

> **Scope:** Functionality that should work, but doesn't.
> Every entry has a **Priority** (`P0` fix now · `P1` fix next · `P2` schedule · `P3` low) and **Severity** (`Critical` · `High` · `Medium` · `Low`).

---

## Open

### BUG-004 — Scrollback pagination offset drift on live history growth
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/sessions/history.go`, `web/assets/public/history.js`
- **Details:** Initial seed uses `capture-pane -p -e -J` (joined wrapped lines) while `CaptureHistory` captures physical rows by relative `before` offset against live `#{history_size}`. (Transient fetch retry stall fixed in Wave 2.)

### BUG-007 — `files.Save` checks `TextCap` before CRLF/BOM expansion and scans only first 8 KiB for NUL
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/files/files.go`
- **Details:** Saving a file near `TextCap` with `\n` -> `\r\n` expansion can exceed `TextCap` and subsequently fail `Read()` as `"large"`. `decodeText` only checks the first 8192 bytes for `0x00`, treating binary files with later NULs as editable text. Concurrent saves also lack per-path serialization.

### BUG-008 — Agent detection false positives on `Paths` regexes and interpreter flags
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/agents/agents.go`
- **Details:** `Paths` regexes match against the full `args` string, so `vim`/`grep`/`rg`/`cat`/`git commit` mentioning agent strings match as running agents. Interpreter unwrapping stops at the first non-flag token, missing scripts after value-taking flags (`node --max-old-space-size 4096 ...`) or `env`/`npx`.

### BUG-011 — `stdio.go` head-of-line blocking, 4 MiB scanner abort, and misleading timeout error
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mcp/unified/stdio.go`
- **Details:** Synchronous line loop blocks `notifications/cancelled` / `ping` / parallel tool calls during long-poll `ask`; >4 MiB lines terminate the bridge; HTTP timeouts report that Veratheon isn't running.

### BUG-012 — Touch Split View / Stage Manager vertical shrink locks UI in `kb-open` mode
- **Priority:** P2 | **Severity:** Medium
- **Where:** `web/assets/public/app.js`
- **Details:** `fullViewportH` never shrinks unless `vvW` changes by >2px; resizing a split-screen window vertically by >140px permanently activates `kb-open` / `clipToCursor()` and suppresses tmux resize.

### BUG-013 — `device op=draft` silently strips newlines in inline autocorrect mode
- **Priority:** P2 | **Severity:** Low
- **Where:** `web/assets/public/app.js`
- **Details:** `typeDraft()` delegates to `inlineFlush()`, which runs `.replace(/\n/g, '')`.

### BUG-014 — `control.modesAndCursor` emits invalid CSI when `h == 0` or `origin_flag` has `cy < up`
- **Priority:** P3 | **Severity:** Low
- **Where:** `internal/mux/control/seed.go`
- **Details:** Emits `ESC[1;1r` when `h == 0` and `ESC[0;...H` / negative row when `origin_flag == 1` and `cy < up`.

### BUG-015 — Minor multiplexer edge cases
- **Priority:** P3 | **Severity:** Low
- **Details:**
  - `preview.promptSplit` (`internal/mux/preview/preview.go`) fails to strip prompt sigil on leading spaces (`"$ $ cmd"`).
  - `agenthub.NextLine` (`internal/mux/agenthub/line.go`) loses bracketed-paste state across 3+ chunk pastes.
  - `hostcfg.DeviceSettings.Put` (`internal/mux/hostcfg/devices.go`) returns live internal map reference and `MachineOf` skips IP canonicalization.
  - `web/assets/public/hosts.js` leaves `#build-id` `"unknown"` if Chrome Local Network Access prompt takes >4s.

---

## Fixed (Wave 3 — Full Codebase Audit)

- **BUG-002 — `VERATHEON_HOSTS` / `VERATHEON_PEERS_FIXED` non-loopback 503 & stale Tailscale allowlists** (`P1 / High`) — fixed `observeTailscale` (`BackendState == "Running"`, always overwrite stale allowlists) and `checkTailscaleCaller` (multi-header XFF, fixed/extra-host bypass, bounded `RefreshOnDemand`) in `internal/app/tailnet.go`.
- **BUG-006 — `files.runGit` silent truncation on 4 MiB cap** (`P2 / Medium`) — `runGit` now returns `obs.TooLarge` on overflow so `guardFilters` fails closed while `Changes`/`Diff` explicitly handle truncated output in `internal/mux/files/git.go`.
- **Go concurrency races & lifecycle bugs** (`P0 / High`) — fixed `agenthub.onAnswer` data race & `Withdraw` TOCTOU (`ask.go`), `control.Attachment` `outMu` blocking-write lock inversion & `StderrPipe` vs `Cmd.Wait()` race (`control.go`, `input.go`, `watch.go`, `tmux.go`), `show op=diff` symlinked path realpath canonicalization (`show.go`), `cloudLinkMu` poller race & `Server.Close()` shutdown ordering (`cloud.go`, `server.go`), and `veratheon start`/`stop`/`restart` zombie reaping & launchd/systemd race (`cmd/veratheon/service.go`).
- **Embedded Web UI bugs** (`P1 / High`) — fixed duplicate `visibilitychange` poll loops (`hosts.js`, `server-page.js`), `History.backfill` alt-screen busy-loop (`history.js`), cross-session `files.js` git changes corruption & false "Changed on disk" banner (`files.js`), `ask()` superseded `after()` listener leak (`ask.js`), stale `term.write`/`queueSize` callbacks across session switch (`app.js`), `toast(..., true)` 1 ms dismissal & `?link=` unreachable notice (`sessions.js`, `app.js`), `notify.js` peer forwarding retry, `sw.js` focus ordering, and `server-page.js` cold-load Done navigation.
- **Cloud Next.js & Supabase auth/security fixes** (`P0 / High`) — fixed global `next.config.ts` CSP overriding `/app/[slug]` per-host CSP, `mfa.ts` stale cookie lockout, `www.veratheon.com` host-only cookie drop (`proxy.ts`), `/app/[slug]` query-param preservation + Route Handler `window.location.assign`, `/api/mfa/dismiss` `aal2` enforcement, `approve_device_code` advisory lock, `AuthForm.tsx` stale notice toggle, and dropped unused `public.user_preferences`.
- **Linux tray & installer fixes** (`P1 / Medium`) — fixed `systray` tooltip race & stopped-icon pixel corruption (`cmd/veratheon-tray/`), `.desktop` `Exec=` quoting, `login on --stop` flag, and Linux systemd `server.log` redirection (`scripts/install.sh`).

---

## Fixed (Wave 1–2)

- **BUG-003 — Attention `clientInput` counting background browser control clients** (`P1 / Medium`) — added `Tracker.SetIgnorePIDs` and wired `s.ControlPIDs`.
- **BUG-004 (partial) — Scrollback pagination transient fetch stall** (`P1 / Medium`) — added automatic 1.5s retry on transient fetch errors in `web/assets/public/history.js`.
- **BUG-005 — `control.doSend` pane targeting, uninterruptible sleep, and paste buffer leak** (`P1 / Medium`) — fixed in `internal/mux/control/input.go`.
- **BUG-009 — `veratheon-tray` exec errors, blocking notifications, `ready()` race, session deep-links, and `--port` forwarding** (`P1 / Medium`).
- **Startup data race on `s.sessions`, WebSocket reconnect backoff & `seedWatchdog`, `control` output ordering/TitleFilter/End()/SizeCoordinator, `DocMarkdown.tsx` SSR loop, `/auth` redirect loop, `agenthub`/`attention`/`files`/`tmux`/`agents`/`stdio`/`feedback` Wave 1 fixes.**
