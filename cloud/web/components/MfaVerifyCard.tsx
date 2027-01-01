'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { KeyRound, ShieldCheck } from 'lucide-react';
import { createClient } from '@/lib/supabase/client';

export function MfaVerifyCard({
  email,
  nextPath,
  factorId,
}: {
  email: string;
  nextPath: string;
  factorId: string;
}) {
  const router = useRouter();
  const [mode, setMode] = useState<'totp' | 'recovery'>('totp');
  const [code, setCode] = useState('');
  const [recoveryCode, setRecoveryCode] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function onVerifyTotp(e: React.FormEvent) {
    e.preventDefault();
    const clean = code.replace(/\D/g, '');
    if (clean.length !== 6) {
      setError('Enter the 6-digit code from your authenticator app.');
      return;
    }
    setError('');
    setBusy(true);
    try {
      const supabase = createClient();
      let targetFactorId = factorId;
      if (!targetFactorId) {
        const { data: listed } = await supabase.auth.mfa.listFactors();
        const verified = listed?.totp?.find((f) => f.status === 'verified');
        targetFactorId = verified?.id || '';
      }
      if (!targetFactorId) {
        setError('No verified authenticator factor was found for this account.');
        return;
      }

      const { error: verErr } = await supabase.auth.mfa.challengeAndVerify({
        factorId: targetFactorId,
        code: clean,
      });
      if (verErr) {
        setError(verErr.message || 'Invalid code. Try again.');
        return;
      }

      if (nextPath.startsWith('/app/') && !/^\/app\/security(?:[/?#]|$)/.test(nextPath)) {
        window.location.assign(nextPath);
      } else {
        router.push(nextPath);
        router.refresh();
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Verification failed.');
    } finally {
      setBusy(false);
    }
  }

  async function onUseRecovery(e: React.FormEvent) {
    e.preventDefault();
    if (!recoveryCode.trim()) {
      setError('Enter one of your backup recovery codes.');
      return;
    }
    setError('');
    setBusy(true);
    try {
      const res = await fetch('/api/mfa/recover', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ code: recoveryCode.trim() }),
      });
      const data = (await res.json().catch(() => ({}))) as { ok?: boolean; error?: string };
      if (!res.ok || !data.ok) {
        setError(data.error || 'Invalid or already-used recovery code.');
        return;
      }

      const supabase = createClient();
      const { error: refreshErr } = await supabase.auth.refreshSession();
      if (refreshErr) {
        setError('Authenticator was cleared, but your session could not refresh. Sign in again to continue.');
        return;
      }
      router.push(`/auth/mfa/setup?recovered=1&next=${encodeURIComponent(nextPath)}`);
      router.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Recovery failed.');
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="mx-auto mt-14 max-w-sm rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
      <div className="mb-4 flex items-center gap-2.5">
        {mode === 'totp' ? (
          <ShieldCheck className="h-5 w-5 text-[var(--accent)]" />
        ) : (
          <KeyRound className="h-5 w-5 text-[var(--warn)]" />
        )}
        <div>
          <h1 className="text-base font-semibold text-[var(--text-strong)]">
            {mode === 'totp' ? 'Two-factor check' : 'Use a recovery code'}
          </h1>
          <p className="font-mono text-[11px] text-[var(--dim)]">{email}</p>
        </div>
      </div>

      {mode === 'totp' ? (
        <form onSubmit={onVerifyTotp} className="space-y-4">
          <p className="text-xs leading-relaxed text-[var(--dim)]">
            Enter the 6-digit code from your authenticator app to continue.
          </p>

          <input
            type="text"
            inputMode="numeric"
            autoComplete="one-time-code"
            aria-label="6-digit authenticator code"
            pattern="[0-9]*"
            maxLength={6}
            autoFocus
            placeholder="000000"
            value={code}
            onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
            className="w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5 text-center font-mono text-xl tracking-[0.35em] text-[var(--text-strong)] outline-none focus:border-[var(--accent)]"
          />

          {error && (
            <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
              {error}
            </p>
          )}

          <button
            type="submit"
            disabled={busy || code.length !== 6}
            className="w-full rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
          >
            {busy ? 'Verifying…' : 'Verify'}
          </button>

          <div className="pt-1 text-center">
            <button
              type="button"
              onClick={() => {
                setMode('recovery');
                setError('');
              }}
              className="text-xs text-[var(--dim)] underline hover:text-[var(--text)]"
            >
              Lost your authenticator? Use a recovery code
            </button>
          </div>
        </form>
      ) : (
        <form onSubmit={onUseRecovery} className="space-y-4">
          <p className="text-xs leading-relaxed text-[var(--dim)]">
            Enter one of the 8 single-use backup codes you saved when turning on 2FA. This removes your lost authenticator so you can pair a new one.
          </p>

          <input
            type="text"
            aria-label="Backup recovery code"
            autoFocus
            autoCapitalize="characters"
            autoCorrect="off"
            spellCheck={false}
            placeholder="XXXXX-XXXXX"
            value={recoveryCode}
            onChange={(e) => setRecoveryCode(e.target.value)}
            className="w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5 text-center font-mono text-base tracking-widest text-[var(--text-strong)] uppercase outline-none focus:border-[var(--accent)]"
          />

          {error && (
            <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
              {error}
            </p>
          )}

          <button
            type="submit"
            disabled={busy || !recoveryCode.trim()}
            className="w-full rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
          >
            {busy ? 'Checking code…' : 'Recover account'}
          </button>

          <div className="pt-1 text-center">
            <button
              type="button"
              onClick={() => {
                setMode('totp');
                setError('');
              }}
              className="text-xs text-[var(--dim)] underline hover:text-[var(--text)]"
            >
              Back to 6-digit authenticator code
            </button>
          </div>
        </form>
      )}

      <div className="mt-5 border-t border-[var(--line)] pt-4 text-center">
        <form
          action="/auth/signout"
          method="post"
          onSubmit={async (e) => {
            e.preventDefault();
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
                await createClient().auth.signOut({ scope: 'local' }).catch(() => {});
              }
            } catch {
              await createClient().auth.signOut({ scope: 'local' }).catch(() => {});
            }
            window.location.assign('/');
          }}
        >
          <button type="submit" className="text-xs text-[var(--faint)] hover:text-[var(--text)]">
            Sign out of this account
          </button>
        </form>
      </div>
    </div>
  );
}
