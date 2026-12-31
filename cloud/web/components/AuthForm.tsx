'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { createClient } from '@/lib/supabase/client';

function GitHubIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className="h-4 w-4 fill-current">
      <path d="M12 .5C5.65.5.5 5.65.5 12c0 5.08 3.29 9.39 7.86 10.91.58.11.79-.25.79-.56 0-.28-.01-1.02-.02-2-3.2.69-3.88-1.54-3.88-1.54-.52-1.33-1.28-1.68-1.28-1.68-1.05-.72.08-.7.08-.7 1.16.08 1.77 1.19 1.77 1.19 1.03 1.76 2.7 1.25 3.36.96.1-.75.4-1.25.73-1.54-2.55-.29-5.24-1.28-5.24-5.68 0-1.25.45-2.28 1.19-3.08-.12-.29-.52-1.46.11-3.04 0 0 .97-.31 3.18 1.18a11.1 11.1 0 0 1 5.8 0c2.2-1.49 3.17-1.18 3.17-1.18.63 1.58.23 2.75.11 3.04.74.8 1.19 1.83 1.19 3.08 0 4.41-2.69 5.39-5.25 5.67.41.36.78 1.06.78 2.14 0 1.55-.01 2.8-.01 3.18 0 .31.21.68.8.56A11.51 11.51 0 0 0 23.5 12C23.5 5.65 18.35.5 12 .5Z" />
    </svg>
  );
}

function GoogleIcon() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className="h-4 w-4">
      <path
        fill="#4285F4"
        d="M23.49 12.27c0-.79-.07-1.54-.2-2.27H12v4.51h6.47a5.54 5.54 0 0 1-2.4 3.64v3.01h3.88c2.27-2.09 3.54-5.17 3.54-8.89Z"
      />
      <path
        fill="#34A853"
        d="M12 24c3.24 0 5.95-1.08 7.93-2.91l-3.88-3.01c-1.07.72-2.45 1.15-4.05 1.15-3.12 0-5.76-2.11-6.7-4.95H1.3v3.1A12 12 0 0 0 12 24Z"
      />
      <path
        fill="#FBBC05"
        d="M5.3 14.28A7.2 7.2 0 0 1 4.92 12c0-.79.14-1.56.38-2.28v-3.1H1.3A12 12 0 0 0 0 12c0 1.94.46 3.77 1.3 5.38l4-3.1Z"
      />
      <path
        fill="#EA4335"
        d="M12 4.77c1.76 0 3.34.61 4.58 1.8l3.44-3.44C17.95 1.19 15.24 0 12 0A12 12 0 0 0 1.3 6.62l4 3.1c.94-2.84 3.58-4.95 6.7-4.95Z"
      />
    </svg>
  );
}

