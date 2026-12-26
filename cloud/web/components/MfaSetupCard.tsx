'use client';

import { useState } from 'react';
import { useRouter } from 'next/navigation';
import { ShieldAlert, ShieldCheck, Smartphone } from 'lucide-react';
import { MfaEnrollFlow } from './MfaEnrollFlow';

export function MfaSetupCard({
  email,
  nextPath,
  recovered = false,
}: {
  email: string;
  nextPath: string;
  recovered?: boolean;
}) {
  const router = useRouter();
  const [step, setStep] = useState<'pitch' | 'confirm-skip' | 'enroll'>(recovered ? 'enroll' : 'pitch');
  const [skipping, setSkipping] = useState(false);
  const [error, setError] = useState('');

  function finish() {
    if (nextPath.startsWith('/app/') && !/^\/app\/security(?:[/?#]|$)/.test(nextPath)) {
      window.location.assign(nextPath);
    } else {
      router.push(nextPath);
      router.refresh();
    }
  }

  async function confirmSkip() {
    setSkipping(true);
    setError('');
    try {
      const res = await fetch('/api/mfa/dismiss', { method: 'POST' });
      if (!res.ok) {
        setError('Could not save your preference — try again.');
        setSkipping(false);
        return;
      }
      finish();
    } catch {
      setError('Network error — try again.');
      setSkipping(false);
    }
  }

  return (
    <div className="mx-auto mt-10 max-w-lg rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6 sm:p-7">
      {recovered && (
        <div className="mb-5 flex items-start gap-2.5 rounded-lg border border-[var(--warn)]/40 bg-[var(--warn)]/10 p-3 text-xs text-[var(--text)]">
          <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-[var(--warn)]" />
          <p>
            Your previous authenticator was cleared using a recovery code. Pair your new device below to re-enable two-factor auth.
          </p>
        </div>
      )}

      {step === 'pitch' && (
        <div className="space-y-5">
          <div className="flex items-center gap-2">
            <span className="inline-flex items-center gap-1.5 rounded-full border border-[var(--accent)]/40 bg-[var(--accent)]/10 px-2.5 py-0.5 text-[11px] font-semibold text-[var(--accent)]">
              <ShieldCheck className="h-3.5 w-3.5" />
              Strongly recommended
            </span>
          </div>

          <div>
            <h1 className="text-xl font-semibold leading-snug text-[var(--text-strong)]">
              You are going to secure remote shell access to your machine behind two-factor auth, RIGHT???
            </h1>
            <p className="mt-2.5 text-sm leading-relaxed text-[var(--dim)]">
              Takes about 20 seconds with Google Authenticator, 1Password, Authy, or Apple Passwords. You&apos;ll only enter a code on new browsers — not every five minutes.
            </p>
          </div>

          <ol className="space-y-2.5 rounded-lg border border-[var(--line)] bg-[var(--bg)] p-4 text-xs text-[var(--dim)]">
            <li className="flex items-start gap-2.5">
              <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--line)] bg-[var(--panel-2)] font-mono text-[11px] font-semibold text-[var(--text-strong)]">
                1
              </span>
              <span className="pt-0.5">
                Grab your phone or password manager and open your authenticator app.
              </span>
            </li>
            <li className="flex items-start gap-2.5">
              <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--line)] bg-[var(--panel-2)] font-mono text-[11px] font-semibold text-[var(--text-strong)]">
                2
              </span>
              <span className="pt-0.5">
                Scan the QR code we generate (or copy the manual setup key).
              </span>
            </li>
            <li className="flex items-start gap-2.5">
              <span className="flex h-5 w-5 shrink-0 items-center justify-center rounded-full border border-[var(--line)] bg-[var(--panel-2)] font-mono text-[11px] font-semibold text-[var(--text-strong)]">
                3
              </span>
              <span className="pt-0.5">
                Type one 6-digit code and stash your 8 backup recovery codes somewhere safe.
              </span>
            </li>
          </ol>

          <div className="flex flex-col gap-2.5 pt-1">
            <button
              type="button"
              onClick={() => setStep('enroll')}
              className="flex w-full items-center justify-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
            >
              <Smartphone className="h-4 w-4" />
              Set up Authenticator
            </button>
            <button
              type="button"
              onClick={() => setStep('confirm-skip')}
              className="w-full rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2 text-xs font-medium text-[var(--dim)] hover:text-[var(--text)]"
            >
              Skip for now
            </button>
          </div>
        </div>
      )}

      {step === 'confirm-skip' && (
        <div className="space-y-5">
          <div className="flex items-center gap-2 text-[var(--warn)]">
            <ShieldAlert className="h-5 w-5" />
            <span className="text-xs font-semibold uppercase tracking-wider">Hold on a second</span>
          </div>

          <div>
            <h1 className="text-xl font-semibold leading-snug text-[var(--text-strong)]">
              Wait, you&apos;re really not going to{' '}
              <em className="italic text-[var(--warn)]">secure remote shell access to your machine</em> behind two-factor auth???
            </h1>
            <p className="mt-2.5 text-xs leading-relaxed text-[var(--dim)]">
              Your personal Tailscale network still stands between the internet and your box, so we won&apos;t stop you — and you can turn 2FA on anytime in Security.
            </p>
          </div>

          {error && (
            <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
              {error}
            </p>
          )}

          <div className="flex flex-col gap-2.5 pt-1">
            <button
              type="button"
              disabled={skipping}
              onClick={() => setStep('enroll')}
              className="w-full rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
            >
              Ok fine, I just didn&apos;t want to get my phone
            </button>
            <button
              type="button"
              disabled={skipping}
              onClick={confirmSkip}
              className="w-full rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2 text-xs font-medium text-[var(--dim)] hover:text-[var(--text)] disabled:opacity-50"
            >
              {skipping ? 'Living dangerously…' : "Yeah, I don't care"}
            </button>
          </div>
        </div>
      )}

      {step === 'enroll' && (
        <div className="space-y-4">
          <div>
            <h1 className="text-lg font-semibold text-[var(--text-strong)]">Pair your authenticator app</h1>
            <p className="mt-1 text-xs text-[var(--dim)]">
              Signed in as <span className="font-mono text-[var(--text)]">{email}</span>
            </p>
          </div>
          <MfaEnrollFlow
            email={email}
            onComplete={finish}
            onCancel={() => setStep(recovered ? 'confirm-skip' : 'pitch')}
            cancelLabel={recovered ? 'Skip for now' : 'Back'}
            continueLabel="I've saved these — open Veratheon"
          />
        </div>
      )}
    </div>
  );
}
