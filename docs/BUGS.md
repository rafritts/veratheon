# Bugs

> **Scope:** Functionality that should work, but doesn't.
> Every entry has a **Priority** (`P0` fix now · `P1` fix next · `P2` schedule · `P3` low) and **Severity** (`Critical` · `High` · `Medium` · `Low`).

---

## Open

### BUG-004 — Scrollback pagination offset drift on live history growth
- **Priority:** P2 | **Severity:** Medium
- **Where:** `internal/mux/sessions/history.go`, `web/assets/public/history.js`
- **Details:** Initial seed uses `capture-pane -p -e -J` (joined wrapped lines) while `CaptureHistory` captures physical rows by relative `before` offset against live `#{history_size}`. (Transient fetch retry stall fixed in Wave 2.)

### BUG-015 — Minor multiplexer edge cases
- **Priority:** P3 | **Severity:** Low
- **Details:**
  - `preview.promptSplit` (`internal/mux/preview/preview.go`) fails to strip prompt sigil on leading spaces (`"$ $ cmd"`).
  - `agenthub.NextLine` (`internal/mux/agenthub/line.go`) loses bracketed-paste state across 3+ chunk pastes.
  - `hostcfg.DeviceSettings.Put` (`internal/mux/hostcfg/devices.go`) returns live internal map reference.
  - `web/assets/public/hosts.js` leaves `#build-id` `"unknown"` if Chrome Local Network Access prompt takes >4s.

---

## Fixed (Launch Hardening — 2027-01-01)

- **`/install` EXIT trap non-zero exit status** (`P0 / Critical`) — Fixed `cleanup()` in `cloud/web/app/install/route.ts` so successful installs exit `0`, added `tmux >= 3.4` version gate and Linux `systemd --user` `PATH` to both `/install` and `scripts/install.sh`.
- **UI self-update killing standalone servers before `syscall.Exec`** (`P0 / High`) — Coordinated restart via `RestartRequestedError` returned from `ListenAndServe` so `main()` completes `s.Close()` and unlocks `server.lock` before `syscall.Exec` (`internal/app/update.go`, `server.go`, `cmd/veratheon/main.go`).
- **Self-hosted peer UI advertising 403 controls** (`P1 / High`) — Returned `canUpdate: false` for `access == "peer"` (`internal/app/update.go`) and gated Rename/Colour/Agent switches for non-local, non-`cloudManaged` peers (`hosts-sheet.js`, `agents-sheet.js`).
- **Tagged Tailscale servers failing forever with 503** (`P1 / High`) — Added preflight rejection (`internal/mux/peers/preflight.go`) and runtime `403` (`internal/app/tailnet.go`).
- **`veratheon unlink` ghost Offline rows in `/app`** (`P1 / Medium`) — Deleted `public.hosts` row in `POST /api/hosts/revoke` (`cloud/web/app/api/hosts/revoke/route.ts`).
- **BUG-007 (`files.Save` CRLF `TextCap`, NUL scan past 8 KiB, concurrent save race)** (`P2 / Medium`) — Fixed in `internal/mux/files/files.go`.
- **BUG-008 (`agents.Match` false positives & interpreter flags)** (`P2 / Medium`) — Ignored non-agent utilities (`vim`/`rg`/`git`/etc.) and unwrapped `env`/`npx` and value-taking interpreter flags in `internal/mux/agents/agents.go`.
- **BUG-011 (`stdio.go` head-of-line blocking, 4 MiB scanner abort, timeout wording)** (`P2 / Medium`) — Dispatched requests concurrently with `notifications/cancelled` cancellation, 16 MiB `bufio.Reader`, and distinct timeout error in `internal/mcp/unified/stdio.go`.
- **BUG-012 & BUG-013 (Split View `kb-open` lock & multiline `typeDraft`)** (`P2 / Medium`) — Fixed in `web/assets/public/app.js`.
- **BUG-014 (`control.modesAndCursor` degenerate `h == 0` / `cy < up`)** (`P3 / Low`) — Clamped in `internal/mux/control/seed.go`.
- **CLI/Updater/Tray fixes** — `removeCodexTOML` subtable cleanup + JSON `UseNumber()` + `env` preservation (`cmd/veratheon/mcp_config.go`), `isDefaultConfigDir` & launchd/systemd empty `()` fix (`cmd/veratheon/service.go`), `unlink` network warning (`cmd/veratheon/cloud.go`), downgrade hint (`cmd/veratheon/update.go`), numeric SemVer prerelease compare & symlink resolution (`internal/updater/updater.go`), and dynamic tray port re-resolution (`cmd/veratheon-tray/main.go`).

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