export function AuthForm({
  nextPath,
  initialError = '',
  googleEnabled = false,
}: {
  nextPath: string;
  initialError?: string;
  googleEnabled?: boolean;
}) {
  const router = useRouter();
  const [mode, setMode] = useState<'signin' | 'signup' | 'forgot'>('signin');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState<'github' | 'google' | 'email' | null>(null);
  const [error, setError] = useState(initialError);
  const [notice, setNotice] = useState('');

  async function onGitHub() {
    setError('');
    setBusy('github');
    try {
      const supabase = createClient();
      const redirectTo = `${window.location.origin}/auth/callback?next=${encodeURIComponent(nextPath)}`;
      const { error: oauthErr } = await supabase.auth.signInWithOAuth({
        provider: 'github',
        options: { redirectTo },
      });
      if (oauthErr) {
        setError(oauthErr.message);
        setBusy(null);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'GitHub sign-in failed');
      setBusy(null);
    }
  }

  function onGoogle() {
    setError('');
    setBusy('google');
    window.location.assign(`/auth/google?next=${encodeURIComponent(nextPath)}`);
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    setNotice('');
    setBusy('email');
    try {
      const supabase = createClient();
      if (mode === 'forgot') {
        const { error: resetErr } = await supabase.auth.resetPasswordForEmail(email.trim(), {
          redirectTo: `${window.location.origin}/auth/callback?next=${encodeURIComponent('/auth/reset')}`,
        });
        if (resetErr) {
          setError(resetErr.message);
          return;
        }
        setNotice('If an account exists for that email, a password reset link has been sent.');
        return;
      }

      const res =
        mode === 'signin'
          ? await supabase.auth.signInWithPassword({ email: email.trim(), password })
          : await supabase.auth.signUp({
              email: email.trim(),
              password,
              options: {
                emailRedirectTo: `${window.location.origin}/auth/callback?next=${encodeURIComponent(nextPath)}`,
              },
            });

      if (res.error) {
        setError(res.error.message);
        return;
      }
      if (mode === 'signup' && !res.data.session) {
        setNotice('Check your inbox to confirm your email address before signing in.');
        return;
      }
      const target =
        nextPath.startsWith('/') && !nextPath.startsWith('//') && !nextPath.includes('\\') ? nextPath : '/app';
      const { data: aal } = await supabase.auth.mfa.getAuthenticatorAssuranceLevel();
      if (aal?.nextLevel === 'aal2' && aal.currentLevel !== 'aal2') {
        router.push(`/auth/mfa?next=${encodeURIComponent(target)}`);
        router.refresh();
      } else if (target.startsWith('/app/') && !/^\/app\/security(?:[/?#]|$)/.test(target)) {
        window.location.assign(target);
      } else {
        router.push(target);
        router.refresh();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Authentication failed');
    } finally {
      setBusy(null);
    }
  }

  return (
    <div className="mx-auto mt-14 max-w-sm rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
      <div className="mb-5 flex items-center gap-2.5">
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src="/mark.svg" alt="" width={24} height={16} className="brand-mark" />
        <h1 className="text-base font-semibold text-[var(--text-strong)]">
          {mode === 'forgot' ? 'Reset your password' : 'Sign in to Veratheon'}
        </h1>
      </div>

      {mode !== 'forgot' && (
        <>
          <div className="space-y-2.5">
            <button
              type="button"
              onClick={onGitHub}
              disabled={busy !== null}
              className="flex w-full items-center justify-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
            >
              <GitHubIcon />
              <span>{busy === 'github' ? 'Redirecting to GitHub…' : 'Continue with GitHub'}</span>
            </button>

            {googleEnabled && (
              <button
                type="button"
                onClick={onGoogle}
                disabled={busy !== null}
                className="flex w-full items-center justify-center gap-2 rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2.5 text-sm font-semibold text-[var(--text-strong)] hover:border-[var(--accent)] disabled:opacity-50"
              >
                <GoogleIcon />
                <span>{busy === 'google' ? 'Redirecting to Google…' : 'Continue with Google'}</span>
              </button>
            )}
          </div>

          <div className="my-5 flex items-center gap-3 text-[11px] uppercase tracking-wider text-[var(--faint)]">
            <span className="h-px flex-1 bg-[var(--line)]" />
            <span>or email</span>
            <span className="h-px flex-1 bg-[var(--line)]" />
          </div>
        </>
      )}

      <form onSubmit={onSubmit} className="space-y-3.5">
        <label className="block text-xs text-[var(--dim)]">
          Email
          <input
            type="email"
            required
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="mt-1.5 w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2 text-sm text-[var(--text)] outline-none focus:border-[var(--accent)]"
          />
        </label>

        {mode !== 'forgot' && (
          <label className="block text-xs text-[var(--dim)]">
            <span className="flex items-center justify-between">
              <span>Password</span>
              {mode === 'signin' ? (
                <button
                  type="button"
                  onClick={() => {
                    setMode('forgot');
                    setError('');
                    setNotice('');
                  }}
                  className="text-[11px] text-[var(--dim)] underline hover:text-[var(--text)]"
                >
                  Forgot password?
                </button>
              ) : (
                <span className="text-[11px] text-[var(--faint)]">12+ characters</span>
              )}
            </span>
            <input
              type="password"
              required
              minLength={mode === 'signup' ? 12 : undefined}
              autoComplete={mode === 'signin' ? 'current-password' : 'new-password'}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className="mt-1.5 w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2 text-sm text-[var(--text)] outline-none focus:border-[var(--accent)]"
            />
          </label>
        )}

        {error && (
          <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
            {error}
          </p>
        )}

        {notice && (
          <p className="rounded-md border border-[var(--ok)]/40 bg-[var(--ok)]/10 px-3 py-2 text-xs text-[var(--ok)]">
            {notice}
          </p>
        )}

        <button
          type="submit"
          disabled={busy !== null}
          className="w-full rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2 text-sm font-medium text-[var(--text)] hover:border-[var(--accent)] disabled:opacity-50"
        >
          {busy === 'email'
            ? 'Working…'
            : mode === 'forgot'
              ? 'Send reset link'
              : mode === 'signin'
                ? 'Sign in with email'
                : 'Create account with email'}
        </button>
      </form>

      <div className="mt-4 text-center text-xs text-[var(--dim)]">
        {mode === 'signin' ? (
          <button
            type="button"
            onClick={() => {
              setMode('signup');
              setError('');
              setNotice('');
            }}
            className="underline hover:text-[var(--text)]"
          >
            Need an email account? Create one
          </button>
        ) : (
          <button
            type="button"
            onClick={() => {
              setMode('signin');
              setError('');
              setNotice('');
            }}
            className="underline hover:text-[var(--text)]"
          >
            Back to sign in
          </button>
        )}
      </div>
    </div>
  );
}
