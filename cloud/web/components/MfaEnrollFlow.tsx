'use client';

import { useEffect, useState } from 'react';
import { Check, Download, KeyRound, Loader2, ShieldCheck } from 'lucide-react';
import { createClient } from '@/lib/supabase/client';
import { CopyButton } from './CopyButton';

function normalizeQrDataUri(raw: string): string {
  if (!raw) return '';
  const prefix = 'data:image/svg+xml;utf-8,';
  if (raw.startsWith(prefix)) {
    const body = raw.slice(prefix.length);
    if (body.trimStart().startsWith('<')) {
      return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(body)}`;
    }
  }
  return raw;
}

export function RecoveryCodesBox({
  codes,
  email,
  onContinue,
  continueLabel = "I've saved these — continue",
}: {
  codes: string[];
  email: string;
  onContinue: () => void;
  continueLabel?: string;
}) {
  const [confirmed, setConfirmed] = useState(false);
  const plainText = [
    'Veratheon two-factor recovery codes',
    ...(email ? [`Account: ${email}`] : []),
    `Generated: ${new Date().toISOString()}`,
    '',
    ...codes,
    '',
    'Each code can be used once if you lose access to your authenticator app.',
  ].join('\n');

  function downloadTxt() {
    const blob = new Blob([plainText], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'veratheon-recovery-codes.txt';
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start gap-2.5 rounded-lg border border-[var(--ok)]/40 bg-[var(--ok)]/10 p-3 text-xs text-[var(--text)]">
        <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
        <div>
          <p className="font-semibold text-[var(--text-strong)]">Save your backup recovery codes</p>
          <p className="mt-0.5 text-[var(--dim)]">
            These are shown <strong className="text-[var(--text)]">once</strong>. If you ever lose your phone, any one of these codes lets you back in and pair a new device.
          </p>
        </div>
      </div>

      <div className="grid grid-cols-2 gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] p-3 font-mono text-xs text-[var(--text-strong)]">
        {codes.map((c) => (
          <div key={c} className="rounded border border-[var(--line)]/60 bg-[var(--panel)] px-2.5 py-1.5 text-center tracking-wider">
            {c}
          </div>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <CopyButton text={codes.join('\n')} label="Copy all" />
        <button
          type="button"
          onClick={downloadTxt}
          className="inline-flex items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-2.5 py-1 text-xs font-medium text-[var(--dim)] hover:border-[var(--accent)] hover:text-[var(--text)]"
        >
          <Download className="h-3.5 w-3.5" />
          Download .txt
        </button>
      </div>

      <label className="flex cursor-pointer items-center gap-2.5 text-xs text-[var(--dim)]">
        <input
          type="checkbox"
          checked={confirmed}
          onChange={(e) => setConfirmed(e.target.checked)}
          className="h-4 w-4 rounded border-[var(--line)] accent-[var(--accent)]"
        />
        <span>I saved these somewhere safe (password manager, printed, or encrypted notes).</span>
      </label>

      <button
        type="button"
        disabled={!confirmed}
        onClick={onContinue}
        className="flex w-full items-center justify-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-40"
      >
        <Check className="h-4 w-4" />
        {continueLabel}
      </button>
    </div>
  );
}

type EnrollResult = { id: string; qrCode: string; secret: string };
let inflightEnroll: Promise<EnrollResult> | null = null;

async function beginTotpEnroll(): Promise<EnrollResult> {
  if (inflightEnroll) return inflightEnroll;
  inflightEnroll = (async () => {
    const supabase = createClient();
    // Clean up any abandoned unverified TOTP factors before creating a fresh enrollment.
    const { data: listed } = await supabase.auth.mfa.listFactors();
    const stale = (listed?.all ?? []).filter(
      (f) => f.factor_type === 'totp' && f.status === 'unverified',
    );
    for (const f of stale) {
      await supabase.auth.mfa.unenroll({ factorId: f.id });
    }
    const { data, error: enrollErr } = await supabase.auth.mfa.enroll({
      factorType: 'totp',
      friendlyName: 'Authenticator app',
      issuer: 'Veratheon',
    });
    if (enrollErr || !data) {
      throw new Error(enrollErr?.message || 'Could not start authenticator setup.');
    }
    return {
      id: data.id,
      qrCode: normalizeQrDataUri(data.totp.qr_code),
      secret: data.totp.secret,
    };
  })().finally(() => {
    inflightEnroll = null;
  });
  return inflightEnroll;
}

export function MfaEnrollFlow({
  email,
  onComplete,
  onCancel,
  cancelLabel = 'Back',
  continueLabel = "I've saved these — continue",
}: {
  email: string;
  onComplete: () => void;
  onCancel?: () => void;
  cancelLabel?: string;
  continueLabel?: string;
}) {
  const [loading, setLoading] = useState(true);
  const [factorId, setFactorId] = useState('');
  const [qrCode, setQrCode] = useState('');
  const [secret, setSecret] = useState('');
  const [code, setCode] = useState('');
  const [verifying, setVerifying] = useState(false);
  const [error, setError] = useState('');
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [codesFailed, setCodesFailed] = useState(false);
  const [retryingCodes, setRetryingCodes] = useState(false);

  useEffect(() => {
    let cancelled = false;
    async function startEnroll() {
      setLoading(true);
      setError('');
      try {
        const res = await beginTotpEnroll();
        if (cancelled) return;
        setFactorId(res.id);
        setQrCode(res.qrCode);
        setSecret(res.secret);
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Could not start authenticator setup.');
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    void startEnroll();
    return () => {
      cancelled = true;
    };
  }, []);

  async function onVerify(e: React.FormEvent) {
    e.preventDefault();
    const clean = code.replace(/\D/g, '');
    if (clean.length !== 6) {
      setError('Enter the 6-digit code from your authenticator app.');
      return;
    }
    setError('');
    setVerifying(true);
    try {
      const supabase = createClient();
      const { error: verErr } = await supabase.auth.mfa.challengeAndVerify({
        factorId,
        code: clean,
      });
      if (verErr) {
        setError(verErr.message || 'That code did not match. Check the clock on your device and try the next code.');
        return;
      }

      const res = await fetch('/api/mfa/recovery-codes', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      });
      if (res.ok) {
        const payload = (await res.json()) as { codes?: string[] };
        if (Array.isArray(payload.codes) && payload.codes.length > 0) {
          setRecoveryCodes(payload.codes);
          return;
        }
      }
      setCodesFailed(true);
      setError('Two-factor authentication is enabled, but backup recovery codes could not be generated right now.');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Verification failed.');
    } finally {
      setVerifying(false);
    }
  }

  async function retryRecoveryCodes() {
    setRetryingCodes(true);
    setError('');
    try {
      const res = await fetch('/api/mfa/recovery-codes', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
      });
      if (res.ok) {
        const payload = (await res.json()) as { codes?: string[] };
        if (Array.isArray(payload.codes) && payload.codes.length > 0) {
          setCodesFailed(false);
          setRecoveryCodes(payload.codes);
          return;
        }
      }
      setError('Still could not generate recovery codes. You can generate them anytime from Security settings.');
    } catch {
      setError('Network error while generating recovery codes.');
    } finally {
      setRetryingCodes(false);
    }
  }

  if (recoveryCodes) {
    return (
      <RecoveryCodesBox
        codes={recoveryCodes}
        email={email}
        onContinue={onComplete}
        continueLabel={continueLabel}
      />
    );
  }

  if (codesFailed) {
    return (
      <div className="space-y-4">
        <div className="flex items-start gap-2.5 rounded-lg border border-[var(--warn)]/40 bg-[var(--warn)]/10 p-3 text-xs text-[var(--text)]">
          <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
          <div>
            <p className="font-semibold text-[var(--text-strong)]">Authenticator enabled</p>
            <p className="mt-0.5 text-[var(--dim)]">
              {error || 'Backup recovery codes could not be generated right now. Retry below or generate them in Security settings.'}
            </p>
          </div>
        </div>
        <div className="flex flex-col gap-2 sm:flex-row">
          <button
            type="button"
            disabled={retryingCodes}
            onClick={retryRecoveryCodes}
            className="flex-1 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
          >
            {retryingCodes ? 'Generating codes…' : 'Retry generating recovery codes'}
          </button>
          <button
            type="button"
            disabled={retryingCodes}
            onClick={onComplete}
            className="rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2.5 text-xs font-medium text-[var(--dim)] hover:text-[var(--text)] disabled:opacity-50"
          >
            Continue anyway
          </button>
        </div>
      </div>
    );
  }

  if (loading) {
    return (
      <div className="flex flex-col items-center justify-center gap-3 py-10 text-xs text-[var(--dim)]">
        <Loader2 className="h-5 w-5 animate-spin text-[var(--accent)]" />
        <span>Generating your authenticator QR code…</span>
      </div>
    );
  }

  return (
    <form onSubmit={onVerify} className="space-y-5">
      {qrCode && (
        <div className="flex flex-col items-center gap-3">
          <div className="rounded-xl border border-[var(--line)] bg-white p-3.5 shadow-sm">
            {/* eslint-disable-next-line @next/next/no-img-element */}
            <img src={qrCode} alt="Scan this QR code in your authenticator app" width={192} height={192} className="block h-48 w-48" />
          </div>
          <p className="text-center text-xs text-[var(--dim)]">
            Scan with Google Authenticator, 1Password, Apple Passwords, or Authy.
          </p>
        </div>
      )}

      {secret && (
        <div className="rounded-lg border border-[var(--line)] bg-[var(--bg)] p-3">
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-[11px] font-medium uppercase tracking-wider text-[var(--dim)]">
              <KeyRound className="h-3 w-3" />
              Or enter key manually
            </span>
            <CopyButton text={secret} label="Copy key" />
          </div>
          <code className="block break-all font-mono text-xs text-[var(--text)]">{secret}</code>
        </div>
      )}

      <label className="block text-xs text-[var(--dim)]">
        Enter the 6-digit code to confirm
        <input
          type="text"
          inputMode="numeric"
          autoComplete="one-time-code"
          pattern="[0-9]*"
          maxLength={6}
          autoFocus
          placeholder="000000"
          value={code}
          onChange={(e) => setCode(e.target.value.replace(/\D/g, '').slice(0, 6))}
          className="mt-1.5 w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5 text-center font-mono text-xl tracking-[0.35em] text-[var(--text-strong)] outline-none focus:border-[var(--accent)]"
        />
      </label>

      {error && (
        <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
          {error}
        </p>
      )}

      <div className="flex flex-col gap-2 sm:flex-row">
        {onCancel && (
          <button
            type="button"
            onClick={onCancel}
            disabled={verifying}
            className="rounded-md border border-[var(--line)] bg-[var(--panel-2)] px-4 py-2.5 text-xs font-medium text-[var(--dim)] hover:text-[var(--text)] disabled:opacity-50"
          >
            {cancelLabel}
          </button>
        )}
        <button
          type="submit"
          disabled={verifying || code.length !== 6 || !factorId}
          className="flex-1 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
        >
          {verifying ? 'Verifying…' : 'Verify and enable 2FA'}
        </button>
      </div>
    </form>
  );
}
