'use client';

import Link from 'next/link';
import { useEffect, useState } from 'react';
import { useRouter } from 'next/navigation';
import { ExternalLink, RefreshCw, Server, ShieldAlert, ShieldCheck, Terminal, Trash2 } from 'lucide-react';
import { CopyButton } from './CopyButton';

export interface HostRow {
  id: string;
  host_id: string;
  slug: string;
  name: string;
  color: string;
  kind: string;
  origin: string;
  reach_state: string;
  build: string;
  os: string;
  port: number;
  sessions_count: number;
  waiting_count: number;
  last_seen_at: string;
}

const COLOR_HEX: Record<string, string> = {
  red: '#ff5a5f',
  orange: '#ffb067',
  yellow: '#e8c766',
  green: '#4ec97b',
  teal: '#6fd6cf',
  blue: '#4d93d9',
  purple: '#c39bff',
  pink: '#ff92c8',
};

function seenAgo(iso: string, nowMs: number | null): { label: string; online: boolean } {
  if (nowMs === null) {
    return { label: iso.slice(0, 10), online: false };
  }
  const diffSec = Math.max(0, Math.floor((nowMs - new Date(iso).getTime()) / 1000));
  const online = diffSec < 180;
  if (diffSec < 60) return { label: 'just now', online };
  if (diffSec < 3600) return { label: `${Math.floor(diffSec / 60)}m ago`, online };
  if (diffSec < 86400) return { label: `${Math.floor(diffSec / 3600)}h ago`, online };
  return { label: `${Math.floor(diffSec / 86400)}d ago`, online };
}

