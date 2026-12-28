import type { Metadata } from 'next';
import Link from 'next/link';
import { BrandHeader } from '@/components/BrandHeader';

export const metadata: Metadata = {
  title: 'Page not found',
  robots: { index: false, follow: false },
};

export default function NotFound() {
  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={null} />
      <main className="mx-auto max-w-2xl px-4 py-20 text-center sm:px-6">
        <p className="font-mono text-xs uppercase tracking-wider text-[var(--faint)]">404</p>
        <h1 className="mt-2 text-2xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-3xl">
          Page not found
        </h1>
        <p className="mt-3 text-sm leading-relaxed text-[var(--dim)]">
          This URL doesn&apos;t exist on Veratheon. Looking for the self-hosted tmux web UI and MCP server?
        </p>
        <div className="mt-7 flex flex-wrap items-center justify-center gap-3">
          <Link
            href="/"
            className="rounded-md bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
          >
            Back to Home
          </Link>
          <Link
            href="/docs/getting-started"
            className="rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
          >
            Read Docs
          </Link>
          <Link
            href="/docs/faq"
            className="rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
          >
            FAQ
          </Link>
        </div>
      </main>
    </div>
  );
}
