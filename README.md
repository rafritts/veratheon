# Veratheon

Self-hosted, single-binary pure-Go **tmux web UI**, mobile terminal multiplexer, and **7-verb MCP server** over Tailscale.

**[Website](https://veratheon.com)** · **[Documentation](https://veratheon.com/docs/getting-started)** · **[Architecture](docs/architecture/README.md)** · **[MCP Reference](https://veratheon.com/docs/mcp)** · **[Releases](https://github.com/rafritts/veratheon/releases)**

![Veratheon desktop web terminal multiplexer](cloud/web/public/screenshots/desktop.png)

<details>
<summary>More screenshots (Git diff &amp; file drawer, Mobile PWA)</summary>

![Veratheon terminal with live git diff and file transfer](cloud/web/public/screenshots/desktop-diff.png)

<img src="cloud/web/public/screenshots/mobile.png" alt="Veratheon mobile PWA" width="320" />

</details>

- **Web & mobile tmux terminal (PWA)** backed by real `tmux 3.4+` control mode, terminal search (`⌘F` / `Ctrl+Shift+F`), quick switcher (`⌘K` / `Ctrl+Shift+K`), live agent detection, attention cues, zero-knowledge Web Push notifications, file browser with upload/download/edit & git diffs, pasted images, direct multi-host Tailscale peering, and automatic Tailscale HTTPS (`tailscale serve`).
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
veratheon mcp setup  # optional: connect Antigravity / Claude Code / Codex / Gemini
veratheon tray on    # optional: macOS menu bar / Linux tray icon
veratheon update     # self-update to the latest verified release (or click Update in the UI)
veratheon uninstall  # cleanly stop services, undo Tailscale Serve, and remove binaries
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

Register Veratheon's built-in MCP server in your installed coding agents (Antigravity, Claude Code, Codex, Gemini CLI) with one command — no repo clone required:

```bash
veratheon mcp setup
```

Exposes the 7 core multiplexer verbs (`enter`, `terminal`, `show`, `device`, `notify`, `ask`, `feedback`) with inline `op=help`, self-teaching connect instructions, unified Grant refusals, and ground-truth status blocks.

## Architecture

For a deep dive into how Veratheon works under the hood, see **[docs/architecture/](docs/architecture/README.md)**:

- **[System Overview](docs/architecture/README.md)** — control plane vs. data plane, system diagram, directory map, and end-to-end request traces
- **[Terminal Engine & Embedded UI](docs/architecture/terminal-engine.md)** — `tmux -C` control mode, atomic seeding, multi-client resize coordination, mobile IME, scrollback, agent detection, and hardened git diffs
- **[Networking, Zero-Relay Cloud & PWA](docs/architecture/networking-and-cloud.md)** — Tailscale Serve, direct multi-host peering, RFC 8628 linking, `/app/[slug]` exact-host CSP, Supabase OIDC/MFA/RLS, and RFC 8291 Web Push
- **[7-Verb MCP Server](docs/architecture/mcp-server.md)** — Streamable HTTP + stdio bridge, human-only Grant switches, typing safety interlocks, and end-to-end `ask` flow
- **[Security Model & Operations](docs/architecture/security-and-ops.md)** — defense-in-depth matrix, token taxonomy, atomic self-updater, SLSA attestations, tray companion, and AST guard tests
- **[Design Decisions & Tradeoffs](docs/architecture/design-decisions.md)** — architectural tradeoffs (ADRs), cost/scaling math, and known limitations

## Development

```bash
make check                   # gofmt, go vet, 500-line file gate, all Go & theme & guard tests
make build                   # bin/veratheon + bin/veratheon-tray (-trimpath)
make sync-cloud              # sync embedded web/assets -> cloud/web/public/mux + mux-template.ts
make release VERSION=v0.1.0  # verify clean main + tag + trigger GitHub Actions attested release
```

## License

Elastic License 2.0 (ELv2) — see [LICENSE](LICENSE). Free to self-host, inspect, and modify; offering this software as a hosted/managed third-party service is not allowed under ELv2.
