# Veratheon

Self-hostable, single-binary pure-Go terminal multiplexer and MCP server.

- **Phone-first web terminal** backed by tmux 3.4+ control mode, live agent detection, attention cues, Web Push notifications, file/diff viewer & editor, pasted images, multi-host peers/relay, and automatic Tailscale HTTPS (`tailscale serve`).
- **Multiplexer MCP server** (`veratheon mcp` over stdio + `POST /mcp` over Streamable HTTP): 7 core multiplexer verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`) with explicit terminal write Grants and ground-truth status blocks.
- **Veratheon brand**: 3:2 five-slanted-stripe flag mark, `#101010` dark and `#F5F2EC` light grounds, flat stripe accents, WCAG AA verified across all UI surfaces, syntax tokens, and all 16 ANSI colors.

## Prerequisites

- **macOS** or **Linux**
- **tmux 3.4+**
- **Tailscale** installed and signed in (`tailscale up`) with MagicDNS & HTTPS enabled

## Quick start

Install the latest prebuilt release (verifies SHA-256 checksum, installs `veratheon` + `veratheon-tray`, and sets up `launchd` / `systemd --user` — no Go required):

```bash
curl -fsSL https://veratheon.com/install | sh
veratheon start      # verifies Tailscale & auto-publishes HTTPS on :8372
veratheon link       # optional: link this machine to veratheon.com
veratheon tray on    # optional: macOS menu bar / Linux tray icon
```

Verify SLSA build provenance on any installed release binary:

```bash
gh attestation verify ~/.local/bin/veratheon --repo rafritts/veratheon
```

Or build from source (Go 1.27+):

```bash
make build
make install
```

## Multiplexer MCP server

Point Claude Code, Codex, Gemini CLI, Antigravity, Grok, or any MCP client at:

```bash
veratheon mcp
```

Exposes the 7 core multiplexer verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`) with unified Grant refusals and ground-truth status blocks.

## Development

```bash
make check                   # gofmt, go vet, 500-line file gate, all Go & theme & guard tests
make build                   # bin/veratheon + bin/veratheon-tray (-trimpath)
make sync-cloud              # sync embedded web/assets -> cloud/web/public/mux + mux-template.ts
make release VERSION=v0.1.0  # verify clean main + tag + trigger GitHub Actions attested release
```

## License

Elastic License 2.0 (ELv2) — see [LICENSE](LICENSE). Free to self-host, inspect, and modify; offering this software as a hosted/managed third-party service is not allowed under ELv2.