export function HostsDashboard({
  initialHosts,
  email,
  hasMfa = false,
}: {
  initialHosts: HostRow[];
  email: string;
  hasMfa?: boolean;
}) {
  const router = useRouter();
  const [hosts, setHosts] = useState<HostRow[]>(initialHosts);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [errMsg, setErrMsg] = useState<string>('');
  const [nowMs, setNowMs] = useState<number | null>(null);

  useEffect(() => {
    setHosts(initialHosts);
  }, [initialHosts]);

  useEffect(() => {
    setNowMs(Date.now());
    const id = setInterval(() => setNowMs(Date.now()), 30_000);
    return () => clearInterval(id);
  }, []);

  async function removeHost(id: string, name: string) {
    if (!confirm(`Remove ${name} from your Veratheon dashboard? (Your machine keeps running locally.)`)) return;
    setBusyId(id);
    setErrMsg('');
    try {
      const res = await fetch(`/api/hosts/${encodeURIComponent(id)}`, { method: 'DELETE' });
      if (res.ok) {
        setHosts((prev) => prev.filter((h) => h.id !== id));
      } else {
        const body = (await res.json().catch(() => ({}))) as { error?: string };
        setErrMsg(body.error || `Could not remove ${name} (HTTP ${res.status}).`);
      }
    } catch {
      setErrMsg(`Could not reach server to remove ${name}.`);
    } finally {
      setBusyId(null);
    }
  }

  return (
    <main className="mx-auto max-w-5xl px-4 py-8 sm:px-6">
      <div className="mb-6 flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-xl font-semibold text-[var(--text-strong)]">Machines</h1>
          <p className="mt-1 text-xs text-[var(--dim)]">
            Signed in as <span className="font-mono text-[var(--text)]">{email}</span> · Terminals connect directly to your own hosts.
          </p>
        </div>
        <div className="flex items-center gap-2">
          <Link
            href="/app/security"
            className={`inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1.5 text-xs font-medium ${
              hasMfa
                ? 'border-[var(--ok)]/40 bg-[var(--ok)]/10 text-[var(--ok)]'
                : 'border-[var(--warn)]/40 bg-[var(--warn)]/10 text-[var(--warn)] hover:border-[var(--warn)]'
            }`}
          >
            {hasMfa ? <ShieldCheck className="h-3.5 w-3.5" /> : <ShieldAlert className="h-3.5 w-3.5" />}
            {hasMfa ? '2FA on' : '2FA off · Set up'}
          </Link>
          <button
            type="button"
            onClick={() => router.refresh()}
            className="inline-flex items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--panel)] px-3 py-1.5 text-xs font-medium text-[var(--text)] hover:border-[var(--accent)]"
          >
            <RefreshCw className="h-3.5 w-3.5 text-[var(--dim)]" />
            Refresh
          </button>
        </div>
      </div>

      {errMsg && (
        <p className="mb-4 rounded-md border border-[var(--bad)]/40 bg-[var(--bad)]/10 px-3.5 py-2.5 text-xs text-[var(--bad)]">
          {errMsg}
        </p>
      )}

      {hosts.length === 0 ? (
        <section className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-6">
          <div className="flex items-start gap-3">
            <Server className="mt-0.5 h-5 w-5 text-[var(--dim)]" />
            <div className="min-w-0 flex-1">
              <h2 className="text-sm font-semibold text-[var(--text-strong)]">No machines linked yet</h2>
              <p className="mt-1 text-xs leading-relaxed text-[var(--dim)]">
                Run <code className="rounded bg-[var(--panel-2)] px-1.5 py-0.5 text-[var(--text)]">veratheon login</code> on any machine running Veratheon. Your terminal sessions and files stay strictly on your own hardware; only the machine name, status, and reachability URL sync here.
              </p>
              <div className="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5">
                <code className="text-xs text-[var(--text)]">veratheon login</code>
                <CopyButton text="veratheon login" />
              </div>
            </div>
          </div>
        </section>
      ) : (
        <div className="grid gap-4 sm:grid-cols-2">
          {hosts.map((h) => {
            const { label, online } = seenAgo(h.last_seen_at, nowMs);
            const safeOrigin = /^https:\/\/[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?\.ts\.net(?::\d{1,5})?$/i.test(h.origin || '')
              ? h.origin
              : '';
            const appHref = h.slug ? `/app/${encodeURIComponent(h.slug)}` : (safeOrigin || `http://127.0.0.1:${h.port || 8372}`);
            const directHref = safeOrigin || `http://127.0.0.1:${h.port || 8372}`;
            const accentColor = COLOR_HEX[h.color] || (online ? 'var(--ok)' : 'var(--faint)');
            return (
              <article
                key={h.id}
                className="flex flex-col justify-between rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5"
              >
                <div>
                  <div className="flex items-start justify-between gap-3">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <span
                        className="h-2.5 w-2.5 shrink-0 rounded-full"
                        style={{ backgroundColor: online ? accentColor : 'var(--faint)' }}
                        title={online ? 'Online' : 'Offline'}
                      />
                      <h2 className="truncate text-base font-semibold text-[var(--text-strong)]">{h.name}</h2>
                    </div>
                    <span className="shrink-0 rounded border border-[var(--line)] bg-[var(--panel-2)] px-2 py-0.5 font-mono text-[11px] text-[var(--dim)]">
                      {h.kind === 'sprite' ? 'sprite' : 'self-hosted'}
                    </span>
                  </div>

                  <div className="mt-3 space-y-1.5 text-xs text-[var(--dim)]">
                    <div className="flex items-center justify-between">
                      <span>Sessions</span>
                      <span className="font-mono text-[var(--text)]">
                        {h.sessions_count}
                        {h.waiting_count > 0 && (
                          <span className="ml-2 rounded bg-[var(--warn)]/20 px-1.5 py-0.5 text-[11px] text-[var(--warn)]">
                            {h.waiting_count} waiting
                          </span>
                        )}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-2">
                      <span>Address</span>
                      <span className="truncate font-mono text-[var(--text)]">
                        {h.origin || `127.0.0.1:${h.port || 8372}`}
                      </span>
                    </div>
                    <div className="flex items-center justify-between">
                      <span>System / Build</span>
                      <span className="font-mono text-[var(--text)]">
                        {[h.os, h.build].filter(Boolean).join(' · ') || '—'}
                      </span>
                    </div>
                    <div className="flex items-center justify-between">
                      <span>Last seen</span>
                      <span className="font-mono text-[var(--text)]">{label}</span>
                    </div>
                  </div>
                </div>

                <div className="mt-5 flex items-center justify-between gap-2 border-t border-[var(--line)] pt-4">
                  <div className="flex items-center gap-2">
                    <a
                      href={appHref}
                      className="inline-flex items-center gap-1.5 rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
                    >
                      <Terminal className="h-3.5 w-3.5" />
                      Open
                    </a>
                    {safeOrigin && (
                      <a
                        href={directHref}
                        target="_blank"
                        rel="noopener noreferrer"
                        title={`Open direct Tailscale URL (${safeOrigin})`}
                        aria-label={`Open ${h.name} directly`}
                        className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[var(--line)] text-[var(--dim)] hover:border-[var(--accent)] hover:text-[var(--text)]"
                      >
                        <ExternalLink className="h-3.5 w-3.5" />
                      </a>
                    )}
                    {safeOrigin && <CopyButton text={safeOrigin} label="Copy URL" />}
                  </div>
                  <button
                    type="button"
                    disabled={busyId === h.id}
                    onClick={() => removeHost(h.id, h.name)}
                    aria-label={`Remove ${h.name}`}
                    className="inline-flex h-8 w-8 items-center justify-center rounded-md border border-[var(--line)] text-[var(--dim)] hover:border-[var(--bad)] hover:text-[var(--bad)] disabled:opacity-40"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}

      <section className="mt-8 grid gap-4 sm:grid-cols-2">
        <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]">Link another machine</h3>
          <p className="mt-1.5 text-xs text-[var(--dim)]">
            Authenticate any Mac or Linux host running Veratheon with a one-time device code:
          </p>
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2">
            <code className="text-xs text-[var(--text)]">veratheon login</code>
            <CopyButton text="veratheon login" />
          </div>
        </div>

        <div className="rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]">Unified MCP server</h3>
          <p className="mt-1.5 text-xs text-[var(--dim)]">
            Give Claude Code, Codex, or Antigravity direct access to your sessions, files, and device notifications:
          </p>
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2">
            <code className="text-xs text-[var(--text)]">veratheon mcp</code>
            <CopyButton text="veratheon mcp" />
          </div>
        </div>
      </section>
    </main>
  );
}
