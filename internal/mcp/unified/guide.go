package unified

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rafritts/veratheon/internal/obs"
)

// Instructions is the concise, self-teaching server instructions string shown to
// every MCP client on connect.
const Instructions = `Veratheon is the terminal multiplexer the owner uses to reach this session (often from a phone) and, when a workspace is attached, the shared SQLite workspace for notes, docs, records, issues, and queues.

Core verbs (each takes op=):
  enter     briefing (alias status), guide (topic=), devices
  terminal  list, new, run, send, read, rename, label, focus, close
  show      file, diff, changes, folder, output, text, ref, close
  device    settings (action=list|get|set), mode (on|off|auto), draft, keys, clear
  notify    attention, toast, link
  ask       choice, confirm, answer, cancel
  feedback  list, create (report Veratheon bugs; NEVER include project data or secrets)

Every verb also answers op=help (and op=help about=<op>) with exact arguments and examples.

Grants & safety Rules:
- terminal op=run, terminal op=send, device op=draft, reading another session (terminal op=read), and searching another session (show op=output find=) require a write Grant on terminal/* (controlled by the owner's switch "Let agents type in my terminals" in Settings under Agents, off by default). Never work around a refusal.
- Nothing the owner typed and has not sent is ever overwritten; device op=draft and terminal op=send refuse when the line at the cursor cannot be proven clear or when a password prompt is active. Read a session before typing into it.
- show never discards unsaved edits. If no device currently views the session, show holds the view for 2 minutes for the next device that opens it.
- Closing a session and answering a question are the owner's decision on their device.

Every mutating call appends a ground-truth Veratheon status block read after the change took effect (session, device grid size, input mode, showing panel, Grants, reachability, workspace). Trust it; no second call is needed to check.

Call enter op=guide (or read resource veratheon://guide) for chaptered guidance.`

