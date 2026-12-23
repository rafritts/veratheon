'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { createClient } from '@/lib/supabase/client';

export function AuthForm({ nextPath }: { nextPath: string }) {
  const router = useRouter();
  const [mode, setMode] = useState<'signin' | 'signup'>('signin');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      const supabase = createClient();
      const res =
        mode === 'signin'
          ? await supabase.auth.signInWithPassword({ email: email.trim(), password })
          : await supabase.auth.signUp({ email: email.trim(), password });

      if (res.error) {
        setError(res.error.message);
        return;
      }
      router.push(nextPath);
      router.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Authentication failed');
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto mt-14 max-w-sm rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
      <div className="mb-5 flex items-center gap-2.5">
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src="/mark.svg" alt="" width={24} height={16} className="brand-mark" />
        <h1 className="text-base font-semibold text-[var(--text-strong)]">
          {mode === 'signin' ? 'Sign in to Veratheon' : 'Create your Veratheon account'}
        </h1>
      </div>

      <form onSubmit={onSubmit} className="space-y-4">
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

        <label className="block text-xs text-[var(--dim)]">
          Password
          <input
            type="password"
            required
            minLength={8}
            autoComplete={mode === 'signin' ? 'current-password' : 'new-password'}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="mt-1.5 w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2 text-sm text-[var(--text)] outline-none focus:border-[var(--accent)]"
          />
        </label>

        {error && (
          <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
            {error}
          </p>
        )}

        <button
          type="submit"
          disabled={busy}
          className="w-full rounded-md bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
        >
          {busy ? 'Working…' : mode === 'signin' ? 'Sign in' : 'Create account'}
        </button>
      </form>

      <div className="mt-5 border-t border-[var(--line)] pt-4 text-center text-xs text-[var(--dim)]">
        {mode === 'signin' ? (
          <button type="button" onClick={() => { setMode('signup'); setError(''); }} className="hover:text-[var(--text)] underline">
            Need an account? Create one
          </button>
        ) : (
          <button type="button" onClick={() => { setMode('signin'); setError(''); }} className="hover:text-[var(--text)] underline">
            Already have an account? Sign in
          </button>
        )}
      </div>
    </div>
  );
}
