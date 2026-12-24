import Link from 'next/link';
import { ArrowRight, Cpu, Lock, ShieldCheck, Terminal } from 'lucide-react';
import { createClient } from '@/lib/supabase/server';
import { BrandHeader } from '@/components/BrandHeader';
import { CopyButton } from '@/components/CopyButton';

const INSTALL_CMD = 'curl -fsSL https://veratheon.com/install | sh';

export default async function HomePage() {
  let email: string | null = null;
  try {
    const supabase = await createClient();
    const { data } = await supabase.auth.getUser();
    email = data.user?.email ?? null;
  } catch {
    email = null;
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={email} active="home" />

      <main className="mx-auto max-w-5xl px-4 pb-20 pt-14 sm:px-6 sm:pt-20">
        <div className="max-w-2xl">
          <div className="mb-4 inline-flex items-center gap-2 rounded-full border border-[var(--line)] bg-[var(--panel)] px-3 py-1 text-xs text-[var(--dim)]">
            <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" />
            <span>Single pure-Go binary · ELv2 · BYOS / BYOK</span>
          </div>

          <h1 className="text-3xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-5xl">
            Every agent terminal, one calm surface.
          </h1>
          <p className="mt-4 text-base leading-relaxed text-[var(--dim)] sm:text-lg">
            Veratheon is a self-hosted terminal multiplexer, local SQLite workspace engine, and unified MCP server compiled into one binary. Run it on your Mac mini, Linux box, or phone over Tailscale — your terminals and keys never leave your hardware.
          </p>

          <div className="mt-7 flex flex-wrap items-center gap-3">
            <Link
              href={email ? '/app' : '/auth'}
              className="inline-flex items-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
            >
              <span>{email ? 'Open Machines Dashboard' : 'Sign in to Control Plane'}</span>
              <ArrowRight className="h-4 w-4" />
            </Link>
            <Link
              href="/docs"
              className="inline-flex items-center gap-2 rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2.5 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
            >
              Read Docs
            </Link>
            <a
              href="https://github.com/rafritts/veratheon"
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-2 rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2.5 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
            >
              GitHub
            </a>
          </div>
        </div>

        <section className="mt-12 rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]">
              Install FOSS (macOS &amp; Linux)
            </span>
            <CopyButton text={INSTALL_CMD} />
          </div>
          <pre className="mt-3 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--bg)] px-4 py-3 text-sm text-[var(--text-strong)]">
            <code>{INSTALL_CMD}</code>
          </pre>
          <p className="mt-2.5 text-xs text-[var(--dim)]">
            Requires <code className="text-[var(--text)]">tmux 3.4+</code> and <code className="text-[var(--text)]">Tailscale</code>. Installs <code className="text-[var(--text)]">veratheon</code>, <code className="text-[var(--text)]">veratheon-tray</code>, and <code className="text-[var(--text)]">vthlog</code> on default port <code className="text-[var(--text)]">8372</code> (<code className="text-[var(--text)]">VERA</code>).
          </p>
        </section>

        <section className="mt-12 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Terminal className="h-5 w-5 text-[var(--accent)]" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Web + Mobile Multiplexer</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Live tmux over WebSockets with agent detection, attention alerts, diffs, file viewer, and a native macOS menu bar tray.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Cpu className="h-5 w-5 text-[var(--ok)]" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Unified MCP Server</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              One cohesive MCP server over stdio or HTTP: terminal control, owner notifications, and progressive workspace verbs when attached.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <Lock className="h-5 w-5 text-[var(--warn)]" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Zero-Knowledge Privacy</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Bring your own CLI subscriptions (BYOS/BYOK). Terminal bytes, scrollback, files, and local SQLite workspaces never leave your hosts.
            </p>
          </div>
          <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <ShieldCheck className="h-5 w-5 text-[var(--bad)]" />
            <h2 className="mt-3 text-sm font-semibold text-[var(--text-strong)]">Thin Control Plane</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
              Optional <code className="text-[var(--text)]">veratheon login</code> syncs your machine directory across devices so one bookmark opens every host.
            </p>
          </div>
        </section>
      </main>

      <footer className="border-t border-[var(--line)] py-6 text-center text-xs text-[var(--faint)]">
        Veratheon · Elastic License 2.0 (ELv2) ·{' '}
        <Link href="/docs" className="hover:text-[var(--dim)]">
          Docs
        </Link>{' '}
        ·{' '}
        <Link href="/docs/faq" className="hover:text-[var(--dim)]">
          FAQ
        </Link>{' '}
        ·{' '}
        <a href="/llms.txt" className="font-mono hover:text-[var(--dim)]">
          llms.txt
        </a>
      </footer>
    </div>
  );
}
