'use client';

import { useEffect } from 'react';
import Link from 'next/link';
import { BrandHeader } from '@/components/BrandHeader';

export default function AppError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error('[veratheon/error]', error.digest || error.message);
  }, [error]);

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={null} />
      <main className="mx-auto max-w-2xl px-4 py-20 text-center sm:px-6">
        <p className="font-mono text-xs uppercase tracking-wider text-[var(--faint)]">500</p>
        <h1 className="mt-2 text-2xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-3xl">
          Something went wrong
        </h1>
        <p className="mt-3 text-sm leading-relaxed text-[var(--dim)]">
          An unexpected error occurred while rendering this page. Your local tmux sessions are untouched.
        </p>
        {error.digest && (
          <p className="mt-2 font-mono text-xs text-[var(--faint)]">Reference: {error.digest}</p>
        )}
        <div className="mt-7 flex flex-wrap items-center justify-center gap-3">
          <button
            type="button"
            onClick={() => reset()}
            className="rounded-md bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
          >
            Try again
          </button>
          <Link
            href="/"
            className="rounded-md border border-[var(--line)] bg-[var(--panel)] px-4 py-2 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)]"
          >
            Back to Home
          </Link>
        </div>
      </main>
    </div>
  );
}
