# Terminal Multiplexer Engine & Embedded Web UI

This document explains how Veratheon turns real `tmux 3.4+` sessions into a responsive desktop and mobile web multiplexer with zero proprietary terminal emulation on the backend.

---

## 1. Why `tmux -C` (Control Mode) Instead of a Raw PTY

Most web terminals either spawn a standalone PTY (losing detach/reattach and native CLI compatibility) or attach a PTY to `tmux` (turning the server into a blind byte pipe that cannot distinguish panes, windows, resize ownership, scrollback, or copy-mode).

Veratheon uses **`tmux -C`** (single `-C`, because Go talks to `tmux` over plain stdin/stdout pipes rather than a controlling PTY):

```text
tmux [-L <socket>] -C attach-session -f pause-after=3 -t <SID>
```

Key files: `internal/mux/tmux/tmux.go`, `internal/mux/tmux/parse.go`, `internal/mux/control/control.go`.

### Startup & Environment Hygiene
Before spawning `tmux`, `tmux.New(bin, socket)`:
- Locates `tmux` via `VERATHEON_TMUX_BIN` / `TMUX_BIN`, Homebrew, `/usr/local/bin`, `/usr/bin`, or `PATH`.
- Strips inherited `$TMUX` and `$TMUX_PANE` so Veratheon never accidentally nests inside another tmux session.
- Forces `LANG=en_US.UTF-8` if no locale variable specifies UTF-8.
- Probes `tmux -V` to enable newer capabilities when present:
  - `tmux >= 3.5`: per-pane OSC 10/11 foreground/background colour queries (`PaneColours`).
  - `tmux >= 3.8`: `send-keys -K` (`SendKeysK`).
- On Linux under `systemd --user` (`INVOCATION_ID != ""`), wraps server-starting `tmux new-session` commands with `systemd-run --user --scope` so the `tmux` server daemon lives in its own transient cgroup scope and **survives `systemctl --user restart veratheon.service`**.

### Control Protocol Parsing (`Attachment.readLoop`)
Every browser WebSocket spawns its own `tmux -C` attachment process and reads stdout line-by-line via a 64 KiB `bufio.ReaderSize`:

| Protocol Event | How Veratheon Handles It |
| --- | --- |
| `%begin <ts> <num> <flags>` ... `%end` / `%error` | Collects command responses; only `flags == "1"` (client-issued commands) resolve the FIFO `cmdGroup` queue under `cmdMu`. |
| `%output <pane> <data>` / `%extended-output` | Drops if not active `viewPane`, during a re-seed (`dropping > 0`), or while paused. Octal-unescapes `\ooo` sequences (`UnescapeOctal`, zero-copy fast path when no `\`). Filters legacy screen title sequences (`ESC k ... ESC \`, unsupported by xterm.js) via `TitleFilter` (holds a lone trailing `0x1b` up to 15 ms). Coalesces into `outBuf` and flushes one binary WS frame at **`>= 16 KiB`** or **`6 ms`**. |
| `%layout-change` | Parses pane dimensions via `ParseLayout`. Sends `{"t":"size","cols","rows","owner"}` to the browser; if width changed, schedules a 300 ms debounced re-seed to repair wrapped lines. |
| `%window-pane-changed` / `%session-window-changed` | Re-seeds the newly active pane/window and re-imposes size if this client owns dimensions. |
| `%pause <pane>` / `%continue <pane>` | Triggered by tmux's `-f pause-after=3` backpressure when a slow browser stalls `readLoop`. Marks the pane paused, then recovers with `refresh-client -A '<pane>:continue'` prefixed onto a fresh atomic re-seed — avoiding unbounded Go memory buffering. |
| `%pane-mode-changed` | Queries `#{pane_in_mode}` so Veratheon knows whether to run `copy-mode -q` before forwarding new user keystrokes. |
| `%exit` | Checks `HasSession` to distinguish detachment (WS close `4001`, `"detached"`) from session termination (WS close `4000`, `"ended"`). |

---

## 2. Atomic Screen Seeding (`control/seed.go`, `control/seeding.go`)

When a browser attaches (or recovers from `%pause` or a pane switch), naive capture + stream approaches suffer from tearing, duplicate lines, or corrupted terminal modes (e.g., mouse tracking or alternate screen left out of sync).

Veratheon solves this by incrementing `dropping` (suppressing live `%output`) and issuing **five commands on a single compound tmux line** so tmux evaluates them atomically in order:

1. `display-message -p -t '<target>'` — fetches **29 state fields**: pane/window IDs, dimensions, `alternate_on`, `alternate_saved_x/y`, cursor x/y/visibility/shape/blink, keypad/insert/wrap/origin modes, scroll region, mouse modes (`1000`/`1002`/`1003`/`1005`/`1006`), `bracket_paste_flag`, `history_size`, and `pane_in_mode`.
2. `capture-pane -p -e -J -S -150 -E -1` — newest 150 joined scrollback lines.
3. `capture-pane -p -e -q -a` — underlying normal screen (if alternate screen is active).
4. `capture-pane -p -e` — active visible screen with ANSI attributes.
5. `capture-pane -p -P -C` — any partial/incomplete escape sequence currently buffered in tmux, octal-unescaped.

`finishSeed` compiles this into **one atomic binary WebSocket frame** wrapped in synchronized output markers:

```text
ESC c (full reset)
+ ESC [?2026h (synchronized output begin)
+ scrollback rows (if history_size > 0)
+ [if alternate_on == 1: normal screen rows + saved cursor + ESC [?1049h]
+ visible screen rows (positioned explicitly with ESC [r;1H)
+ scroll region + DEC modes + mouse modes + bracketed paste + cursor shape/position
+ ESC [?2026l (synchronized output end)
+ pending incomplete escape bytes
```

Before sending that binary frame, Go emits a JSON `{"t":"seed","cols","rows","pane","owner","historyTotal","historyLoaded"}` frame and clears stale `outBuf`, so xterm.js renders the entire state in one flicker-free frame.

---

## 3. Multi-Client Resize Negotiation (`SizeCoordinator`)

When both a 200-column desktop browser and a 45-column iPhone PWA view the same tmux session simultaneously, naive `tmux resize-window` ping-pongs the PTY size endlessly.

`internal/mux/control/size.go` coordinates dimensions per session (`SID`):

```mermaid
sequenceDiagram
    participant Phone as iPhone PWA (45x32)
    participant Coord as SizeCoordinator (Go)
    participant Tmux as tmux window
    participant Desk as Desktop Browser (160x48)

    Desk->>Coord: Connect (claim=soft) -> becomes owner
    Coord->>Tmux: resize-window -x 160 -y 48
    Phone->>Coord: Connect (claim=soft, Desk used < 8s ago)
    Coord-->>Phone: size {cols: 160, rows: 48, owner: false}
    Note over Phone: Scales font down (fitGrid) + shows "Use this screen" chip
    Phone->>Coord: User taps chip OR types input (claim=hard)
    Coord->>Tmux: resize-window -x 45 -y 32
    Coord-->>Desk: size {cols: 45, rows: 32, owner: false}
    Note over Phone,Desk: When last client disconnects -> unset window-size (returns to tmux defaults)
```

- **Hard claim** (`claim=hard`, clicking `#size-chip`, or sending any non-agent keystroke): immediately takes ownership and calls `resize-window`.
- **Soft claim** (`claim=soft` on connect or tab focus): takes ownership only if no other client had activity within **`softClaimWindow = 8s`**.
- **Non-owner view (`fitGrid` in `app.js`):** scales font size down (minimum `4px`, centered via `--fit-pad`) to display the owner's full grid cleanly without corrupting tmux's layout, while showing a one-tap `"Use this screen"` chip.
- **Redraw hold (`redraw-hold.js`):** briefly buffers output around resizes (`24ms` quiet window, `120ms` cap, `250ms` max) to avoid partial-redraw flashes.
- **Clean release:** When the last browser leaves a session — or on server shutdown (`ReleaseAll`) / startup (`ReleaseStaleSizes`) — Veratheon runs `set-option -w -u -t <winID> window-size` so local native tmux clients aren't stuck with a pinned window size.

---

## 4. Input Pipeline: Keyboard, Mobile IME, Mouse, Touch & Image Paste

### Raw Mode vs. Inline Autocorrect Mode (`app.js`, `inline.js`, `keys.js`)
Mobile keyboards (iOS/Android) struggle with raw terminal emulators because autocorrect, swipe typing, and predictive text expect an editable text field.

Veratheon supports two seamlessly switched input modes:
1. **Raw mode:** `term.onData` normalizes iOS curly quotes (`U+2018–U+201F`), applies armed keybar `Ctrl` modifiers, and sends `{"t":"in","d":...}` (or raw binary frames for `term.onBinary`). During init, `app.js` registers xterm parser handlers to swallow terminal query responses (`DA`/`DSR`/`DECRQM`/`XTVERSION`/`OSC 4/10/11/12/52 ?`) so xterm never echoes duplicate replies into the shell.
2. **Inline autocorrect mode:** Places a transparent `<textarea id="inline-input">` directly over the terminal cursor mirroring the current line (`inlineShadow`). As the user swipe-types or accepts an autocorrection, `inline.js`'s `planLineEdit()` diffs the before/after strings into minimal Left/Backspace/insert/Right key sequences — respecting editor character-unit rules (`grapheme` for AI agents, `readline` for bash/sh, `codepoint` for zsh).
   - **Automatic password safety (`internal/mux/tty/tty.go`):** Before inline editing, the browser queries `{"t":"tty"}` -> Go runs `stty -a -f/-F <pane_tty>` (strictly regex-validated `/dev/(tty[a-z]*\d+|pts/\d+)`). Whenever `icanon && !echo` is detected (e.g. `sudo`, `ssh`, `passwd`), Veratheon **immediately switches to raw mode** so secrets never touch the mobile keyboard dictionary or textarea shadow.
   - Canonical mode (`icanon`) and `vi`/`vim`/`nvim` use `planTailEdit` (erase back to first diff + retype, avoiding arrow keys).

### Server-Side Safe Chunking (`internal/mux/control/input.go`, `internal/mux/input/units.go`)
- `input.PlanText` splits incoming text into printable runs (`<= 1000` runes, sent via `send-keys -l -- '<escaped>'`) and control/escape sequences (`<= 1024` bytes, sent via `send-keys -H <hex...>`).
- `input.ByteChunks` ensures binary frames are **never split mid-UTF-8 rune or mid-escape sequence** (understanding CSI, X10 mouse, SS3, OSC/DCS/APC/PM/SOS up to 64 KiB).
- Multi-line `{"t":"send"}` commands load a temporary named tmux buffer (`load-buffer -b veratheon-<12hex> -`) and invoke `paste-buffer -p -d` for atomic bracketed paste.

### Mouse, Touch & Image Paste (`live.js`, `clipboard.js`, `attach.js`, `files/images.go`)
- **Normal screen scrolling & text selection:** Native browser scrolling (`#scroller`) + a transparent selectable DOM text overlay (`#live-text`), with xterm's non-passive touch listeners filtered out during `term.open()` so text selection and native momentum scrolling feel completely native.
- **Alternate screen (vim, htop, less, TUI apps):** Touch drag + velocity fling (`0.95` decay) and desktop wheel events on `#live-text` synthesize `WheelEvent`s dispatched to xterm (encoded as mouse wheel reports or arrow keys).
- **Image paste & drag-drop:** Pasting an image, dropping a file onto `#term-wrap`, or picking via the mobile keybar transcodes non-web formats (like iOS HEIC) client-side via `createImageBitmap` + `<canvas>` to PNG/JPEG (capped at `20 MiB`), uploads to `POST /api/sessions/<id>/images` (server verifies magic bytes, writes `0600` inside non-symlink `0700` `~/.veratheon/images/`, prunes `> 7d` or `> 200` files), and bracketed-pastes the shell-escaped local file path into the prompt so coding agents can read it directly.

---

## 5. Hybrid DOM + Lazy Scrollback Pagination (`history.js`, `ansi-row.js`, `sessions/history.go`)

Rendering 10,000+ lines inside xterm.js on mobile Safari burns memory and janks native touch scrolling. Veratheon uses a **hybrid scrollback architecture**:

1. **Initial seed:** Captures only the newest `150` lines (`capture-pane -p -e -J -S -150 -E -1`), reporting `{historyTotal, historyLoaded}` to the browser.
2. **DOM mirror above `#term` (`history.js`):** Mirrors xterm's normal scrollback into `.hr` DOM rows grouped into `128`-row `.hchunk` containers inside `#scroller` while keeping xterm's canvas pinned at the bottom.
3. **Zero-JS-on-scroll pagination:** Two `IntersectionObserver` sentinels (`4px` bottom sentinel for `pinned` state; `400px` top sentinel for upward loading) drive everything:
   - While pinned at bottom, the DOM compacts to `400` rows (`PINNED_MAX_ROWS`) to keep memory flat.
   - Scrolling up first drains unrendered rows from xterm's local 1000-line buffer (zero network), then lazily fetches pages of `300` rows from `GET /api/sessions/<id>/history?before=<rows>&limit=300` (`capture-pane -p -e -S <start> -E <end>`).
   - `ansi-row.js` converts raw ANSI SGR sequences (16/256/24-bit color, attributes, wide chars) into matching `.hr` HTML and adjusts `scroller.scrollTop += n * ch` to keep the viewport rock-steady.

---

## 6. Session Isolation, Live Agent Detection, Attention & Previews

### `@veratheon` Session Isolation (`internal/mux/sessions/`)
Veratheon only manages sessions tagged with session-level tmux option `@veratheon = <tag>` (default `"main"`). Unmanaged tmux sessions are never exposed or controllable; every `/api/sessions/<id>/*` and `/ws` route enforces `Store.Has(ctx, id)`. If a user sets a global `@veratheon` tmux option, `Store.Owned` double-checks each session at session scope so unmanaged sessions aren't falsely adopted.

Each created session also receives two session-scoped options exported into its shell environment:
- `@veratheon_key` -> `VERATHEON_SESSION` (10-char stable identifier)
- `@veratheon_secret` -> `VERATHEON_SESSION_TOKEN` (32-char random secret used by MCP callers to prove own-session identity; never exposed in public session listings)

`Store.List(ctx, fresh)` uses a `700ms` cache and gathers sessions, windows, panes, `ps` process table, and tmux clients in **5 concurrent goroutines**, plus parallel 30-line captures for live previews.

### Agent Detection (`internal/mux/agents/agents.go`)
Captures one host-wide `ps -awwxo pid=,ppid=,args=` snapshot per list cycle and runs BFS (capped at 200 descendants) from each pane's `pane_pid`. Recognizes **10 coding agents** (`claude`, `codex`, `gemini`, `antigravity`, `opencode`, `cursor`, `amp`, `aider`, `pi`, `grok`), unwrapping `node`/`bun`/`deno`/`python`/`ruby` wrappers.

### Attention Tracker (`internal/mux/attention/`)
Maintains one lightweight background `tmux -C attach-session -f ignore-size` watcher per owned session (its PIDs are excluded from `Attached` counts and owner-typing checks). A stateful VT scanner inspects raw `%output` bytes for three signals:
1. **Terminal Bell (`0x07`)** — suppressed for `2s` after browser input or `3s` after local tmux activity.
2. **OSC Notifications (`OSC 9`, `OSC 777;notify`, `OSC 99`)** — including sequences wrapped in tmux DCS passthrough (`ESC P tmux; ... ESC \`), rate-limited to 1/s.
3. **Agent Idle-After-Work (`Kind: "idle"`)** — if a pane running a known coding agent emits continuous output for `>= 8s` (`minWork`) and then goes silent for `5s` (`quietDuration`) while no browser is actively viewing that session (`visibleTTL = 45s`), Veratheon flags the session as waiting for you.

Any attention change fires `OnChange`, simultaneously updating connected browsers (`{"t":"attention"}`), triggering zero-knowledge Web Push, and surfacing in `veratheon-tray`.

### Two-Line Session Previews (`internal/mux/preview/`)
Extracts up to two clean lines from a 30-line pane capture — stripping box drawing, token meters, and key hints — with dedicated parsers for **Claude Code** (tool calls `⏺`, spinners, approval dialogs), generic agents, and 13 common shells (`$ <cmd>` + last output line), with a `6s` sticky cache to prevent flicker across redraws.

---

## 7. File Browser, Editor & Hardened Git Diffs (`internal/mux/files/`)

Every session exposes `/api/sessions/<id>/files/{list,read,changes,diff,raw,download,upload,check,save}` resolved relative to the active pane's `#{pane_current_path}`:

- **Safe file I/O:** `openRegular` opens files with `O_RDONLY|O_NONBLOCK` and re-`f.Stat()`s the open descriptor to block FIFOs/device nodes and prevent TOCTOU swaps. Strict caps protect memory (`TextCap = 2 MiB`, `ImageCap = 10 MiB`, `UploadCap = 50 MiB`, `DownloadCap = 100 MiB`, `DiffCap = 1 MiB`).
- **Optimistic locking & format preservation:** `Read` returns a SHA-256 `version` (supporting `?known=` no-op polling every 2s) while `splitText` captures UTF-8 BOM, CRLF vs LF, and trailing newline state. `Save` re-checks the version on disk (returning HTTP `409` + an inline hunk diff if modified externally), restores original line endings/BOM, `fsync`s a temp file, and atomically `os.Rename`s (resolving symlinks so the target updates rather than replacing the link).
- **Hardened Git (`files/git.go`):** Because developers open untrusted repositories, `runGit` enforces a 10s timeout, 4 MiB output cap, `GIT_OPTIONAL_LOCKS=0`, `GIT_TERMINAL_PROMPT=0`, `GIT_NO_LAZY_FETCH=1`, `GIT_ALLOW_PROTOCOL=veratheon-none`, `core.hooksPath=/dev/null`, and `core.fsmonitor=false`. Before running `diff`, `guardFilters` inspects `git config --show-scope` and **neutralizes any repo-local `filter.<driver>.{clean,smudge,process}`** so malicious `.git/config` or `.gitattributes` filters can never execute arbitrary commands.
- **Safe Markdown preview (`markdown.js`):** Zero-dependency custom renderer that escapes all HTML, blocks `javascript:`/`data:`/`//` links, never auto-fetches remote images (rendering a clickable `🖼` link instead), and caps recursion depth at 32.

---

## 8. Embedded Frontend & Theme Purity (`web/`)

The Go server embeds `web/assets/` via `//go:embed assets` (`web/embed.go`):
- **Zero framework overhead:** 62 vanilla ES modules (`web/assets/public/`), xterm.js `v6.0` (WebGL + DOM fallback, Fit, WebLinks, Unicode11), Highlight.js `v11.12.0` (48 lazy-loaded grammars), 22 Lucide SVG icons compiled into an inline `#icon-sprite`, 11 vendor agent icons, and 8 bundled monospace fonts (default: JetBrains Mono + lazy Nerd Fonts Symbols fallback).
- **Automated WCAG AA theme enforcement (`web/theme_test.go`):** Runs on every `make check`. Parses both `:root` theme blocks (`#101010` dark and `#f5f2ec` light) in `style.css`, verifies identical token sets, resolves every `var(--...)` chain, checks **WCAG AA >= 4.5:1 contrast** across all UI surfaces, all 16 ANSI colors, host badges, syntax tokens, and git diffs, and fails the build if a single hardcoded color exists outside the two theme blocks.
