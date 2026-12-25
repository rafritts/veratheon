'use client';

import Link from 'next/link';
import { useEffect, useState } from 'react';
import { Moon, Sun } from 'lucide-react';

export function BrandHeader({
  email,
  active,
}: {
  email?: string | null;
  active?: 'home' | 'app' | 'auth' | 'docs' | 'security';
}) {
  const [theme, setTheme] = useState<'dark' | 'light'>('dark');

  useEffect(() => {
    const cur = document.documentElement.dataset.theme;
    if (cur === 'light' || cur === 'dark') setTheme(cur);
  }, []);

  function toggleTheme() {
    const next = theme === 'dark' ? 'light' : 'dark';
    setTheme(next);
    document.documentElement.dataset.theme = next;
    try {
      localStorage.setItem('veratheon.theme', next);
    } catch {}
  }

  return (
    <header className="sticky top-0 z-20 border-b border-[var(--line)] bg-[var(--bg)]/95 backdrop-blur">
      <div className="mx-auto flex h-14 max-w-5xl items-center justify-between px-4 sm:px-6">
        <Link href="/" className="flex items-center gap-2.5 text-sm font-semibold tracking-wide text-[var(--text-strong)]">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src="/mark.svg" alt="" width={24} height={16} className="brand-mark" />
          <span>Veratheon</span>
        </Link>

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
            className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[var(--line)] bg-[var(--panel)] text-[var(--dim)] hover:text-[var(--text)]"
          >
            {theme === 'dark' ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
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
