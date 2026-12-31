import type { Metadata } from 'next';
import Link from 'next/link';
import { ArrowRight, Cpu, Layers, Lock, Terminal } from 'lucide-react';
import { DOCS } from '@/lib/docs';
import { buildHomeJsonLd, GITHUB_URL, serializeJsonLd } from '@/lib/seo';
import { BrandHeader } from '@/components/BrandHeader';
import { CopyButton } from '@/components/CopyButton';
import { HomePrimaryCta } from '@/components/HomePrimaryCta';

export const metadata: Metadata = {
  alternates: {
    canonical: '/',
  },
};

const INSTALL_CMD = 'curl -fsSL https://veratheon.com/install | sh';

const STEPS = [
  {
    step: '01',
    title: 'Install & start on your host',
    body: 'Run the installer on macOS, Linux, or WSL and start Veratheon. It verifies Tailscale and auto-publishes your local tmux server over private WireGuard HTTPS.',
  },
  {
    step: '02',
    title: 'Open from any browser or phone',
    body: 'Connect straight to your Tailscale URL — or run veratheon link once to reach all your machines from one bookmark or installable PWA.',
  },
  {
    step: '03',
    title: 'Wire up your coding agents (optional)',
    body: 'Run veratheon mcp setup to register the 7-verb MCP server in Claude Code, Codex, Antigravity, and Gemini CLI with zero repo cloning.',
  },
];

