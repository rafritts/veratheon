'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { KeyRound, RefreshCw, ShieldAlert, ShieldCheck, Smartphone, Trash2 } from 'lucide-react';
import { createClient } from '@/lib/supabase/client';
import { MfaEnrollFlow, RecoveryCodesBox } from './MfaEnrollFlow';

interface FactorSummary {
  id: string;
  friendlyName: string;
  createdAt: string;
}

export function MfaSecurityPanel({
  email,
  initialFactors,
  initialRemainingCodes,
}: {
  email: string;
  initialFactors: FactorSummary[];
  initialRemainingCodes: number;
}) {
  const router = useRouter();
  const [factors, setFactors] = useState<FactorSummary[]>(initialFactors);
  const [remainingCodes, setRemainingCodes] = useState(initialRemainingCodes);
  const [enrolling, setEnrolling] = useState(false);
  const [freshCodes, setFreshCodes] = useState<string[] | null>(null);
  const [busy, setBusy] = useState<'regen' | 'remove' | 'delete' | null>(null);
  const [deleteConfirm, setDeleteConfirm] = useState('');
  const [error, setError] = useState('');

  const enabled = factors.length > 0;

  async function regenerateCodes() {
    if (
      remainingCodes > 0 &&
      !confirm('Generate 8 new recovery codes? Any unused codes from before will immediately stop working.')
    ) {
      return;
    }
    setBusy('regen');
    setError('');
    try {
      const res = await fetch('/api/mfa/recovery-codes', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      });
      const data = (await res.json().catch(() => ({}))) as { codes?: string[]; remaining?: number; error?: string };
      if (!res.ok || !Array.isArray(data.codes)) {
        setError(data.error || 'Could not regenerate recovery codes.');
        return;
      }
      setFreshCodes(data.codes);
      setRemainingCodes(data.remaining ?? data.codes.length);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not regenerate recovery codes.');
    } finally {
      setBusy(null);
    }
  }

  async function removeFactor(factor: FactorSummary) {
    if (
      !confirm(
        `Remove "${factor.friendlyName}" and turn off two-factor authentication? Your backup recovery codes will also be invalidated.`,
      )
    ) {
      return;
    }
    setBusy('remove');
    setError('');
    try {
      const supabase = createClient();
      const { error: unenrollErr } = await supabase.auth.mfa.unenroll({ factorId: factor.id });
      if (unenrollErr) {
        setError(unenrollErr.message || 'Could not remove authenticator.');
        return;
      }
      const { error: refreshErr } = await supabase.auth.refreshSession();
      const remaining = factors.filter((f) => f.id !== factor.id);
      if (remaining.length === 0) {
        const delRes = await fetch('/api/mfa/recovery-codes', { method: 'DELETE' });
        if (!delRes.ok) {
          setError('Authenticator removed, but backup recovery codes could not be cleared.');
        } else {
          setRemainingCodes(0);
          if (refreshErr) {
            setError('Authenticator removed, but your session could not refresh. Reload the page.');
          }
        }
      } else if (refreshErr) {
        setError('Authenticator removed, but your session could not refresh. Reload the page.');
      }
      setFactors(remaining);
      setFreshCodes(null);
      router.refresh();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not remove authenticator.');
    } finally {
      setBusy(null);
    }
  }

  async function deleteAccount() {
    if (deleteConfirm.trim() !== 'DELETE') return;
    setBusy('delete');
    setError('');
    try {
      const res = await fetch('/api/account', {
        method: 'DELETE',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ confirm: 'DELETE' }),
      });
      const data = (await res.json().catch(() => ({}))) as { error?: string };
      if (!res.ok) {
        setError(data.error || 'Could not delete account.');
        return;
      }
      try {
        navigator.serviceWorker?.controller?.postMessage({ t: 'veratheon-signout' });
      } catch {}
      window.location.href = '/';
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not delete account.');
    } finally {
      setBusy(null);
    }
  }

  return (
    <main className="mx-auto max-w-2xl px-4 py-8 sm:px-6">
      <div className="mb-6">
        <h1 className="text-xl font-semibold text-[var(--text-strong)]">Security</h1>
        <p className="mt-1 text-xs text-[var(--dim)]">
          Two-factor authentication for <span className="font-mono text-[var(--text)]">{email}</span>
        </p>
      </div>

      {error && (
        <p className="mb-5 rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3.5 py-2.5 text-xs text-[var(--bad)]">
          {error}
        </p>
      )}

      {freshCodes ? (
        <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
          <RecoveryCodesBox
            codes={freshCodes}
            email={email}
            onContinue={() => setFreshCodes(null)}
            continueLabel="Done"
          />
        </section>
      ) : enrolling ? (
        <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
          <h2 className="mb-4 text-base font-semibold text-[var(--text-strong)]">Set up Authenticator</h2>
          <MfaEnrollFlow
            email={email}
            onComplete={() => {
              setEnrolling(false);
              window.location.reload();
            }}
            onCancel={() => setEnrolling(false)}
            cancelLabel="Cancel"
            continueLabel="I've saved these — finish"
          />
        </section>
      ) : enabled ? (
        <div className="space-y-4">
          <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="flex items-start gap-3">
                <ShieldCheck className="mt-0.5 h-5 w-5 shrink-0 text-[var(--ok)]" />
                <div>
                  <div className="flex items-center gap-2">
                    <h2 className="text-sm font-semibold text-[var(--text-strong)]">Authenticator app</h2>
                    <span className="rounded-full border border-[var(--ok)]/40 bg-[var(--ok)]/10 px-2 py-0.5 text-[11px] font-medium text-[var(--ok)]">
                      Enabled
                    </span>
                  </div>
                  <p className="mt-1 text-xs text-[var(--dim)]">
                    Required on every new browser before opening machines, approving CLI logins, or changing settings.
                  </p>
                </div>
              </div>
            </div>

            <div className="mt-4 space-y-2 border-t border-[var(--line)] pt-4">
              {factors.map((f) => (
                <div
                  key={f.id}
                  className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3.5 py-2.5"
                >
                  <div className="flex items-center gap-2.5">
                    <Smartphone className="h-4 w-4 text-[var(--dim)]" />
                    <div>
                      <p className="text-xs font-medium text-[var(--text-strong)]">{f.friendlyName}</p>
                      <p className="text-[11px] text-[var(--faint)]">
                        Added {f.createdAt.slice(0, 10)}
                      </p>
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={busy !== null}
                    onClick={() => removeFactor(f)}
                    className="inline-flex items-center gap-1.5 rounded-md border border-[var(--line)] px-2.5 py-1.5 text-xs font-medium text-[var(--dim)] hover:border-[var(--bad)] hover:text-[var(--bad)] disabled:opacity-40"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {busy === 'remove' ? 'Removing…' : 'Remove'}
                  </button>
                </div>
              ))}
            </div>
          </section>

          <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div className="flex items-start gap-3">
                <KeyRound className="mt-0.5 h-5 w-5 shrink-0 text-[var(--dim)]" />
                <div>
                  <h2 className="text-sm font-semibold text-[var(--text-strong)]">Backup recovery codes</h2>
                  <p className="mt-1 text-xs text-[var(--dim)]">
                    <span className="font-mono text-[var(--text)]">{remainingCodes}</span> unused{' '}
                    {remainingCodes === 1 ? 'code' : 'codes'} left. Use one if you lose your authenticator app.
                  </p>
                </div>
              </div>
              <button
                type="button"
                disabled={busy !== null}
                onClick={regenerateCodes}
                className="inline-flex items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-3 py-1.5 text-xs font-medium text-[var(--text)] hover:border-[var(--accent)] disabled:opacity-40"
              >
                <RefreshCw className="h-3.5 w-3.5 text-[var(--dim)]" />
                {busy === 'regen' ? 'Generating…' : remainingCodes > 0 ? 'Regenerate codes' : 'Generate codes'}
              </button>
            </div>
          </section>
        </div>
      ) : (
        <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
          <div className="flex items-start gap-3">
            <ShieldAlert className="mt-0.5 h-5 w-5 shrink-0 text-[var(--warn)]" />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2">
                <h2 className="text-sm font-semibold text-[var(--text-strong)]">Two-factor authentication is off</h2>
              </div>
              <p className="mt-1.5 text-xs leading-relaxed text-[var(--dim)]">
                Add Google Authenticator, 1Password, Apple Passwords, or Authy so signing into Veratheon on a new browser takes a 6-digit code in addition to GitHub, Google, or email.
              </p>
              <button
                type="button"
                onClick={() => setEnrolling(true)}
                className="mt-4 inline-flex items-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2 text-xs font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
              >
                <Smartphone className="h-3.5 w-3.5" />
                Enable Authenticator 2FA
              </button>
            </div>
          </div>
        </section>
      )}

      <section className="mt-8 rounded-xl border border-[var(--bad)]/35 bg-[var(--panel)] p-5">
        <div className="flex items-start gap-3">
          <Trash2 className="mt-0.5 h-5 w-5 shrink-0 text-[var(--bad)]" />
          <div className="min-w-0 flex-1">
            <h2 className="text-sm font-semibold text-[var(--text-strong)]">Delete account</h2>
            <p className="mt-1 text-xs leading-relaxed text-[var(--dim)]">
              Permanently delete your <span className="font-mono text-[var(--text)]">veratheon.com</span> account, linked machine directory, host tokens, and 2FA settings. Your self-hosted machines and tmux sessions keep running untouched; run <code className="text-[var(--text)]">veratheon unlink</code> on any host to remove its local cloud config.
            </p>
            <div className="mt-4 flex flex-wrap items-center gap-2.5">
              <input
                type="text"
                value={deleteConfirm}
                onChange={(e) => setDeleteConfirm(e.target.value)}
                placeholder="Type DELETE to confirm"
                aria-label="Type DELETE to confirm account deletion"
                autoComplete="off"
                className="w-48 rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-1.5 font-mono text-xs text-[var(--text-strong)] placeholder:text-[var(--faint)] focus:border-[var(--bad)] focus:outline-none"
              />
              <button
                type="button"
                disabled={busy !== null || deleteConfirm.trim() !== 'DELETE'}
                onClick={deleteAccount}
                className="inline-flex items-center gap-1.5 rounded-md border border-[var(--bad)] bg-[var(--bad)]/15 px-3 py-1.5 text-xs font-semibold text-[var(--bad)] hover:bg-[var(--bad)]/25 disabled:cursor-not-allowed disabled:opacity-40"
              >
                <Trash2 className="h-3.5 w-3.5" />
                {busy === 'delete' ? 'Deleting…' : 'Delete account permanently'}
              </button>
            </div>
          </div>
        </div>
      </section>
    </main>
  );
}
