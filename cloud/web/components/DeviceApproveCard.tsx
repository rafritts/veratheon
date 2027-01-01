'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { CheckCircle2, Terminal } from 'lucide-react';

type DevicePreview = {
  host_id: string;
  host_name: string;
  os: string;
  relinking: boolean;
  existing_name: string;
};

function formatCode(raw: string): string {
  const compact = raw.trim().toUpperCase().replace(/[^A-Z0-9]/g, '');
  return compact.length === 8 ? `${compact.slice(0, 4)}-${compact.slice(4)}` : raw.trim().toUpperCase();
}

export function DeviceApproveCard({ initialCode, email }: { initialCode: string; email: string }) {
  const [code, setCode] = useState(initialCode.toUpperCase());
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [approvedHost, setApprovedHost] = useState<string | null>(null);
  const [preview, setPreview] = useState<DevicePreview | null>(null);

  useEffect(() => {
    const normalized = formatCode(code);
    if (!/^[A-Z0-9]{4}-[A-Z0-9]{4}$/.test(normalized)) {
      setPreview(null);
      return;
    }
    let cancelled = false;
    fetch(`/api/device/approve?code=${encodeURIComponent(normalized)}`)
      .then(async (r) => (r.ok ? ((await r.json()) as DevicePreview) : null))
      .then((data) => {
        if (!cancelled) setPreview(data);
      })
      .catch(() => {
        if (!cancelled) setPreview(null);
      });
    return () => {
      cancelled = true;
    };
  }, [code]);

  async function onApprove(e: React.FormEvent) {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      const res = await fetch('/api/device/approve', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ user_code: formatCode(code) }),
      });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        setError(data.error || 'Could not approve code');
        return;
      }
      setApprovedHost(data.host_name || data.host_id || 'your machine');
    } catch {
      setError('Network error while approving device');
    } finally {
      setBusy(false);
    }
  }

  if (approvedHost) {
    return (
      <div className="mx-auto mt-16 max-w-md rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6 text-center">
        <CheckCircle2 className="mx-auto h-8 w-8 text-[var(--ok)]" />
        <h1 className="mt-3 text-base font-semibold text-[var(--text-strong)]">Machine linked</h1>
        <p className="mt-1.5 text-xs text-[var(--dim)]">
          <span className="font-mono text-[var(--text)]">{approvedHost}</span> is now connected to <span className="font-mono">{email}</span>. You can return to your terminal.
        </p>
        <Link
          href="/app"
          className="mt-5 inline-flex items-center justify-center rounded-md bg-[var(--accent)] px-4 py-2 text-xs font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
        >
          Open Machines Dashboard
        </Link>
      </div>
    );
  }

  return (
    <div className="mx-auto mt-16 max-w-md rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
      <div className="flex items-center gap-2.5">
        <Terminal className="h-5 w-5 text-[var(--accent)]" />
        <h1 className="text-base font-semibold text-[var(--text-strong)]">Authorize a Veratheon host</h1>
      </div>
      <p className="mt-2 text-xs leading-relaxed text-[var(--dim)]">
        Confirm the code shown on your machine (or by <code className="rounded bg-[var(--panel-2)] px-1 py-0.5 text-[var(--text)]">veratheon link</code>) matches below to save it to <span className="font-mono text-[var(--text)]">{email}</span>. Only host metadata (name, status, Tailscale URL) syncs here — never terminal output or files.
      </p>

      <form onSubmit={onApprove} className="mt-5 space-y-4">
        <label className="block text-xs text-[var(--dim)]">
          Device code
          <input
            type="text"
            required
            placeholder="XXXX-XXXX"
            value={code}
            onChange={(e) => setCode(e.target.value.toUpperCase())}
            className="mt-1.5 w-full rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5 text-center font-mono text-lg tracking-widest text-[var(--text-strong)] outline-none focus:border-[var(--accent)]"
          />
        </label>

        {preview && (
          <div className="rounded-md border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5 text-xs text-[var(--dim)]">
            <div className="flex items-center justify-between gap-2">
              <span>Machine</span>
              <span className="font-mono text-[var(--text-strong)]">{preview.host_name}</span>
            </div>
            {preview.os && (
              <div className="mt-1 flex items-center justify-between gap-2">
                <span>Platform</span>
                <span className="font-mono text-[var(--text)]">{preview.os}</span>
              </div>
            )}
            {preview.relinking && (
              <p className="mt-1.5 text-[11px] text-[var(--warn)]">
                Re-linking existing host {preview.existing_name || preview.host_name}. Only approve if you started linking this machine.
              </p>
            )}
          </div>
        )}

        {error && (
          <p className="rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3 py-2 text-xs text-[var(--bad)]">
            {error}
          </p>
        )}

        <button
          type="submit"
          disabled={busy || !code.trim()}
          className="w-full rounded-md bg-[var(--accent)] px-4 py-2 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)] disabled:opacity-50"
        >
          {busy ? 'Approving…' : 'Approve machine'}
        </button>
      </form>
    </div>
  );
}