export default function HomePage() {
  const jsonLd = serializeJsonLd(buildHomeJsonLd());

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd }} />

      <BrandHeader active="home" />

      <main className="mx-auto max-w-5xl px-4 pb-20 pt-14 sm:px-6 sm:pt-20">
        <div className="max-w-2xl">
          <div className="mb-4 inline-flex items-center gap-2 rounded-full border border-[var(--line)] bg-[var(--panel)] px-3 py-1 text-xs text-[var(--dim)]">
            <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" />
            <span>Single pure-Go binary · Real tmux 3.4+ · ELv2</span>
          </div>

          <h1 className="text-3xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-5xl">
            tmux you want to use — from any browser or phone.
          </h1>
          <p className="mt-4 text-base leading-relaxed text-[var(--dim)] sm:text-lg">
            Veratheon is a self-hosted web terminal multiplexer and MCP server compiled into one Go binary. Attach to real <code className="text-[var(--text)]">tmux</code> sessions on your Mac mini, Linux box, or WSL over Tailscale — installable as a PWA with zero cloud relay and zero agent lock-in.
          </p>

          <div className="mt-7 flex flex-wrap items-center gap-3">
            <HomePrimaryCta />
            <Link
              href="/docs/getting-started"
              className="inline-flex items-center gap-2 rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2.5 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
            >
              Read Docs
            </Link>
            <a
              href={GITHUB_URL}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-2 rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2.5 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
            >
              GitHub
            </a>
          </div>
        </div>

        <section aria-label="Product screenshots" className="mt-12">
          <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_240px] lg:items-stretch">
            <figure className="overflow-hidden rounded-xl border border-[var(--line)] bg-[var(--panel)]">
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img
                src="/screenshots/desktop.png"
                alt="Veratheon desktop web terminal multiplexer showing live tmux sessions, Tailscale status, and test output"
                width={2560}
                height={1520}
                loading="eager"
                className="block h-full w-full object-cover object-top"
              />
            </figure>
            <figure className="mx-auto max-w-[260px] overflow-hidden rounded-xl border border-[var(--line)] bg-[var(--panel)] lg:mx-0 lg:max-w-none">
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img
                src="/screenshots/mobile.png"
                alt="Veratheon mobile PWA showing a live tmux session with touch scroll and custom terminal key bar"
                width={780}
                height={1560}
                loading="eager"
                className="block h-full w-full object-cover object-top"
              />
            </figure>
          </div>
          <figure className="mt-4 overflow-hidden rounded-xl border border-[var(--line)] bg-[var(--panel)]">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img
              src="/screenshots/desktop-diff.png"
              alt="Veratheon side-by-side tmux terminal with live git diff viewer, file download, and inline editor"
              width={2560}
              height={1520}
              loading="lazy"
              className="block w-full"
            />
          </figure>
        </section>

        <section
          aria-labelledby="install-heading"
          className="mt-12 rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h2
              id="install-heading"
              className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]"
            >
              Install Self-Hosted Binary (macOS, Linux &amp; WSL)
            </h2>
            <CopyButton text={INSTALL_CMD} />
          </div>
          <pre className="mt-3 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--bg)] px-4 py-3 text-sm text-[var(--text-strong)]">
            <code>{INSTALL_CMD}</code>
          </pre>
          <p className="mt-2.5 text-xs text-[var(--dim)]">
            Requires <code className="text-[var(--text)]">tmux 3.4+</code> and <code className="text-[var(--text)]">Tailscale</code>. Verifies SHA-256 checksums, installs <code className="text-[var(--text)]">veratheon</code> and <code className="text-[var(--text)]">veratheon-tray</code> on default port <code className="text-[var(--text)]">8372</code> (<code className="text-[var(--text)]">VERA</code>), and sets up <code className="text-[var(--text)]">launchd</code> / <code className="text-[var(--text)]">systemd</code>.
          </p>
        </section>

        <section aria-label="Core capabilities" className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Terminal className="h-5 w-5 text-[var(--accent)]" aria-hidden="true" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Web &amp; Mobile tmux</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Live tmux 3.4+ control mode over WebSockets, installable PWA for iPhone, macOS, and Windows, git diffs, file browser, and a native menu bar tray.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Cpu className="h-5 w-5 text-[var(--ok)]" aria-hidden="true" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">7-Verb MCP Server</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              One <code className="text-[var(--text)]">veratheon mcp setup</code> connects Claude Code, Codex, Antigravity, and Gemini CLI for terminal control, diffs, tap questions, and notifications.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Lock className="h-5 w-5 text-[var(--warn)]" aria-hidden="true" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Direct Tailscale, Zero Relay</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Your browser connects directly to your hosts over private WireGuard HTTPS. Terminal bytes, scrollback, files, and BYOS/BYOK keys never leave your hardware.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Layers className="h-5 w-5 text-[var(--bad)]" aria-hidden="true" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Any Shell, Any Machine</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Unopinionated by design — run plain shells or any CLI agent side by side across macOS, Linux, and WSL with optional <code className="text-[var(--text)]">veratheon link</code> multi-host sync.
            </p>
          </div>
        </section>

        <section aria-labelledby="how-heading" className="mt-16 border-t border-[var(--line)] pt-12">
          <div className="max-w-2xl">
            <h2
              id="how-heading"
              className="text-xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-2xl"
            >
              Built directly on real tmux — nothing proprietary in between.
            </h2>
            <p className="mt-2 text-sm leading-relaxed text-[var(--dim)]">
              Sessions started in SSH or a local terminal appear live in Veratheon, and sessions opened from your phone survive restarts, deploys, and disconnects.
            </p>
          </div>
          <div className="mt-6 grid gap-4 sm:grid-cols-3">
            {STEPS.map((item) => (
              <div
                key={item.step}
                className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5"
              >
                <span className="font-mono text-xs font-semibold text-[var(--accent)]">
                  {item.step}
                </span>
                <h3 className="mt-2 text-sm font-semibold text-[var(--text-strong)]">
                  {item.title}
                </h3>
                <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
                  {item.body}
                </p>
              </div>
            ))}
          </div>
        </section>

        <section aria-labelledby="docs-heading" className="mt-16 border-t border-[var(--line)] pt-12">
          <div className="flex flex-wrap items-end justify-between gap-2">
            <div>
              <h2
                id="docs-heading"
                className="text-xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-2xl"
              >
                Documentation
              </h2>
              <p className="mt-1 text-sm text-[var(--dim)]">
                Setup guides, Tailscale architecture, 7-verb MCP reference, CLI flags, security model, and FAQ.
              </p>
            </div>
            <Link
              href="/docs/getting-started"
              className="inline-flex items-center gap-1 text-xs font-medium text-[var(--accent)] hover:underline"
            >
              <span>All docs</span>
              <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Link>
          </div>
          <div className="mt-6 grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {DOCS.map((doc) => (
              <Link
                key={doc.slug}
                href={`/docs/${doc.slug}`}
                className="group rounded-xl border border-[var(--line)] bg-[var(--panel)] p-4 transition-colors hover:border-[var(--accent)]"
              >
                <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--faint)]">
                  {doc.section}
                </span>
                <h3 className="mt-1 text-sm font-semibold text-[var(--text-strong)] group-hover:text-[var(--accent)]">
                  {doc.title}
                </h3>
                <p className="mt-1 text-xs leading-relaxed text-[var(--dim)]">
                  {doc.description}
                </p>
              </Link>
            ))}
          </div>
        </section>
      </main>

      <footer className="border-t border-[var(--line)] py-6 text-center text-xs text-[var(--faint)]">
        <div className="mx-auto flex max-w-5xl flex-wrap items-center justify-center gap-x-2 gap-y-1 px-4">
          <span>Veratheon · Elastic License 2.0 (ELv2)</span>
          <span aria-hidden="true">·</span>
          <Link href="/docs/getting-started" className="hover:text-[var(--dim)]">
            Getting Started
          </Link>
          <span aria-hidden="true">·</span>
          <Link href="/docs/remote-access" className="hover:text-[var(--dim)]">
            Tailscale
          </Link>
          <span aria-hidden="true">·</span>
          <Link href="/docs/mcp" className="hover:text-[var(--dim)]">
            MCP Server
          </Link>
          <span aria-hidden="true">·</span>
          <Link href="/docs/security" className="hover:text-[var(--dim)]">
            Security
          </Link>
          <span aria-hidden="true">·</span>
          <Link href="/docs/faq" className="hover:text-[var(--dim)]">
            FAQ
          </Link>
          <span aria-hidden="true">·</span>
          <a
            href={`${GITHUB_URL}/releases`}
            target="_blank"
            rel="noopener noreferrer"
            className="hover:text-[var(--dim)]"
          >
            Releases
          </a>
          <span aria-hidden="true">·</span>
          <Link href="/privacy" className="hover:text-[var(--dim)]">
            Privacy
          </Link>
          <span aria-hidden="true">·</span>
          <Link href="/terms" className="hover:text-[var(--dim)]">
            Terms
          </Link>
          <span aria-hidden="true">·</span>
          <a href="/llms.txt" className="font-mono hover:text-[var(--dim)]">
            llms.txt
          </a>
        </div>
      </footer>
    </div>
  );
}
