# Veratheon

Self-hostable, single-binary pure-Go terminal multiplexer, local SQLite workspace engine, and unified MCP server.

- **Phone-first web terminal** backed by tmux 3.4+ control mode, live agent detection, attention cues, Web Push notifications, file/diff viewer & editor, pasted images, multi-host peers/relay, and automatic Tailscale HTTPS (`tailscale serve`).
- **Embedded local Veratheon workspace engine** (`~/.veratheon/`): single-SQLite workspaces with full-text search, notes, docs, records, comments, issues, queues, and Rules — dormant until you attach a workspace, with zero cloud services required.
- **One unified MCP server** (`veratheon mcp` over stdio + `POST /mcp` over Streamable HTTP): 7 core multiplexer verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`), dynamically expanding with all Veratheon workspace verbs whenever a workspace is attached.
- **Veratheon brand**: 3:2 five-slanted-stripe flag mark, `#101010` dark and `#F5F2EC` light grounds, flat stripe accents, WCAG AA verified across all UI surfaces, syntax tokens, and all 16 ANSI colors.

## Prerequisites

- **macOS** or **Linux**
- **tmux 3.4+**
- **Tailscale** installed and signed in (`tailscale up`) with MagicDNS & HTTPS enabled

## Quick start

```bash
make build
./bin/veratheon serve
# Auto-configures `tailscale serve` and prints your Tailscale HTTPS URL + http://127.0.0.1:8372
```

Or install as a user service (`launchd` on macOS, `systemd --user` on Linux):

```bash
make install
veratheon start      # verifies Tailscale & auto-publishes HTTPS on :8372
veratheon status
```

## Unified MCP server

Point Claude Code, Codex, Gemini CLI, or any MCP client at:

```bash
veratheon mcp
```

- **Default (multiplexer-only):** exposes only the 7 core verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`) with unified Grant refusals and ground-truth status blocks.
- **With a local workspace attached:**
  ```bash
  veratheon workspace init my-project "My Project"
  export VERATHEON_WORKSPACE=my-project
  ```
  Automatically exposes Veratheon's 12 workspace verbs (`look`, `find`, `note`, `doc`, `source`, `record`, `comment`, `issue`, `queue`, `library`, `watch`, `batch`) alongside the 7 core verbs, plus cross-domain bridges (`enter op=briefing`, `show op=ref`, `notify op=link ref=...`).

## Development

```bash
make check       # gofmt, go vet, 500-line file gate, all Go & theme & guard tests
make build       # bin/veratheon + bin/vthlog + bin/veratheon-tray
make sync-cloud  # sync embedded web/assets -> cloud/web/public/mux + mux-template.ts
```

## License

Elastic License 2.0 (ELv2) — see [LICENSE](LICENSE). Free to self-host, inspect, and modify; offering this software as a hosted/managed third-party service is not allowed under ELv2.
