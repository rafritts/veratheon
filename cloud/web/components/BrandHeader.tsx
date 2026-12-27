'use client';

import Link from 'next/link';
import { Moon, Sun } from 'lucide-react';
import { APP_BUILD } from '@/lib/build';

export function BrandHeader({
  email,
  active,
}: {
  email?: string | null;
  active?: 'home' | 'app' | 'auth' | 'docs' | 'security';
}) {
  function toggleTheme() {
    const cur = document.documentElement.dataset.theme === 'light' ? 'light' : 'dark';
    const next = cur === 'dark' ? 'light' : 'dark';
    document.documentElement.dataset.theme = next;
    const themeColor = next === 'light' ? '#f5f2ec' : '#101010';
    document.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.setAttribute('content', themeColor));
    try {
      localStorage.setItem('veratheon.theme', next);
      const raw = localStorage.getItem('veratheon.settings');
      const s = raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
      s.theme = next;
      localStorage.setItem('veratheon.settings', JSON.stringify(s));
    } catch {}
  }

  return (
    <header className="sticky top-0 z-20 border-b border-[var(--line)] bg-[var(--bg)]/95 pt-[env(safe-area-inset-top)] backdrop-blur">
      <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-2 px-4 sm:px-6">
        <div className="flex min-w-0 items-center gap-2.5">
          <Link href="/" className="flex shrink-0 items-center gap-2.5 text-sm font-semibold tracking-wide text-[var(--text-strong)]">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/mark.svg" alt="" width={24} height={16} className="brand-mark" />
            <span>Veratheon</span>
          </Link>
          <span
            className="truncate rounded border border-[var(--line)] bg-[var(--panel)] px-1.5 py-0.5 font-mono text-[10px] leading-tight text-[var(--dim)] select-all"
            title={`Veratheon build ${APP_BUILD}`}
          >
            {APP_BUILD}
          </span>
        </div>

        <nav className="flex items-center gap-2 sm:gap-3">
          <Link
            href="/docs"
            className={`rounded-md px-3 py-1.5 text-xs font-medium ${
              active === 'docs'
                ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                : 'text-[var(--dim)] hover:text-[var(--text)]'
            }`}
          >
            Docs
          </Link>

          <button
            type="button"
            onClick={toggleTheme}
            aria-label="Toggle theme"
            className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[var(--line)] bg-[var(--panel)] text-[var(--dim)] transition-colors hover:text-[var(--text)]"
          >
            <Sun className="theme-sun h-4 w-4" aria-hidden="true" />
            <Moon className="theme-moon h-4 w-4" aria-hidden="true" />
          </button>

          {email ? (
            <>
              <Link
                href="/app"
                className={`rounded-md px-3 py-1.5 text-xs font-medium ${
                  active === 'app'
                    ? 'bg-[var(--panel-2)] text-[var(--text-strong)] border border-[var(--line)]'
                    : 'text-[var(--dim)] hover:text-[var(--text)]'
                }`}
              >
                Machines
              </Link>
              <Link
                href="/app/security"
                className={`rounded-md px-3 py-1.5 text-xs font-medium ${
                  active === 'security'
                    ? 'bg-[var(--panel-2)] text-[var(--text-strong)] border border-[var(--line)]'
                    : 'text-[var(--dim)] hover:text-[var(--text)]'
                }`}
              >
                Security
              </Link>
              <form action="/auth/signout" method="post">
                <button
                  type="submit"
                  className="rounded-md border border-[var(--line)] bg-[var(--panel)] px-3 py-1.5 text-xs font-medium text-[var(--dim)] hover:text-[var(--text)]"
                >
                  Sign out
                </button>
              </form>
            </>
          ) : (
            <Link
              href="/auth"
              className="rounded-md bg-[var(--accent)] px-3.5 py-1.5 text-xs font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
            >
              Sign in
            </Link>
          )}
        </nav>
      </div>
    </header>
  );
}
