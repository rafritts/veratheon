# 7-Verb Multiplexer MCP Server

Veratheon includes a built-in **Model Context Protocol (MCP)** server so coding agents (Antigravity, Claude Code, Codex, Gemini CLI) running on a machine can inspect terminal sessions, open files or git diffs on your phone/desktop screen, show tap-to-answer questions, send attention alerts, and (only if you explicitly grant it) run commands in terminals.

Key files: `internal/mcp/unified/*.go`, `cmd/veratheon/mcp.go`, `cmd/veratheon/mcp_config.go`, `internal/mux/agenthub/*.go`.

---

## 1. Dual Transport Architecture: Streamable HTTP + Stdio Bridge

Veratheon serves MCP on a **single local HTTP endpoint** and bridges stdio MCP clients into it:

```mermaid
flowchart LR
    Agent["Coding Agent\n(Claude Code / Codex /\nGemini / Antigravity)"]
    Bridge["veratheon mcp\n(stdio JSON-RPC bridge)"]
    AgentJson["~/.veratheon/agent.json\n(port + 32B hostToken, 0600)"]
    HTTP["veratheon serve\nPOST 127.0.0.1:8372/mcp\n(Streamable HTTP, Stateless JSON)"]
    Mux["internal/mux\n(sessions, agenthub, files,\nattention, push, tty)"]

    Agent <-->|"newline JSON-RPC\nstdin / stdout"| Bridge
    Bridge -. "re-reads per request\n(survives restarts)" .-> AgentJson
    Bridge <-->|"HTTP POST + Bearer token\n+ X-Veratheon-Client/Session/Token"| HTTP
    HTTP <--> Mux
```

### A. Streamable HTTP Endpoint (`POST /mcp`, `internal/mcp/unified/server.go`)
- Built on the official Go MCP SDK (`github.com/modelcontextprotocol/go-sdk v1.9.1`) in **stateless JSON mode** (`Stateless: true, JSONResponse: true`). No server-side MCP session table or mandatory SSE connection is needed; each JSON-RPC request receives a single HTTP JSON response (`202 Accepted` for notifications).
- **Strict loopback-only isolation (`internal/app/http.go`):** `/mcp` rejects any request with `X-Forwarded-For != ""`, `Tailscale-User-Login != ""`, non-loopback `Host`, mismatched `Origin`, or `Sec-Fetch-Site` in `{"cross-site", "same-site"}`. Even your own remote Tailscale devices cannot call `/mcp` remotely.
- **Bearer token lifecycle (`cmd/veratheon/main.go`, `internal/mcp/unified/auth.go`):** Every server start generates a fresh 32-byte random `hostToken` and writes `~/.veratheon/agent.json` (mode `0600`, atomic rename) inside `OnListening` **only after** the port binds and Tailscale preflight succeeds — preventing failed duplicate starts from clobbering a running server's token. Incoming `Authorization: Bearer` tokens are checked via `subtle.ConstantTimeCompare`; request bodies are capped at `4 MiB`.

