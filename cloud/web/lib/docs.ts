export interface DocPage {
  slug: string;
  title: string;
  shortTitle: string;
  description: string;
  section: 'Start' | 'Reference' | 'Trust';
  updatedAt: string;
  markdown: string;
}

export const DOC_SECTIONS: Array<DocPage['section']> = ['Start', 'Reference', 'Trust'];

export const DOCS: DocPage[] = [
  {
    slug: 'getting-started',
    title: 'Getting Started',
    shortTitle: 'Quickstart',
    description: 'Install Veratheon on macOS or Linux, start the server, and open your terminals from any device.',
    section: 'Start',
    updatedAt: '2026-12-28',
    markdown: `# Getting Started with Veratheon

Veratheon is a self-hosted terminal multiplexer and MCP server compiled into a single pure-Go binary.

- **Default port:** \`8372\` (\`VERA\` on a phone keypad)
- **Config directory:** \`~/.veratheon/\`
- **License:** Elastic License 2.0 (ELv2)
- **Privacy model:** BYOS / BYOK — your terminal I/O, tmux scrollback, files, and LLM subscriptions never leave your machine.

## 1. Prerequisites

- **macOS** (Apple Silicon or Intel) or **Linux** (x86_64 / arm64)
- **tmux 3.4+** (\`brew install tmux\` on macOS, \`sudo apt install tmux\` on Debian/Ubuntu)
- **Tailscale** installed and signed in (\`https://tailscale.com/download\`, \`tailscale up\`) with MagicDNS and HTTPS certificates enabled on your tailnet — required so remote shell access is encrypted end-to-end over your private WireGuard network

## 2. Install

Download and verify the latest prebuilt release (\`veratheon\` and \`veratheon-tray\` — no Go toolchain required):

\`\`\`sh
curl -fsSL https://veratheon.com/install | sh
\`\`\`

The installer downloads the matching macOS/Linux tarball from [GitHub Releases](https://github.com/rafritts/veratheon/releases), verifies its SHA-256 checksum before unpacking, installs to \`~/.local/bin\`, and configures \`launchd\` (macOS) or \`systemd --user\` (Linux).

- **Pin a specific version:** \`curl -fsSL https://veratheon.com/install | VERATHEON_VERSION=v0.1.8 sh\`
- **Verify SLSA build provenance** (if you have GitHub CLI):
  \`\`\`sh
  gh attestation verify ~/.local/bin/veratheon --repo rafritts/veratheon
  \`\`\`
- **Or build from source** (requires Go 1.27+):
  \`\`\`sh
  git clone https://github.com/rafritts/veratheon.git
  cd veratheon
  make build
  make install
  \`\`\`

Verify the binary is on your \`PATH\`:

\`\`\`sh
veratheon version
\`\`\`

## 3. Start the server

Start Veratheon as a background service (\`launchd\` on macOS, \`systemd --user\` on Linux). On startup, Veratheon verifies Tailscale is running and automatically configures \`tailscale serve\` on port \`8372\`:

\`\`\`sh
veratheon start
veratheon status
\`\`\`

To run in the foreground instead (useful while testing):

\`\`\`sh
veratheon serve
\`\`\`

Open the printed Tailscale HTTPS address (\`https://<host>.<tailnet>.ts.net:8372\`) from any device on your tailnet — or \`http://127.0.0.1:8372\` locally. Any existing or newly created tmux sessions appear immediately with live WebSocket streaming, agent detection (Claude Code, Codex, Antigravity, and more), file browsing, and git diffs.

## 4. Enable the menu bar / tray icon (optional)

On macOS or desktop Linux, add the Veratheon icon to your menu bar or system tray for one-click status, attention indicators, and quick open:

\`\`\`sh
veratheon tray on
\`\`\`

## 5. Link to veratheon.com (optional)

If you want one bookmark (\`https://veratheon.com/app/<hostname>\`) across all your devices:

\`\`\`sh
veratheon link
\`\`\`

This runs an OAuth device-code flow in your browser and saves a host token to \`~/.veratheon/cloud.json\` (mode \`0600\`). Veratheon Cloud acts strictly as a lightweight machine directory — your browser still connects directly to your machine over Tailscale HTTPS.

## 6. Updating Veratheon

Updates are one command (or one click in the web UI):

\`\`\`sh
veratheon update          # downloads latest verified release & restarts the server
veratheon update --check  # check if a newer release is available
\`\`\`

You can also update any connected machine directly from the browser via the **Update** pill in the sidebar footer, **Settings → Hosts**, or the **Server** page. Every update verifies the SHA-256 checksum against GitHub Releases, smoke-checks the binary before swapping it atomically, and keeps your tmux sessions alive across the restart.

> Next: configure [Remote Access & Tailscale](/docs/remote-access) or connect your coding agents with the [Multiplexer MCP Server](/docs/mcp).`,
  },
  {
    slug: 'remote-access',
    title: 'Remote Access & Tailscale',
    shortTitle: 'Remote Access',
    description: 'Access your hosts from any browser at veratheon.com/app/[hostname] with zero proxying.',
    section: 'Start',
    updatedAt: '2026-12-31',
    markdown: `# Remote Access & Tailscale

Veratheon never proxies your terminal traffic through cloud servers. Instead, your browser connects directly to your host over Tailscale HTTPS (\`https://<host>.<tailnet>.ts.net:8372\`) and WebSockets (\`wss://...\`).

You can open a host either:
1. **Via Veratheon Cloud:** \`https://veratheon.com/app/<hostname>\` (one consistent URL across all your machines)
2. **Directly:** \`https://<host>.<tailnet>.ts.net:8372\` (works with zero cloud account)

## Automatic Tailscale Serve

Tailscale is a core requirement of Veratheon — remote shell access should always ride on private WireGuard encryption with real machine identity, never an open public port.

When you run \`veratheon start\` or \`veratheon serve\`, Veratheon automatically:
1. Checks that the system Tailscale client is installed, running, and signed in with MagicDNS enabled.
2. Checks \`tailscale serve status --json\` to see if port \`8372\` is already published.
3. If not yet published, runs \`tailscale serve --bg --https=8372 http://127.0.0.1:8372\` for you automatically.

Confirm reachability at any time:

\`\`\`sh
veratheon status
\`\`\`

Look for \`Reach: serve (https://<your-host>.<tailnet>.ts.net:8372)\`.

> Make sure **MagicDNS** and **HTTPS Certificates** are turned on in your [Tailscale DNS settings](https://login.tailscale.com/admin/dns). On Linux, if Tailscale asks for elevated operator access, run \`sudo tailscale set --operator=$USER\` once.

## How veratheon.com/app/[hostname] works

When you open \`https://veratheon.com/app/my-mac-mini\`:

1. \`veratheon.com\` checks your signed-in session and looks up your linked machines scoped strictly to your account via Postgres RLS.
2. \`veratheon.com\` serves the static multiplexer shell (\`/mux/*\`) with a strict \`Content-Security-Policy\` locked to \`'self'\` plus your linked hosts' HTTPS/WSS origins, along with each host's private \`browser_token\`.
3. Your browser opens \`fetch\` and \`wss://\` connections **directly** to each linked host (never relaying one machine's sessions through another), presenting each host's \`X-Veratheon-Token\` header (and exchanging it for a short-lived single-use \`POST /api/ws-ticket\` ticket before opening WebSockets).
4. Each host validates the \`Origin\` and constant-time compares its token against \`~/.veratheon/cloud.json\`. No terminal bytes, files, or keystrokes ever pass through Vercel or Supabase.

## Chrome's "Local Network Access" prompt

The first time you open \`https://veratheon.com/app/<hostname>\` in Chrome, Brave, or Edge, the browser shows:

> **veratheon.com is asking you to: Access other devices on your local network**

This happens because \`veratheon.com\` is a public IP while your Tailscale host resolves to \`100.64.0.0/10\` (CGNAT / private space). Set **"Remember my decision"** to permanent / always and click **Allow**. This is a one-time per-browser permission and confirms that traffic is going directly to your private Tailscale host rather than a cloud relay.

## Multi-host peering

Every machine you link via \`veratheon link\` connects directly and independently from your browser on \`veratheon.com\`, so one machine going offline never affects another. Unlinked machines running Veratheon on your tailnet are still discovered automatically and flagged with a one-click **Link** button so you can add them to your account.`,
  },
  {
    slug: 'mcp',
    title: 'Multiplexer MCP Server',
    shortTitle: 'MCP Server',
    description: 'Give Claude Code, Codex, and Antigravity direct control over sessions, files, device UI, and notifications.',
    section: 'Reference',
    updatedAt: '2026-12-28',
    markdown: `# Multiplexer MCP Server

Veratheon ships a lean 7-verb Model Context Protocol (MCP) server that gives AI coding agents structured control over your terminal multiplexer, open devices, files, diffs, and owner notifications.

## One-command setup (recommended)

No repo clone or hand-editing required — everything is baked into the \`veratheon\` binary. Run:

\`\`\`sh
veratheon mcp setup
\`\`\`

This auto-detects installed coding agents on the machine (**Antigravity CLI**, **Claude Code**, **Codex CLI**, and **Gemini CLI**) and registers your resolved \`~/.local/bin/veratheon mcp\` binary in each client's global config file. Start a new agent session and Veratheon's 7 tools + self-teaching instructions appear automatically in every workspace.

Check or remove registrations anytime:

\`\`\`sh
veratheon mcp status
veratheon mcp remove
\`\`\`

## Transports

| Transport | Endpoint / Command | Auth |
| --- | --- | --- |
| **stdio** (recommended for local CLIs) | \`~/.local/bin/veratheon mcp\` | Reads \`~/.veratheon/agent.json\` automatically |
| **Streamable HTTP** | \`http://127.0.0.1:8372/mcp\` | \`Authorization: Bearer <token>\` from \`~/.veratheon/agent.json\` |

### Manual client config paths

| Client | Config file |
| --- | --- |
| **Antigravity CLI** | \`~/.gemini/config/mcp_config.json\` |
| **Claude Code** | \`~/.claude.json\` (or \`claude mcp add -s user veratheon -- ~/.local/bin/veratheon mcp\`) |
| **Codex CLI** | \`~/.codex/config.toml\` (\`[mcp_servers.veratheon]\`) |
| **Gemini CLI** | \`~/.gemini/settings.json\` |

\`\`\`json
{
  "mcpServers": {
    "veratheon": {
      "command": "/Users/<you>/.local/bin/veratheon",
      "args": ["mcp"]
    }
  }
}
\`\`\`

### Streamable HTTP config

Read the host token from \`~/.veratheon/agent.json\` and point your HTTP MCP client at:

\`\`\`text
http://127.0.0.1:8372/mcp
\`\`\`

## The 7 multiplexer verbs

Every verb accepts \`op=\` plus \`op: "help"\` (or \`op: "help", about: "<op>"\`) for concise inline documentation.

| Verb | Operations | Purpose |
| --- | --- | --- |
| \`enter\` | \`briefing\`, \`status\`, \`guide\`, \`devices\`, \`help\` | Orient the agent: current session state, chaptered guide, or open devices and viewport grids. |
| \`terminal\` | \`list\`, \`new\`, \`run\`, \`send\`, \`read\`, \`rename\`, \`label\`, \`focus\`, \`close\`, \`help\` | Create, inspect, label, focus, and interact with tmux sessions on this host. |
| \`show\` | \`file\`, \`diff\`, \`changes\`, \`folder\`, \`output\`, \`text\`, \`close\`, \`help\` | Open a file (at a specific line range), git diff, modified files list, folder, or plain-text scrollback on the owner's device without discarding unsaved edits. |
| \`device\` | \`settings\`, \`mode\`, \`draft\`, \`keys\`, \`clear\`, \`help\` | Read/update device settings, autocorrect mode, one-line prompt draft, and custom mobile key bar buttons. |
| \`notify\` | \`attention\`, \`toast\`, \`link\`, \`help\` | Flag a session as waiting for the owner, display a toast banner, or surface a tap-to-open link or copyable snippet. |
| \`ask\` | \`choice\`, \`confirm\`, \`answer\`, \`cancel\`, \`help\` | Show a blocking tap question (multiple choice or confirm) on the owner's device and wait for the answer. |
| \`feedback\` | \`list\`, \`create\`, \`help\` | Report a Veratheon bug or friction (fire-and-forget) with duplicate checks and strict redaction against project data or secrets. |

## Built-in MCP Resources

Agents can read Veratheon's full reference manual directly via MCP resources or \`enter op=guide\`:

- \`veratheon://guide\` — complete agent guide
- \`veratheon://guide/<topic>\` — focused chapters (\`terminals\`, \`devices\`, \`files\`, \`limits\`)

## Enabling agent terminal actions

In the Veratheon web UI under **Settings → Agents**, you can toggle:
- **Let agents control this app:** Allow agents to use \`show\`, \`notify\`, \`ask\`, and \`device\` UI actions.
- **Let agents type in my terminals:** Grant agents write access for \`terminal run\`, \`terminal send\`, \`device draft\`, and reading/searching other sessions.`,
  },
  {
    slug: 'cli',
    title: 'CLI & Configuration',
    shortTitle: 'CLI Reference',
    description: 'Every veratheon subcommand, environment variable, companion binary, and ~/.veratheon file.',
    section: 'Reference',
    updatedAt: '2026-12-28',
    markdown: `# CLI & Configuration Reference

Installing Veratheon provides two binaries:

- \`veratheon\` — main server, CLI, and MCP stdio bridge
- \`veratheon-tray\` — native macOS menu bar / Linux system tray app

## Subcommands

| Command | Description |
| --- | --- |
| \`veratheon serve [--port 8372]\` | Run the HTTP/WS/MCP server in the foreground. |
| \`veratheon start\` | Start Veratheon as a background service (\`launchd\` on macOS, \`systemd\` on Linux). |
| \`veratheon stop\` | Stop the background server. |
| \`veratheon restart\` | Restart the background server. |
| \`veratheon status\` | Show server status, MCP endpoint, host ID, session count, Tailscale reachability, cloud link, and tray state. |
| \`veratheon logs [-f] [-n 100]\` | Print or follow recent server logs. |
| \`veratheon link\` | Link this host to \`https://veratheon.com\` via OAuth device code. |
| \`veratheon unlink\` | Revoke the host token on \`veratheon.com\` and delete \`~/.veratheon/cloud.json\`. |
| \`veratheon mcp setup [clients...]\` | Auto-register Veratheon MCP in Antigravity, Claude Code, Codex, and Gemini CLI. |
| \`veratheon mcp [status\\|remove]\` | Inspect or remove agent MCP registrations (or run the stdio bridge when piped). |
| \`veratheon update [--check]\` | Download the latest SHA-256 verified release, install atomically, and restart the running server. |
| \`veratheon tray [on\\|off\\|status]\` | Manage the native macOS menu bar / Linux tray helper. |
| \`veratheon uninstall [--purge]\` | Stop services, remove units/Tailscale Serve/MCP entries, and delete binaries (leaves tmux sessions intact). |
| \`veratheon version\` | Print binary version and build metadata. |

## \`veratheon serve\` flags

| Flag | Default | Description |
| --- | --- | --- |
| \`--port\` | \`8372\` | Loopback TCP port to listen on (\`0\` for ephemeral). |
| \`--peer-port\` | \`8372\` | Port that tailnet peers listen on. |
| \`--config-dir\` | \`~/.veratheon\` | Directory for host identity, keys, and settings. |
| \`--tmux-socket\` | *(default socket)* | Private tmux server socket (\`tmux -L\`). |
| \`--tag\` | \`main\` | Session ownership tag. |

## Environment variables

| Variable | Purpose |
| --- | --- |
| \`VERATHEON_PORT\` | Override the default \`8372\` server port. |
| \`VERATHEON_PEER_PORT\` | Port that tailnet peers listen on (defaults to \`8372\`). |
| \`VERATHEON_HOME\` | Override the \`~/.veratheon\` config directory (takes precedence over \`VERATHEON_CONFIG_DIR\`). |
| \`VERATHEON_CONFIG_DIR\` | Fallback override for \`~/.veratheon\` if \`VERATHEON_HOME\` is unset. |
| \`VERATHEON_CLOUD_URL\` | Override the control plane URL (default \`https://veratheon.com\`). |
| \`VERATHEON_SESSION\` | Target tmux session ID for MCP calls (auto-detected inside tmux). |
| \`VERATHEON_TMUX_SOCKET\` | Default tmux \`-L\` socket name. |
| \`VERATHEON_TAG\` | Session ownership tag (default \`main\`). |
| \`VERATHEON_HOSTS\` | Comma-separated extra allowed \`Host\` header values. |
| \`VERATHEON_PEERS_FIXED\` | Comma-separated static peer origins (disables Tailscale peer discovery). |

## Files in \`~/.veratheon/\`

| File | Mode | Contents |
| --- | --- | --- |
| \`host.json\` | \`0600\` | Persistent host ID, display name, and accent color. |
| \`agent.json\` | \`0600\` | Local port and bearer token for \`POST /mcp\` and \`veratheon mcp\`. |
| \`cloud.json\` | \`0600\` | Control plane URL, host sync token, and per-host \`browserToken\` (created by \`veratheon link\`, removed by \`veratheon unlink\`). |
| \`device-settings.json\` | \`0600\` | Per-device UI preferences (theme, font, key bar, sidebar width). |
| \`server.log\` | \`0600\` | Background server output (read by \`veratheon logs\`). |`,
  },
  {
    slug: 'security',
    title: 'Privacy, Security & License',
    shortTitle: 'Privacy & License',
    description: 'Zero-knowledge data boundary, three-layer host authentication, BYOS/BYOK, and Elastic License 2.0.',
    section: 'Trust',
    updatedAt: '2026-12-28',
    markdown: `# Privacy, Security & License

Veratheon is built on a strict **zero-knowledge control plane** model: the cloud layer helps you find and open your machines, while all actual work stays exclusively on your hardware.

## Data boundary

| Data | Stays on your machine | Sent to veratheon.com (only if you run \`veratheon link\`) |
| --- | --- | --- |
| Terminal I/O & keystrokes | **Yes (100%)** | Never |
| tmux scrollback & session output | **Yes (100%)** | Never |
| Local files, git diffs & pasted images | **Yes (100%)** | Never |
| LLM CLI subscriptions & API keys (BYOS/BYOK) | **Yes (100%)** | Never |
| Machine name, slug, color, OS, build ID, Tailscale HTTPS origin | Yes | Yes (metadata only, synced on startup/changes) |
| Per-host \`browser_token\` (server-verified, column-restricted) | Yes (\`~/.veratheon/cloud.json\`) | Yes (readable only by your authenticated account) |

If you never run \`veratheon link\` (and never invoke the \`feedback\` MCP verb), the binary makes **zero** outbound requests to \`veratheon.com\`. When an agent calls \`feedback\`, it is strictly instructed never to send project data, source code, datasets, or secrets, and both client and server reject credential patterns automatically.

## How \`veratheon.com/app/[slug]\` is authenticated

Opening \`https://veratheon.com/app/<slug>\` is protected by three independent layers:

1. **Account Auth, Optional Authenticator 2FA & Per-User Slug Scope:** Unauthenticated requests immediately redirect to \`/auth\`. When you enable TOTP two-factor authentication (Google Authenticator, 1Password, Apple Passwords, or Authy) under **Security** (\`/app/security\`), new browser sessions must complete an \`aal2\` 6-digit check before opening machines, approving \`veratheon link\` codes, or deleting hosts. Eight hashed one-time backup recovery codes are generated at enrollment so a lost phone never permanently locks you out. Signed-in requests query \`WHERE user_id = auth.uid() AND slug = <slug>\` and send \`Cache-Control: no-store, private\`.
2. **Postgres Row Level Security (RLS):** Every table in Supabase enforces \`auth.uid() = user_id\` at the database engine level, and restrictive \`aal2\` policies refuse access to \`hosts\` and \`profiles\` when an enrolled MFA factor has not been verified in the current session.
3. **Tailscale WireGuard + Constant-Time Capability Token:** Your host only listens on \`127.0.0.1:8372\` and your private Tailscale interface. Requests arriving with \`Origin: https://veratheon.com\` are rejected with \`403 Forbidden\` unless they present the 256-bit random \`vth_brw_...\` token stored in \`~/.veratheon/cloud.json\`, verified with constant-time comparison. Unlinked hosts reject all cross-origin cloud requests unconditionally.

Running \`veratheon unlink\` immediately revokes the cloud token and removes \`~/.veratheon/cloud.json\`; within 2 seconds the host stops trusting \`https://veratheon.com\`.

## Local host hardening

- **Host header validation:** Refuses requests with unexpected \`Host\` headers (DNS rebinding protection).
- **Origin & \`Sec-Fetch-Site\` validation:** Refuses cross-origin requests from untrusted sites; mutating API calls without a valid \`Origin\` are rejected.
- **Per-response CSP:** Locks \`script-src 'self'\`, \`frame-ancestors 'none'\`, and restricts \`connect-src\` strictly to self and verified origins.

## License: Elastic License 2.0 (ELv2)

Veratheon is source-available under the **Elastic License 2.0 (ELv2)**.

In plain English:
- **You CAN** use Veratheon for free (personally or commercially inside your company), read and modify the source code, self-host it on as many machines as you own, and contribute patches.
- **You CANNOT** offer Veratheon as a third-party hosted/managed cloud SaaS product, circumvent license-key/feature checks, or remove copyright/license notices.

See the verbatim [LICENSE](https://github.com/rafritts/veratheon/blob/main/LICENSE) file in the repository for the exact legal terms.`,
  },
  {
    slug: 'faq',
    title: 'Frequently Asked Questions',
    shortTitle: 'FAQ',
    description: 'Straight answers on Local Network Access, privacy, BYOS/BYOK, Tailscale, licensing, and roadmap.',
    section: 'Trust',
    updatedAt: '2026-12-28',
    markdown: `# Frequently Asked Questions

## Why did Chrome ask to "Access other devices on your local network"?

When you open \`https://veratheon.com/app/<hostname>\`, \`veratheon.com\` is served from a public IP while your browser opens a direct WebSocket to your Tailscale machine (\`100.64.x.x\`), which Chromium classifies as a private/local address.

Chrome asks once so random websites can't probe your home router or local services. Set the dropdown to permanent / always and click **Allow**. That prompt is actually proof that your terminal bytes go straight to your own machine and are never proxied through Vercel.

If you open your host directly at \`https://<host>.<tailnet>.ts.net:8372\`, the page and API are same-origin so the prompt never appears.

## Do I need a veratheon.com account to use Veratheon?

No. The self-hosted binary works 100% offline and standalone on \`http://127.0.0.1:8372\` or your direct Tailscale URL without ever running \`veratheon link\`. Linking to \`veratheon.com\` is completely optional and only adds a synced machine list and clean \`veratheon.com/app/<hostname>\` bookmarks.

## Does Veratheon see my terminal output, files, or LLM keys?

No. Terminal streams, scrollback, files, git diffs, and your Claude/Codex/Antigravity credentials stay exclusively on your hardware. Even when linked via \`veratheon link\`, only lightweight host metadata (name, color, OS, build, Tailscale origin, and a server-verified, column-restricted browser token) is stored.

## How does BYOS / BYOK work?

Veratheon does not sell or proxy LLM tokens. You run your own CLI subscriptions (Claude Code, Codex, Antigravity, Gemini CLI, etc.) or API keys directly inside tmux sessions on your own machines. Veratheon gives those agents a calm web/mobile multiplexer and a 7-verb MCP toolbox without ever sitting in the middle of your model billing.

## Why does Veratheon default to port 8372?

\`8372\` spells **VERA** on a telephone keypad. You can change it anytime with \`veratheon serve --port <n>\` or \`VERATHEON_PORT=<n>\`.

## Why is Tailscale required?

Remote shell access to your machines is too important to leave to ad-hoc port forwarding or unencrypted LAN servers. Requiring the system Tailscale client gives every Veratheon host private WireGuard encryption, automatic HTTPS certificates, single-identity multi-host discovery, and native Tailscale SSH — and \`veratheon start\` configures \`tailscale serve\` automatically so you don't have to manage networking plumbing yourself.

## Can I guess someone else's \`veratheon.com/app/[slug]\` URL?

No. Slugs are scoped per user (\`(user_id, slug)\`), protected by Supabase Auth + Postgres RLS, and your host independently requires both Tailscale network membership and its secret per-host \`vth_brw_...\` capability token.

## Will there be a hosted cloud version?

Yes — a planned paid tier will run the exact same Veratheon binary on isolated cloud machines (so you don't need to maintain your own always-on Mac mini or Linux box), while keeping the same BYOS/BYOK and zero-knowledge privacy model. The self-hosted source-available binary remains free to run on your own hardware under ELv2.`,
  },
];

export function getDoc(slug: string): DocPage | undefined {
  return DOCS.find((d) => d.slug === slug);
}

export function docToLLMMarkdown(doc: DocPage): string {
  return `<!-- Source: https://veratheon.com/docs/${doc.slug} -->\n\n${doc.markdown.trim()}\n`;
}

export function buildLlmsTxt(): string {
  const lines: string[] = [
    '# Veratheon',
    '',
    '> Veratheon is a self-hosted, single-binary pure-Go terminal multiplexer and 7-verb MCP server (ELv2, BYOS/BYOK, zero-knowledge control plane).',
    '',
    '## Docs',
    '',
  ];
  for (const doc of DOCS) {
    lines.push(`- [${doc.title}](https://veratheon.com/docs/${doc.slug}.md): ${doc.description}`);
  }
  lines.push(
    '',
    '## Quick Links',
    '',
    '- Website: https://veratheon.com',
    '- Install script: https://veratheon.com/install',
    '- Machines dashboard: https://veratheon.com/app',
    '- Source: https://github.com/rafritts/veratheon',
    '',
  );
  return lines.join('\n');
}
