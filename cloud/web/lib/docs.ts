export interface DocPage {
  slug: string;
  title: string;
  shortTitle: string;
  description: string;
  section: 'Start' | 'Reference' | 'Trust';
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
    markdown: `# Getting Started with Veratheon

Veratheon is a self-hosted terminal multiplexer, local SQLite workspace engine, and unified MCP server compiled into a single pure-Go binary.

- **Default port:** \`8372\` (\`VERA\` on a phone keypad)
- **Config & data directory:** \`~/.veratheon/\`
- **License:** Elastic License 2.0 (ELv2)
- **Privacy model:** BYOS / BYOK — your terminal I/O, tmux scrollback, files, SQLite workspaces, and LLM subscriptions never leave your machine.

## 1. Prerequisites

- **macOS** (Apple Silicon or Intel) or **Linux** (x86_64 / arm64)
- **tmux 3.4+** (\`brew install tmux\` on macOS, \`sudo apt install tmux\` on Debian/Ubuntu)
- **Tailscale** installed and signed in (\`https://tailscale.com/download\`, \`tailscale up\`) with MagicDNS and HTTPS certificates enabled on your tailnet — required so remote shell access is encrypted end-to-end over your private WireGuard network

## 2. Install

Install \`veratheon\`, \`veratheon-tray\`, and \`vthlog\`:

\`\`\`sh
curl -fsSL https://veratheon.com/install | sh
\`\`\`

Or build directly from source (requires Go 1.27+):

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

On macOS or desktop Linux, add the monochrome Veratheon flag icon to your menu bar for one-click status, attention indicators, and quick open:

\`\`\`sh
veratheon tray on
\`\`\`

## 5. Link to veratheon.com (optional)

If you want one bookmark (\`https://veratheon.com/app/<hostname>\`) across all your devices:

\`\`\`sh
veratheon login
\`\`\`

This runs an OAuth device-code flow in your browser and saves a host token to \`~/.veratheon/cloud.json\` (mode \`0600\`). Veratheon Cloud acts strictly as a lightweight machine directory — your browser still connects directly to your machine over Tailscale HTTPS.

> Next: configure [Remote Access & Tailscale](/docs/remote-access) or connect your coding agents with the [Unified MCP Server](/docs/mcp).`,
  },
  {
    slug: 'remote-access',
    title: 'Remote Access & Tailscale',
    shortTitle: 'Remote Access',
    description: 'Access your hosts from any browser at veratheon.com/app/[hostname] with zero proxying.',
    section: 'Start',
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

When you open \`https://veratheon.com/app/ryans-mac-mini\`:

1. \`veratheon.com\` checks your signed-in session and looks up \`ryans-mac-mini\` scoped strictly to your account via Postgres RLS.
2. \`veratheon.com\` serves the static multiplexer shell (\`/mux/*\`) with a strict \`Content-Security-Policy\` locked to \`'self'\` plus your host's HTTPS/WSS origin, along with your host's private per-host \`browser_token\`.
3. Your browser opens \`fetch\` and \`wss://\` connections **directly** to \`https://ryans-mac-mini.<tailnet>.ts.net:8372\`, presenting \`X-Veratheon-Token\` (or \`?token=\` on WebSockets).
4. Your host validates the \`Origin\` and constant-time compares the token against \`~/.veratheon/cloud.json\`. No terminal bytes, files, or keystrokes ever pass through Vercel or Supabase.

## Chrome's "Local Network Access" prompt

The first time you open \`https://veratheon.com/app/<hostname>\` in Chrome, Brave, or Edge, the browser shows:

> **veratheon.com is asking you to: Access other devices on your local network**

This happens because \`veratheon.com\` is a public IP while your Tailscale host resolves to \`100.64.0.0/10\` (CGNAT / private space). Set **"Remember my decision"** to permanent / always and click **Allow**. This is a one-time per-browser permission and confirms that traffic is going directly to your private Tailscale host rather than a cloud relay.

## Multi-host peering

When multiple machines on your tailnet run Veratheon on the same port (\`8372\`), they discover each other automatically. You can view and switch sessions across all your machines from one tab — or add/hide peers in **Settings → Hosts**.`,
  },
  {
    slug: 'mcp',
    title: 'Unified MCP Server',
    shortTitle: 'Unified MCP',
    description: 'Give Claude Code, Codex, and Antigravity direct control over sessions, device UI, notifications, and local workspaces.',
    section: 'Reference',
    markdown: `# Unified MCP Server

Veratheon ships a single cohesive Model Context Protocol (MCP) server that gives AI coding agents reliable, structured control over your terminal multiplexer and — when a local workspace is attached — your persistent SQLite workspace.

## Transports

| Transport | Endpoint / Command | Auth |
| --- | --- | --- |
| **stdio** (recommended for local CLIs) | \`veratheon mcp\` | Reads \`~/.veratheon/agent.json\` automatically |
| **Streamable HTTP** | \`http://127.0.0.1:8372/mcp\` | \`Authorization: Bearer <token>\` from \`~/.veratheon/agent.json\` |

### Claude Code / Codex / Antigravity config (stdio)

Add Veratheon to your MCP client configuration:

\`\`\`json
{
  "mcpServers": {
    "veratheon": {
      "command": "veratheon",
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

## Progressive disclosure: 7 core verbs + 12 workspace verbs

By default, an agent sees **only the 7 core multiplexer verbs** so its tool context stays lean and focused. When \`VERATHEON_WORKSPACE=<slug>\` is set in the session environment, Veratheon automatically exposes **12 additional workspace verbs** in the same MCP session.

### Core multiplexer verbs (always available)

| Verb | Operations | Purpose |
| --- | --- | --- |
| \`enter\` | \`briefing\`, \`status\`, \`guide\`, \`devices\`, \`help\` | Orient the agent: unified status block, chaptered guide, or open devices. |
| \`terminal\` | \`list\`, \`new\`, \`run\`, \`send\`, \`read\`, \`rename\`, \`label\`, \`focus\`, \`close\`, \`help\` | Create, inspect, label, focus, and interact with tmux sessions on this host. |
| \`show\` | \`file\`, \`diff\`, \`changes\`, \`folder\`, \`output\`, \`text\`, \`ref\`, \`close\`, \`help\` | Open a file (at a specific line range), git diff, folder, or workspace \`#ref\` on the owner's device without discarding unsaved edits. |
| \`device\` | \`settings\`, \`mode\`, \`draft\`, \`keys\`, \`clear\`, \`help\` | Read/update device settings, autocorrect mode, prompt draft, and custom mobile key bar buttons. |
| \`notify\` | \`attention\`, \`toast\`, \`link\`, \`help\` | Flag a session as waiting for the owner, display a toast banner, or surface a tap-to-open link or copyable snippet. |
| \`ask\` | \`choice\`, \`confirm\`, \`answer\`, \`cancel\`, \`help\` | Show a blocking tap question (multiple choice or confirm) on the owner's device and wait for the answer (up to 110s). |
| \`feedback\` | \`list\`, \`create\`, \`help\` | Report a Veratheon bug or friction (fire-and-forget) with duplicate checks and strict redaction against project data or secrets. |

### Workspace verbs (unlocked when a workspace is attached)

\`look\`, \`find\`, \`note\`, \`doc\`, \`source\`, \`record\`, \`comment\`, \`issue\`, \`queue\`, \`library\`, \`watch\`, \`batch\`.

Every verb supports \`op: "help"\` to return concise inline documentation of its operations and arguments.

## Built-in MCP Resources

Agents can read Veratheon's full reference manual directly via MCP resources or \`enter op=guide\`:

- \`veratheon://guide\` — complete agent guide
- \`veratheon://guide/<topic>\` — focused chapters (terminals, devices, files, workspace, queues, limits)

## Enabling agent terminal actions

In the Veratheon web UI under **Settings → Agents**, you can toggle:
- **Let agents control this app:** Allow agents to use \`show\`, \`notify\`, \`ask\`, and \`device\` UI actions.
- **Let agents type in my terminals:** Grant agents write access for \`terminal run\`, \`terminal send\`, and \`device draft\`.`,
  },
  {
    slug: 'cli',
    title: 'CLI & Configuration',
    shortTitle: 'CLI Reference',
    description: 'Every veratheon subcommand, environment variable, companion binary, and ~/.veratheon file.',
    section: 'Reference',
    markdown: `# CLI & Configuration Reference

Installing Veratheon provides three binaries:

- \`veratheon\` — main server, CLI, workspace manager, and MCP stdio bridge
- \`veratheon-tray\` — native macOS menu bar / Linux system tray app
- \`vthlog\` — structured JSON log reader for debugging (\`vthlog errors --since 15m\`)

## Subcommands

| Command | Description |
| --- | --- |
| \`veratheon serve [--port 8372]\` | Run the HTTP/WS/MCP server in the foreground. |
| \`veratheon start\` | Start Veratheon as a background service (\`launchd\` on macOS, \`systemd\` on Linux). |
| \`veratheon stop\` | Stop the background server. |
| \`veratheon restart\` | Restart the background server. |
| \`veratheon status\` | Show server status, MCP endpoint, host ID, session count, Tailscale reachability, cloud link, workspaces, and tray state. |
| \`veratheon logs [-f] [-n 100]\` | Print or follow recent server logs. |
| \`veratheon login\` | Link this host to \`https://veratheon.com\` via OAuth device code. |
| \`veratheon logout\` | Revoke the host token on \`veratheon.com\` and delete \`~/.veratheon/cloud.json\`. |
| \`veratheon mcp\` | Run the unified MCP server over stdio. |
| \`veratheon workspace <cmd>\` | Manage local SQLite workspaces (\`init\`, \`list\`, \`attach\`, \`export\`). |
| \`veratheon tray [on\\|off\\|status]\` | Manage the native macOS menu bar / Linux tray helper. |
| \`veratheon version\` | Print binary version and git revision. |

## \`veratheon serve\` flags

| Flag | Default | Description |
| --- | --- | --- |
| \`--port\` | \`8372\` | Loopback TCP port to listen on (\`0\` for ephemeral). |
| \`--peer-port\` | \`8372\` | Port that tailnet peers listen on. |
| \`--config-dir\` | \`~/.veratheon\` | Directory for config, keys, and local workspaces. |
| \`--tmux-socket\` | *(default socket)* | Private tmux server socket (\`tmux -L\`). |
| \`--tag\` | \`main\` | Session ownership tag. |

## Environment variables

| Variable | Purpose |
| --- | --- |
| \`VERATHEON_PORT\` | Override the default \`8372\` server port. |
| \`VERATHEON_PEER_PORT\` | Port that tailnet peers listen on (defaults to \`VERATHEON_PORT\`). |
| \`VERATHEON_CONFIG_DIR\` | Override the \`~/.veratheon\` config and data directory. |
| \`VERATHEON_CLOUD_URL\` | Override the control plane URL (default \`https://veratheon.com\`). |
| \`VERATHEON_WORKSPACE\` | Attach a local SQLite workspace slug to MCP calls in the current shell/session. |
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
| \`cloud.json\` | \`0600\` | Control plane URL, heartbeat token, and per-host \`browserToken\` (created by \`veratheon login\`, removed by \`veratheon logout\`). |
| \`device-settings.json\` | \`0600\` | Per-device UI preferences (theme, font, key bar, sidebar width). |
| \`store/\`, \`locks/\`, \`blobs/\`, \`cache/\` | \`0700\` | Embedded single-file SQLite workspaces, lock files, local blobs, and working cache. |
| \`registry.json\` | \`0600\` | Local workspace slug registry. |`,
  },
  {
    slug: 'workspaces',
    title: 'Local SQLite Workspaces',
    shortTitle: 'Workspaces',
    description: 'Create, attach, and export embedded single-file SQLite workspaces for structured agent memory.',
    section: 'Reference',
    markdown: `# Local SQLite Workspaces

Veratheon includes an embedded, zero-external-database workspace engine backed by local SQLite files inside \`~/.veratheon/\`. Workspaces are completely optional — if you only want the terminal multiplexer, you never have to create one.

When you do attach a workspace, your coding agents gain structured notes, documents, issues, queues, comments, and cross-session memory through the same Unified MCP server.

## Create a workspace

\`\`\`sh
veratheon workspace init my-project "My Project"
\`\`\`

This creates an isolated SQLite database under \`~/.veratheon/\` and prints the environment variable needed to attach it.

## List workspaces

\`\`\`sh
veratheon workspace list
\`\`\`

## Attach a workspace to a session

Print the shell export for a workspace:

\`\`\`sh
eval "$(veratheon workspace attach my-project)"
\`\`\`

Or set it across your current tmux session so every pane and agent launched in that session inherits it:

\`\`\`sh
tmux set-environment VERATHEON_WORKSPACE my-project
\`\`\`

Once \`VERATHEON_WORKSPACE\` is set, \`veratheon mcp\` automatically unlocks all 12 workspace verbs (\`look\`, \`find\`, \`note\`, \`doc\`, \`source\`, \`record\`, \`comment\`, \`issue\`, \`queue\`, \`library\`, \`watch\`, \`batch\`) alongside the 7 core multiplexer verbs.

## Export and back up a workspace

Every workspace can be exported cleanly to a single portable SQLite file:

\`\`\`sh
veratheon workspace export my-project ./my-project-backup.sqlite
\`\`\`

Because workspaces live purely on your local disk, nothing in a workspace is ever uploaded to \`veratheon.com\` or Supabase.`,
  },
  {
    slug: 'security',
    title: 'Privacy, Security & License',
    shortTitle: 'Privacy & License',
    description: 'Zero-knowledge data boundary, three-layer host authentication, BYOS/BYOK, and Elastic License 2.0.',
    section: 'Trust',
    markdown: `# Privacy, Security & License

Veratheon is built on a strict **zero-knowledge control plane** model: the cloud layer helps you find and open your machines, while all actual work stays exclusively on your hardware.

## Data boundary

| Data | Stays on your machine | Sent to veratheon.com (only if you run \`veratheon login\`) |
| --- | --- | --- |
| Terminal I/O & keystrokes | **Yes (100%)** | Never |
| tmux scrollback & session output | **Yes (100%)** | Never |
| Local files, git diffs & pasted images | **Yes (100%)** | Never |
| Local SQLite workspaces & notes | **Yes (100%)** | Never |
| LLM CLI subscriptions & API keys (BYOS/BYOK) | **Yes (100%)** | Never |
| Machine name, slug, color, OS, build ID, session counts, Tailscale HTTPS origin | Yes | Yes (metadata only) |
| Per-host \`browser_token\` (RLS-protected) | Yes (\`~/.veratheon/cloud.json\`) | Yes (readable only by your authenticated account) |

If you never run \`veratheon login\` (and never invoke the \`feedback\` MCP verb), the binary makes **zero** outbound requests to \`veratheon.com\`. When an agent calls \`feedback\`, it is strictly instructed never to send project data, source code, datasets, or secrets, and both client and server reject credential patterns automatically.

## How \`veratheon.com/app/[slug]\` is authenticated

Opening \`https://veratheon.com/app/<slug>\` is protected by three independent layers:

1. **Account Auth, Optional Authenticator 2FA & Per-User Slug Scope:** Unauthenticated requests immediately redirect to \`/auth\`. When you enable TOTP two-factor authentication (Google Authenticator, 1Password, Apple Passwords, or Authy) under **Security** (\`/app/security\`), new browser sessions must complete an \`aal2\` 6-digit check before opening machines, approving \`veratheon login\` codes, or deleting hosts. Eight hashed one-time backup recovery codes are generated at enrollment so a lost phone never permanently locks you out. Signed-in requests query \`WHERE user_id = auth.uid() AND slug = <slug>\` and send \`Cache-Control: no-store, private\`.
2. **Postgres Row Level Security (RLS):** Every table in Supabase enforces \`auth.uid() = user_id\` at the database engine level, and restrictive \`aal2\` policies refuse access to \`hosts\` and \`user_preferences\` when an enrolled MFA factor has not been verified in the current session.
3. **Tailscale WireGuard + Constant-Time Capability Token:** Your host only listens on \`127.0.0.1:8372\` and your private Tailscale interface. Requests arriving with \`Origin: https://veratheon.com\` are rejected with \`403 Forbidden\` unless they present the 256-bit random \`vth_brw_...\` token stored in \`~/.veratheon/cloud.json\`, verified with constant-time comparison. Unlinked hosts reject all cross-origin cloud requests unconditionally.

Running \`veratheon logout\` immediately revokes the cloud token and removes \`~/.veratheon/cloud.json\`; within 2 seconds the host stops trusting \`https://veratheon.com\`.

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
    markdown: `# Frequently Asked Questions

## Why did Chrome ask to "Access other devices on your local network"?

When you open \`https://veratheon.com/app/<hostname>\`, \`veratheon.com\` is served from a public IP while your browser opens a direct WebSocket to your Tailscale machine (\`100.64.x.x\`), which Chromium classifies as a private/local address.

Chrome asks once so random websites can't probe your home router or local services. Set the dropdown to permanent / always and click **Allow**. That prompt is actually proof that your terminal bytes go straight to your own machine and are never proxied through Vercel.

If you open your host directly at \`https://<host>.<tailnet>.ts.net:8372\`, the page and API are same-origin so the prompt never appears.

## Do I need a veratheon.com account to use Veratheon?

No. The self-hosted binary works 100% offline and standalone on \`http://127.0.0.1:8372\` or your direct Tailscale URL without ever running \`veratheon login\`. Linking to \`veratheon.com\` is completely optional and only adds a synced machine list and clean \`veratheon.com/app/<hostname>\` bookmarks.

## Does Veratheon see my terminal output, files, or LLM keys?

No. Terminal streams, scrollback, files, git diffs, local SQLite workspaces, and your Claude/Codex/Antigravity credentials stay exclusively on your hardware. Even when linked via \`veratheon login\`, only lightweight host metadata (name, color, OS, build, session count, Tailscale origin, and RLS-protected browser token) is stored.

## How does BYOS / BYOK work?

Veratheon does not sell or proxy LLM tokens. You run your own CLI subscriptions (Claude Code, Codex, Antigravity, Gemini CLI, etc.) or API keys directly inside tmux sessions on your own machines. Veratheon gives those agents a calm web/mobile multiplexer and a unified MCP toolbox without ever sitting in the middle of your model billing.

## Why does Veratheon default to port 8372?

\`8372\` spells **VERA** on a telephone keypad. You can change it anytime with \`veratheon serve --port <n>\` or \`VERATHEON_PORT=<n>\`.

## Why is Tailscale required?

Remote shell access to your machines is too important to leave to ad-hoc port forwarding or unencrypted LAN servers. Requiring the system Tailscale client gives every Veratheon host private WireGuard encryption, automatic HTTPS certificates, single-identity multi-host discovery, and native Tailscale SSH — and \`veratheon start\` configures \`tailscale serve\` automatically so you don't have to manage networking plumbing yourself.

## Can I guess someone else's \`veratheon.com/app/[slug]\` URL?

No. Slugs are scoped per user (\`(user_id, slug)\`), protected by Supabase Auth + Postgres RLS, and your host independently requires both Tailscale network membership and its secret per-host \`vth_brw_...\` capability token.

## What is the difference between Veratheon and Tyrant?

**Veratheon** is the company and unified platform shipping today: the web/mobile terminal multiplexer, local SQLite workspace engine, native tray helper, and unified MCP server.

**Tyrant** is the planned autonomous meta-agent that will eventually orchestrate worker agents on top of Veratheon's multiplexer and workspace primitives. Tyrant is not shipped yet — today's release focuses on making the multiplexer and MCP server rock solid.

## Will there be a hosted cloud version?

Yes — a planned paid tier will run the exact same Veratheon binary on isolated cloud machines (so you don't need to maintain your own always-on Mac mini or Linux box), while keeping the same BYOS/BYOK and zero-knowledge privacy model. The self-hosted FOSS binary remains free to run on your own hardware under ELv2.`,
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
    '> Veratheon is a self-hosted, single-binary pure-Go terminal multiplexer, local SQLite workspace engine, and unified MCP server (ELv2, BYOS/BYOK, zero-knowledge control plane).',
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