### B. `veratheon mcp` Stdio Bridge (`internal/mcp/unified/stdio.go`)
Most local coding agents spawn MCP servers over stdio (`stdin`/`stdout`). Running `veratheon mcp` acts as a thin, resilient stdio-to-HTTP bridge:
- **Re-resolves target on every JSON-RPC line:** Reads `agent.json` (or `VERATHEON_MCP_ENDPOINT`/`TOKEN`) per call, so restarting or upgrading `veratheon` never breaks an already-running coding agent's MCP connection.
- **Handles JSON-RPC batches & notifications:** Detects batch arrays (`[...]`) so batch responses are never dropped; forwards notifications without printing output; flattens `200 OK` responses via `json.Compact` into single-line JSON; enforces `135s` HTTP timeout (exceeding `ask op=answer`'s `110s` max wait) and `8 MiB` response cap.
- **Caller identity propagation:** Intercepts `initialize` to capture `params.clientInfo.name` (sanitized, `<= 128` bytes) and forwards it as `X-Veratheon-Client` on subsequent requests, along with `VERATHEON_SESSION`, `VERATHEON_SESSION_TOKEN`, `TMUX`, and `TMUX_PANE` environment variables.
- **Anti-spoofing own-session verification (`status.go`):** An agent running inside a Veratheon-managed tmux session receives `VERATHEON_SESSION` (10-char `@veratheon_key`) and `VERATHEON_SESSION_TOKEN` (32-char `@veratheon_secret`). The server constant-time compares `X-Veratheon-Session-Token` against the tmux session's `@veratheon_secret` option to set `sess.Verified = true` — preventing another process from spoofing `VERATHEON_SESSION` to read another session's scrollback or set its custom keys without a write Grant.

### C. Zero-Clone One-Command Auto-Registration (`veratheon mcp setup`)
`cmd/veratheon/mcp.go` and `cmd/veratheon/mcp_config.go` register `veratheon mcp` across installed coding agents without cloning any repository:

| Agent | Format | Config File |
| --- | --- | --- |
| **Antigravity CLI** (`antigravity`, `agy`) | JSON | `~/.gemini/config/mcp_config.json` |
| **Claude Code** (`claude`, `claude-code`) | JSON (`"type": "stdio"`) | `~/.claude.json` |
| **Codex CLI** (`codex`) | TOML (`[mcp_servers.veratheon]`) | `~/.codex/config.toml` |
| **Gemini CLI** (`gemini`, `gemini-cli`) | JSON | `~/.gemini/settings.json` |

Auto-detects installed agents via `PATH` and config directories, merges idempotently while preserving all existing settings and sibling MCP servers (including a quote- and comment-aware TOML section scanner for Codex), and writes atomically via temp file + `chmod` + `os.Rename`.

---

## 2. The 7 Core Verbs

Instead of exposing 40+ fragmented tools that bloat an agent's context window, Veratheon groups the entire multiplexer surface into **7 orthogonal verbs**, each taking an `op` parameter (every verb supports `op=help` for inline self-documentation, and MCP `initialize` delivers self-teaching `Instructions` + `veratheon://guide` resources):

| Verb | Operations (`op`) | What It Does |
| --- | --- | --- |
| **`enter`** | `briefing` (default), `guide`, `devices`, `help` | Orients the agent: returns the ground-truth status block for the current/target session, reads guide chapters (`terminals`, `devices`, `files`, `limits`), or lists connected browser devices (screen size, theme, active panel). |
| **`terminal`** | `list`, `new`, `run`, `send`, `read`, `rename`, `label`, `focus`, `close`, `help` | Lists managed sessions with live agent/idle state, creates empty sessions (`new`), creates+runs a command (`run` — **Grant**), types into another session (`send` — **Grant**), captures up to 2000 lines (`read` — **Grant** for other sessions), sets sidebar labels, focuses a session on a device, or requests human confirmation before closing (`close` uses an `ask` card, never silent kill). |
| **`show`** | `file`, `diff`, `changes`, `folder`, `output`, `text`, `close`, `help` | Controls the human's browser viewport: opens a file at a line range (view/edit/source), opens a hardened git diff or changes list, browses a folder, scrolls/searches terminal output (`output find=` on another session requires **Grant**), or closes the drawer. If no device has the session open yet, holds panel ops for up to **2 minutes** (`Hub.Hold`) and replays them on connect. |
| **`device`** | `settings`, `mode`, `draft`, `keys`, `clear`, `help` | Reads/updates UI settings (supports `device=all` for `set`), switches autocorrect mode (`on`/`off`/`auto`), types an unsent draft into the agent's own session (`draft` — **Grant**), or sets up to 4 contextual quick-tap keys in the mobile keybar (`keys`/`clear`). |
| **`notify`** | `attention`, `toast`, `link`, `help` | Raises/clears an attention badge + push/tray alert (`attention` — automatically advises `toast` if the human is already looking at the session), shows a 7s toast banner (`toast`), or pops a tap-to-open/copy link card (`link` — strictly `http`/`https`, never auto-navigates). |
| **`ask`** | `choice`, `confirm`, `answer`, `cancel`, `help` | Human-in-the-loop tap questions (2–4 options or Yes/No confirm, max 3 open per session) with non-blocking creation and long-poll `answer` (`wait` up to `110s`). |
| **`feedback`** | `create`, `list`, `help` | Logs bug/friction/suggestion reports locally (`~/.veratheon/feedback.json`) and asynchronously to Veratheon Cloud — with mandatory **live-secret scanning** (9 regex families + live `hostToken`/`cloud.json` token substring checks), rate limiting (5/min), and duplicate detection. |

### Ground-Truth Status Blocks
Every `enter op=briefing` and every mutating verb automatically appends a freshly-queried post-mutation **ground-truth status block** (`withFreshStatus` in `terminal.go`):

```text
── Veratheon ───────────────────────────
session    main (key: a1b2c3d4e5)
device     iPhone (phone, 48x34, dark, viewing now)
input      autocorrect on (auto)
showing    file internal/app/ws.go:51-91
keys       [Run tests] [Diff]
terminals  write Grant closed (read-only for other sessions)
reach      https://mac-mini.tailnet.ts.net:8372
```

Because the server always re-reads real state after each action, agents don't hallucinate stale UI state or need follow-up polling calls.

---

## 3. The Grant System (Human-Only Safety Switch)

Veratheon uses **two host-wide boolean switches** persisted atomically in `~/.veratheon/agents.json` (`0600`):

1. **`enabled`** (*"Let agents control this app"*, default `true`): Gates all MCP tool calls except `op=help` and `enter op=guide`. Flipping it off immediately clears all open asks, labels, held shows, custom keys, and agent attention flags, and broadcasts `agents-off` to every browser.
2. **`terminals`** (*"Let agents type in my terminals"*, default **`false`**): This is the **write Grant on `terminal/*`**.

### What Requires the `terminal/*` Write Grant
- `terminal op=run` (starting a new session with an initial command)
- `terminal op=send` (typing into another session)
- `terminal op=read` on any session other than the caller's own verified session
- `device op=draft` (drafting text into the agent's own session)
- `show op=output find=` on another session or unverified own session
- `device op=keys` / `clear` when caller session isn't verified
- Reading non-agent terminal attention text from another session in status blocks

### Security Invariants on Grants
- **UI-only human control:** Grants can **only** be toggled by the owner in Settings -> Agents (`PUT /api/host/agents`, which explicitly refuses `access == "peer"` with `403`).
- **Zero agent self-escalation:** No MCP verb — not `device op=settings`, not `ask` — can grant or toggle `enabled` or `terminals`.
- **Unified refusal (`obs.NoWriteGrant`):** Refused calls return `IsError: true` with zero side effects and a clear message explaining that only the human owner can enable the Grant in Settings.

---

## 4. Typing Safety Interlocks (Never Clobbering Human Input or Passwords)

Even when the human turns **on** the `terminal/*` write Grant, Veratheon layers four interlocking guards before any agent character reaches a shell:

1. **Line-cleanliness state machine (`internal/mux/agenthub/line.go`):** Tracks every session's current input line as `"clean"`, `"owner"`, or `"agent"`, handling escaped newlines and unclosed bracketed pastes (`\x1b[200~...\x1b[201~`). `lineClear` refuses to type if the owner has unsent text on the prompt, or if an external native tmux client had activity (`typedOutside` checks `tmux list-clients` PIDs minus Veratheon's own `ControlPIDs`).
2. **Password prompt detection (`atPassword`):** Queries `stty -a` on the pane's TTY (`internal/mux/tty/tty.go`). If `Canon && !Echo` is active, typing is refused so an agent can never accidentally echo text into a password prompt or misread state.
3. **In-flight race protection on `device op=draft` (`ExpectDraft`):** Registers a race guard before sending the WS `draft` RPC to the browser. When the browser echoes `{"t":"in","d":text,"a":true}` back, `control/input.go` calls `hub.NoteInput(..., agent=true)` which **drops the write before it touches tmux** if the human typed a single key while the RPC was in flight.
4. **Output settling before `Enter` on `terminal op=send` (`settled`):** After typing `text`, Veratheon polls `capture-pane` every `40ms` (up to `1500ms`) waiting for `120ms` of stability, then **re-checks `typedOutside` and `LineOf`** before pressing `Enter` — aborting `Enter` if the owner intervened mid-send.
5. **Browser non-disruption (`web/assets/public/agent.js`, `agent-ui.js`):** Refuses `show` ops if `files.dirty` (unsaved edits in the file editor), refuses panel-covering ops while `hooks.busy()`, enforces a `500ms` anti-misclick settle timer (`SETTLE_MS`) on `ask` buttons, validates all displayed text with fail-closed `agenthub.CleanText` (blocking Unicode `Cc`, `Cf` bidi overrides, `Zl`, `Zp`), and renders exclusively with `textContent` (zero `innerHTML`).

---

## 5. End-to-End `ask` Flow (Agent <-> Human Across Devices)

```mermaid
sequenceDiagram
    participant Agent as Coding Agent (MCP)
    participant Hub as Go server (agenthub + attention)
    participant Push as Web Push & veratheon-tray
    participant UI as Browser / iPhone PWA

    Agent->>Hub: ask op=choice {question, options}
    Hub->>UI: WS broadcast {op: "ask", id, question, options}
    Note over Hub: If browser not actively viewing session (<45s):
    Hub->>Push: FlagAgent -> RFC 8291 Web Push + /api/host/overview (tray poll)
    Hub-->>Agent: {id} + fresh status block (non-blocking)

    Agent->>Hub: ask op=answer {id, wait: 25} (long-poll <= 110s)
    Note over Hub: Registers waiter chan on Ask (selects on answer / timer / ctx)
    UI->>UI: Renders askCard (500ms anti-misclick settle guard)
    UI->>Hub: Human taps option -> WS {t: "agent-answer", id, choice: 0}
    Hub->>UI: Broadcasts {op: "ask-done", id, label} (crossfades card)
    Hub->>Hub: Runs optional onAnswer callback (e.g. terminal op=close -> Kill)
    Hub->>Hub: Closes waiter channels
    Hub-->>Agent: "The owner answered: <Label> (option 1, on iPhone)." (one-time consume)
```

If no browser has that session open when `ask` is created, `Hub.onState` automatically **replays all unanswered asks** the moment any browser attaches and sends its first `agent-state`. Unanswered asks expire after `60m`; answered asks are retained for `30m` until consumed once by `ask op=answer`.