var guideChapters = map[string]string{
	"terminals": `## Terminals (terminal verb)

Use terminal to inspect and manage tmux sessions on this host:
- terminal op=list — list all owned sessions, active coding agents, activity state, attention flags, and labels.
- terminal op=new name=api cwd=~/work — start an empty shell session.
- terminal op=run cmd="go test ./..." cwd=~/work name=tests — start a session and run a command (requires write Grant on terminal/*).
- terminal op=send session=tests text="go test ./..." enter=true — type into another session when its line is clear and not at a password prompt (requires write Grant on terminal/*).
- terminal op=read session=tests lines=80 — read the last N lines of scrollback (own session always readable; other sessions require write Grant on terminal/*).
- terminal op=rename name=new-name — rename a session.
- terminal op=label text="Running migrations" — set or clear (empty text) a short status label under the session row.
- terminal op=focus session=tests — switch the owner's active device to another session.
- terminal op=close session=tests — ask the owner on their device to confirm closing another session (never closes your own session).`,

	"devices": `## Devices & Input (device, notify, ask)

- enter op=devices — list every open device, its terminal grid (columns x rows — format output narrowly for phones!), theme, session, and active panel.
- device op=settings action=list|get|set key=<k> value=<v> [device=<name|all>] — inspect or update device settings.
- device op=mode value=on|off|auto — toggle inline autocorrect on the active device for this session.
- device op=draft text="git status" — type a one-line draft without Enter on your own session's prompt (requires write Grant on terminal/*; refuses if the owner typed or at a password prompt).
- device op=keys keys=[{"label":"yes","send":"y+Enter"}] — add up to 4 quick-tap buttons to the phone key bar (device op=clear removes them).
- notify op=attention text="Tests pass; ready for review" (or clear=true) — flag the session row and flash the tab title when the owner is not looking at it.
- notify op=toast text="Build finished" — non-blocking banner on the owner's device.
- notify op=link url=https://... label="PR" (or copy="text" or ref="#note/...") — offer a tap-to-open link or tap-to-copy snippet.
- ask op=choice question="Deploy target?" options=["staging","prod"] / ask op=confirm question="Push tag?" — ask a blocking tap question; read with ask op=answer id=<id> wait=25 or withdraw with ask op=cancel id=<id>.`,

	"files": `## Showing Files, Diffs & Refs (show verb)

- show op=file path=internal/app/server.go line=42 end_line=60 mode=view|edit|source — open a file in the side/sheet panel without discarding unsaved edits.
- show op=diff path=internal/app/server.go — open the git diff of a modified file.
- show op=changes — open the list of modified files in the session's git repository.
- show op=folder path=internal/app — browse a folder.
- show op=output to=bottom (or find="FAIL") — scroll the terminal output or highlight a match.
- show op=text — open the plain-text scrollback view (easy copying on phones).
- show op=ref ref="#notes/general/plan.md" — when a workspace is attached, resolve and present a workspace item (#note, #doc, #issues/N, #queues/...) to the owner.
- show op=close — close the currently open side/sheet panel.`,

	"workspace": `## Attached Workspaces

When a local Veratheon workspace is attached (via VERATHEON_WORKSPACE), Veratheon automatically exposes the 12 workspace verbs alongside the 7 core multiplexer verbs:
  look, find, note, doc, source, record, comment, issue, queue, library, watch, batch

- Start with enter op=briefing to see both your terminal status block and your workspace comments/issues/queues/Conventions in one call.
- Every workspace verb supports op=help and op=help about=<op>.
- Use show op=ref ref="..." or notify op=link ref="..." to surface workspace notes, issues, or queue items directly to the owner's device.
- Workspaces live locally as single SQLite files under ~/.veratheon/ — initialize one with: veratheon workspace init <slug>.`,

	"queues": `## Issues & Queues (Workspace Mode)

When a workspace is attached:
- issue op=list / op=open / op=read / op=close manages tracked work items (#issues/N).
- queue op=list / op=add / op=take / op=finish / op=fail / op=extend manages leased work queues with automatic expiry and conflict safety.
- watch op=wait waits for new work or comments cleanly without tight polling.`,

	"limits": `## Limits & Refusal Grammar

- Labels: 1 line, <= 60 chars. Attention/toast text: 1 line, <= 200 chars. Questions: 1 line, <= 300 chars; 2–4 options <= 40 chars each; max 3 open questions per session.
- Feedback: title 1 line <= 160 chars; steps <= 2000 chars; expected/actual <= 500 chars. NEVER include project data, source code, datasets, API keys, or secrets — call feedback op=list first to avoid duplicate reports.
- Drafts: 1 line, <= 2000 chars. terminal op=send: 1 line, <= 4000 chars. Link copy: <= 4000 chars. Key bar: <= 4 keys, label <= 12 chars, visible text <= 12 chars.
- Every refusal names the exact Grant, Rule, or condition and gives a concrete next call to copy.`,
}

// GuideTopics returns the sorted list of available guide chapter names.
func GuideTopics() []string {
	out := make([]string, 0, len(guideChapters))
	for k := range guideChapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Guide returns either the full guide (topic=="") or one named chapter.
func Guide(topic string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(topic))
	if t == "" {
		order := []string{"terminals", "devices", "files", "workspace", "queues", "limits"}
		var parts []string
		parts = append(parts, "# Veratheon Agent Guide")
		for _, k := range order {
			parts = append(parts, guideChapters[k])
		}
		return strings.Join(parts, "\n\n"), nil
	}
	if ch, ok := guideChapters[t]; ok {
		return ch, nil
	}
	for k, ch := range guideChapters {
		if strings.Contains(k, t) {
			return ch, nil
		}
	}
	return "", obs.E(obs.BadRequest, fmt.Sprintf("No guide chapter %q. Available chapters: %s. Call enter op=guide topic=terminals.", topic, strings.Join(GuideTopics(), ", ")), nil)
}
