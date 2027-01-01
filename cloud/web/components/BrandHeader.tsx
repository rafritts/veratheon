'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { Moon, Sun } from 'lucide-react';
import { APP_BUILD } from '@/lib/build';
import { createClient } from '@/lib/supabase/client';

export function BrandHeader({
  email,
  active,
  hideAppLinks = false,
}: {
  email?: string | null;
  active?: 'home' | 'app' | 'auth' | 'docs' | 'security';
  hideAppLinks?: boolean;
}) {
  const [detectedEmail, setDetectedEmail] = useState<string | null>(email ?? null);
  const [signingOut, setSigningOut] = useState(false);

  useEffect(() => {
    if (email !== undefined) {
      setDetectedEmail(email);
      return;
    }
    if (typeof document === 'undefined' || !document.cookie.includes('sb-')) {
      return;
    }
    let cancelled = false;
    try {
      const supabase = createClient();
      supabase.auth
        .getSession()
        .then(({ data }) => {
          if (!cancelled) {
            setDetectedEmail(data.session?.user?.email ?? null);
          }
        })
        .catch(() => {});
    } catch {}
    return () => {
      cancelled = true;
    };
  }, [email]);

  async function onSignOut(e: React.FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (signingOut) return;
    setSigningOut(true);
    try {
      navigator.serviceWorker?.controller?.postMessage({ t: 'veratheon-signout' });
    } catch {}
    try {
      const res = await fetch('/auth/signout', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
      });
      if (!res.ok) {
        const supabase = createClient();
        await supabase.auth.signOut({ scope: 'local' }).catch(() => {});
      }
    } catch {
      try {
        const supabase = createClient();
        await supabase.auth.signOut({ scope: 'local' }).catch(() => {});
      } catch {}
    }
    window.location.assign('/');
  }

  const resolvedEmail = email !== undefined ? email : detectedEmail;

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
    <header className="sticky top-0 z-20 border-b border-[var(--line)] bg-[var(--bg)]/95 pt-[var(--sat-cloud)] backdrop-blur">
      <div className="mx-auto flex h-14 max-w-5xl items-center justify-between gap-2 px-4 sm:px-6">
        <div className="flex min-w-0 items-center gap-2 sm:gap-2.5">
          <Link href="/" className="flex shrink-0 items-center gap-2 text-sm font-semibold tracking-wide text-[var(--text-strong)] sm:gap-2.5">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src="/mark.svg" alt="" width={24} height={16} className="brand-mark" />
            <span>Veratheon</span>
          </Link>
          <span
            className="min-w-0 truncate rounded border border-[var(--line)] bg-[var(--panel)] px-1.5 py-0.5 font-mono text-[10px] leading-tight text-[var(--dim)] select-all"
            title={`Veratheon build ${APP_BUILD}`}
          >
            {APP_BUILD}
          </span>
        </div>

        <nav aria-label="Primary" className="flex shrink-0 items-center gap-2 sm:gap-3">
          <Link
            href="/docs/getting-started"
            className={`hidden rounded-md px-3 py-1.5 text-xs font-medium whitespace-nowrap sm:inline-flex ${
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
            className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-md border border-[var(--line)] bg-[var(--panel)] text-[var(--dim)] transition-colors hover:text-[var(--text)]"
          >
            <Sun className="theme-sun h-4 w-4" aria-hidden="true" />
            <Moon className="theme-moon h-4 w-4" aria-hidden="true" />
          </button>

          {resolvedEmail ? (
            <>
              {!hideAppLinks && (
                <>
                  <Link
                    href="/app"
                    className={`hidden rounded-md px-3 py-1.5 text-xs font-medium whitespace-nowrap sm:inline-flex ${
                      active === 'app'
                        ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                        : 'text-[var(--dim)] hover:text-[var(--text)]'
                    }`}
                  >
                    Machines
                  </Link>
                  <Link
                    href="/app/security"
                    className={`hidden rounded-md px-3 py-1.5 text-xs font-medium whitespace-nowrap sm:inline-flex ${
                      active === 'security'
                        ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                        : 'text-[var(--dim)] hover:text-[var(--text)]'
                    }`}
                  >
                    Security
                  </Link>
                </>
              )}
              <form
                action="/auth/signout"
                method="post"
                className="shrink-0"
                onSubmit={onSignOut}
              >
                <button
                  type="submit"
                  disabled={signingOut}
                  className="rounded-md border border-[var(--line)] bg-[var(--panel)] px-2.5 py-1.5 text-xs font-medium whitespace-nowrap text-[var(--dim)] hover:text-[var(--text)] disabled:opacity-50 sm:px-3"
                >
                  {signingOut ? 'Signing out…' : 'Sign out'}
                </button>
              </form>
            </>
          ) : (
            <Link
              href="/auth"
              className="rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold whitespace-nowrap text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] sm:px-3.5"
            >
              Sign in
            </Link>
          )}
        </nav>
      </div>

      <nav aria-label="Mobile navigation" className="mx-auto flex max-w-5xl items-center gap-1.5 border-t border-[var(--line)]/60 px-4 py-1.5 sm:hidden">
        {resolvedEmail && !hideAppLinks && (
          <>
            <Link
              href="/app"
              className={`rounded-md px-2.5 py-1 text-xs font-medium whitespace-nowrap ${
                active === 'app'
                  ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                  : 'text-[var(--dim)] hover:text-[var(--text)]'
              }`}
            >
              Machines
            </Link>
            <Link
              href="/app/security"
              className={`rounded-md px-2.5 py-1 text-xs font-medium whitespace-nowrap ${
                active === 'security'
                  ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                  : 'text-[var(--dim)] hover:text-[var(--text)]'
              }`}
            >
              Security
            </Link>
          </>
        )}
        <Link
          href="/docs/getting-started"
          className={`rounded-md px-2.5 py-1 text-xs font-medium whitespace-nowrap ${
            active === 'docs'
              ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
              : 'text-[var(--dim)] hover:text-[var(--text)]'
          }`}
        >
          Docs
        </Link>
      </nav>
    </header>
  );
}
