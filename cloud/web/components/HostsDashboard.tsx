'use client';

import Link from 'next/link';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useRouter } from 'next/navigation';
import { ExternalLink, Link2, RefreshCw, Server, ShieldAlert, ShieldCheck, Terminal, Trash2 } from 'lucide-react';
import { CopyButton } from './CopyButton';
import { InstallAppButton } from './PwaRegister';

export interface PeerSummary {
  host_id: string;
  name: string;
  color?: string;
  origin: string;
  build?: string;
  reachable?: boolean;
  cloud_linked?: boolean;
}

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
  peers?: PeerSummary[];
  browser_token?: string;
}

interface LiveHostProbe {
  state: 'checking' | 'online' | 'offline';
  reason?: 'no-origin' | 'no-token' | 'unreachable';
  sessionsCount?: number;
  waitingCount?: number;
  name?: string;
  color?: string;
  build?: string;
  peers?: PeerSummary[];
}

interface UnlinkedPeer {
  peer: PeerSummary;
  gateway: HostRow;
  gatewayOnline: boolean;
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

const TS_ORIGIN_RE = /^https:\/\/[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?\.ts\.net(?::\d{1,5})?$/i;
const PROBE_TIMEOUT_MS = 4000;
const PROBE_INTERVAL_MS = 15_000;

function formatAgo(iso: string, nowMs: number | null): string {
  if (!iso) return '—';
  if (nowMs === null) return iso.slice(0, 10);
  const ts = Date.parse(iso);
  if (!Number.isFinite(ts)) return '—';
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (diffSec < 60) return 'just now';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`;
  return `${Math.floor(diffSec / 86400)}d ago`;
}

function offlineTooltip(reason?: LiveHostProbe['reason']): string {
  if (reason === 'no-origin') {
    return 'No Tailscale HTTPS address synced yet. Enable Tailscale Serve on this machine and check veratheon status.';
  }
  if (reason === 'no-token') {
    return 'This machine has not synced a browser token yet. Restart Veratheon or run veratheon link.';
  }
  return 'Could not reach this machine directly over Tailscale. Check that the machine is awake, Veratheon is running (veratheon status), and Tailscale is connected on both devices.';
}

async function fetchHostJson(origin: string, path: string, token: string): Promise<Record<string, unknown> | null> {
  try {
    const init: RequestInit = {
      cache: 'no-store',
      credentials: 'omit',
      headers: { 'X-Veratheon-Token': token },
    };
    if (typeof AbortSignal !== 'undefined' && typeof AbortSignal.timeout === 'function') {
      init.signal = AbortSignal.timeout(PROBE_TIMEOUT_MS);
    }
    const res = await fetch(`${origin}${path}`, init);
    if (!res.ok) return null;
    const data: unknown = await res.json();
    return data && typeof data === 'object' ? (data as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

function parseLivePeers(raw: unknown): PeerSummary[] | undefined {
  if (!Array.isArray(raw)) return undefined;
  const out: PeerSummary[] = [];
  for (const item of raw) {
    if (!item || typeof item !== 'object') continue;
    const p = item as Record<string, unknown>;
    if (p.hidden || p.trusted === false) continue;
    const hostId = typeof p.id === 'string' ? p.id.trim() : '';
    const origin = typeof p.origin === 'string' ? p.origin.trim() : '';
    if (!hostId || !TS_ORIGIN_RE.test(origin)) continue;
    out.push({
      host_id: hostId,
      name: typeof p.name === 'string' && p.name.trim() ? p.name.trim() : hostId,
      color: typeof p.color === 'string' ? p.color : '',
      origin,
      build: typeof p.build === 'string' ? p.build : '',
      reachable: Boolean(p.reachable),
      cloud_linked: typeof p.cloudLinked === 'boolean' ? p.cloudLinked : undefined,
    });
  }
  return out;
}

async function probeHost(h: HostRow): Promise<LiveHostProbe> {
  const safeOrigin = TS_ORIGIN_RE.test(h.origin || '') ? h.origin : '';
  if (!safeOrigin) {
    return { state: 'offline', reason: 'no-origin' };
  }
  const token = (h.browser_token || '').trim();
  if (!token) {
    return { state: 'offline', reason: 'no-token' };
  }

  const [sessData, peersData] = await Promise.all([
    fetchHostJson(safeOrigin, '/api/sessions', token),
    fetchHostJson(safeOrigin, '/api/peers', token),
  ]);

  if (!sessData) {
    return { state: 'offline', reason: 'unreachable' };
  }

  const sessions = Array.isArray(sessData.sessions) ? sessData.sessions : [];
  const waitingCount = sessions.filter(
    (s) => s && typeof s === 'object' && (s as Record<string, unknown>).attention != null,
  ).length;
  const selfInfo =
    peersData && peersData.self && typeof peersData.self === 'object'
      ? (peersData.self as Record<string, unknown>)
      : null;

  return {
    state: 'online',
    sessionsCount: sessions.length,
    waitingCount,
    name: typeof selfInfo?.name === 'string' && selfInfo.name.trim() ? selfInfo.name.trim() : undefined,
    color: typeof selfInfo?.color === 'string' ? selfInfo.color : undefined,
    build: typeof sessData.build === 'string' && sessData.build.trim() ? sessData.build.trim() : undefined,
    peers: peersData ? parseLivePeers(peersData.peers) : undefined,
  };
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
  const [liveById, setLiveById] = useState<Record<string, LiveHostProbe>>({});
  const [probing, setProbing] = useState<boolean>(false);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [errMsg, setErrMsg] = useState<string>('');
  const [nowMs, setNowMs] = useState<number | null>(null);
  const probeGenRef = useRef(0);

  useEffect(() => {
    setHosts(initialHosts);
  }, [initialHosts]);

  useEffect(() => {
    setNowMs(Date.now());
    const id = setInterval(() => setNowMs(Date.now()), 30_000);
    return () => clearInterval(id);
  }, []);

  const runProbes = useCallback(async (targets: HostRow[]) => {
    const gen = ++probeGenRef.current;
    if (targets.length === 0) {
      setLiveById({});
      setProbing(false);
      return;
    }
    setProbing(true);
    setLiveById((prev) => {
      const next: Record<string, LiveHostProbe> = {};
      for (const h of targets) {
        next[h.id] = prev[h.id] || { state: 'checking' };
      }
      return next;
    });

    await Promise.all(
      targets.map(async (h) => {
        const result = await probeHost(h);
        if (probeGenRef.current !== gen) return;
        setLiveById((prev) => ({ ...prev, [h.id]: result }));
      }),
    );
    if (probeGenRef.current === gen) {
      setProbing(false);
    }
  }, []);

  useEffect(() => {
    void runProbes(hosts);
    const id = setInterval(() => {
      if (typeof document === 'undefined' || document.visibilityState === 'visible') {
        void runProbes(hosts);
      }
    }, PROBE_INTERVAL_MS);
    const onVisible = () => {
      if (document.visibilityState === 'visible') {
        void runProbes(hosts);
      }
    };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(id);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [hosts, runProbes]);

  const { onlineCount, checkingCount } = useMemo(() => {
    let online = 0;
    let checking = 0;
    for (const h of hosts) {
      const p = liveById[h.id];
      if (!p || p.state === 'checking') checking++;
      else if (p.state === 'online') online++;
    }
    return { onlineCount: online, checkingCount: checking };
  }, [hosts, liveById]);

  // Collect Tailscale peers discovered by linked hosts that are NOT yet stored in public.hosts.
  const unlinkedPeers = useMemo<UnlinkedPeer[]>(() => {
    const linkedIds = new Set(hosts.map((h) => h.host_id));
    const byPeerId = new Map<string, UnlinkedPeer>();
    for (const gw of hosts) {
      const probe = liveById[gw.id];
      const gwOnline = probe?.state === 'online';
      const list = probe?.peers ?? (Array.isArray(gw.peers) ? gw.peers : []);
      for (const peer of list) {
        if (!peer || !peer.host_id || linkedIds.has(peer.host_id)) continue;
        const prev = byPeerId.get(peer.host_id);
        const better =
          !prev ||
          (!prev.gatewayOnline && gwOnline) ||
          (prev.gatewayOnline === gwOnline && !prev.peer.reachable && Boolean(peer.reachable));
        if (better) {
          byPeerId.set(peer.host_id, { peer, gateway: gw, gatewayOnline: gwOnline });
        }
      }
    }
    return [...byPeerId.values()].sort(
      (a, b) =>
        Number(Boolean(b.peer.reachable)) - Number(Boolean(a.peer.reachable)) ||
        a.peer.name.localeCompare(b.peer.name, undefined, { sensitivity: 'base' }),
    );
  }, [hosts, liveById]);

  function handleRefresh() {
    void runProbes(hosts);
    router.refresh();
  }

  async function removeHost(id: string, name: string) {
    if (!confirm(`Remove ${name} from your Veratheon account? (Your machine keeps running locally.)`)) return;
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
            Signed in as <span className="font-mono text-[var(--text)]">{email}</span>
            {hosts.length > 0 && (
              <>
                {' '}· {hosts.length} linked
                {checkingCount === hosts.length ? ' (checking…)' : ` (${onlineCount} online)`}
              </>
            )}
            {unlinkedPeers.length > 0 && <> · {unlinkedPeers.length} unlinked on tailnet</>}
          </p>
        </div>
        <div className="flex items-center gap-2">
          <InstallAppButton />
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
            onClick={handleRefresh}
            className="inline-flex items-center gap-1.5 rounded-md border border-[var(--line)] bg-[var(--panel)] px-3 py-1.5 text-xs font-medium text-[var(--text)] hover:border-[var(--accent)]"
          >
            <RefreshCw className={`h-3.5 w-3.5 text-[var(--dim)] ${probing ? 'animate-spin' : ''}`} />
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
                Run <code className="rounded bg-[var(--panel-2)] px-1.5 py-0.5 text-[var(--text)]">veratheon link</code> on any machine running Veratheon to save it to your account. Your terminal sessions and files stay strictly on your own hardware.
              </p>
              <div className="mt-4 flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2.5">
                <code className="text-xs text-[var(--text)]">veratheon link</code>
                <CopyButton text="veratheon link" />
              </div>
            </div>
          </div>
        </section>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          {hosts.map((h) => {
            const probe = liveById[h.id];
            const state = probe?.state || 'checking';
            const online = state === 'online';
            const checking = state === 'checking';
            const displayName = probe?.name || h.name;
            const displayColor = probe?.color !== undefined ? probe.color : h.color;
            const displayBuild = probe?.build || h.build;
            const safeOrigin = TS_ORIGIN_RE.test(h.origin || '') ? h.origin : '';
            const appHref = h.slug ? `/app/${encodeURIComponent(h.slug)}` : (safeOrigin || `http://127.0.0.1:${h.port || 8372}`);
            const directHref = safeOrigin || `http://127.0.0.1:${h.port || 8372}`;
            const accentColor = COLOR_HEX[displayColor] || (online ? 'var(--ok)' : 'var(--faint)');
            const sessionsCount = online ? (probe?.sessionsCount ?? 0) : null;
            const waitingCount = online ? (probe?.waitingCount ?? 0) : 0;
            const syncedLabel = formatAgo(h.last_seen_at, nowMs);
            return (
              <article
                key={h.id}
                className="flex min-w-0 flex-col justify-between rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5"
              >
                <div className="min-w-0">
                  <div className="flex items-start justify-between gap-3">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <span
                        className="h-2.5 w-2.5 shrink-0 rounded-full"
                        style={{ backgroundColor: online ? accentColor : 'var(--faint)' }}
                        title={checking ? 'Checking…' : online ? 'Online' : 'Offline'}
                      />
                      <h2 className="truncate text-base font-semibold text-[var(--text-strong)]">{displayName}</h2>
                    </div>
                    <span
                      className={`inline-flex shrink-0 items-center gap-1.5 rounded border px-2 py-0.5 font-mono text-[11px] ${
                        online
                          ? 'border-[var(--ok)]/40 bg-[var(--ok)]/10 text-[var(--ok)]'
                          : checking
                            ? 'border-[var(--line)] bg-[var(--panel-2)] text-[var(--dim)]'
                            : 'cursor-help border-[var(--line)] bg-[var(--panel-2)] text-[var(--dim)] underline decoration-dotted underline-offset-2'
                      }`}
                      title={online || checking ? undefined : offlineTooltip(probe?.reason)}
                    >
                      <span
                        className="h-1.5 w-1.5 rounded-full"
                        style={{ backgroundColor: online ? 'var(--ok)' : 'var(--faint)' }}
                      />
                      {checking ? 'Checking…' : online ? 'Online' : 'Offline'}
                    </span>
                  </div>

                  <div className="mt-3 space-y-1.5 text-xs text-[var(--dim)]">
                    <div className="flex items-center justify-between">
                      <span>Sessions</span>
                      <span className="font-mono text-[var(--text)]">
                        {sessionsCount === null ? '—' : sessionsCount}
                        {waitingCount > 0 && (
                          <span className="ml-2 rounded bg-[var(--warn)]/20 px-1.5 py-0.5 text-[11px] text-[var(--warn)]">
                            {waitingCount} waiting
                          </span>
                        )}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-3">
                      <span className="shrink-0">Address</span>
                      <span className="min-w-0 truncate font-mono text-[var(--text)]">
                        {h.origin || `127.0.0.1:${h.port || 8372}`}
                      </span>
                    </div>
                    {h.slug && (
                      <div className="flex items-center justify-between gap-3">
                        <span className="shrink-0">Path</span>
                        <span className="min-w-0 truncate font-mono text-[var(--text)]">/app/{h.slug}</span>
                      </div>
                    )}
                    <div className="flex items-center justify-between gap-3">
                      <span className="shrink-0">System / Build</span>
                      <span className="min-w-0 truncate font-mono text-[var(--text)]">
                        {[h.os, displayBuild].filter(Boolean).join(' · ') || '—'}
                      </span>
                    </div>
                    <div className="flex items-center justify-between gap-3">
                      <span className="shrink-0">{online ? 'Connection' : 'Last synced'}</span>
                      <span className="min-w-0 truncate font-mono text-[var(--text)]">
                        {online ? 'Direct (Tailscale)' : syncedLabel}
                      </span>
                    </div>
                  </div>
                </div>

                <div className="mt-5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-4">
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
                        aria-label={`Open ${displayName} directly`}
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
                    onClick={() => removeHost(h.id, displayName)}
                    aria-label={`Remove ${displayName}`}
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

      {unlinkedPeers.length > 0 && (
        <section className="mt-8">
          <div className="mb-3">
            <h2 className="text-sm font-semibold text-[var(--text-strong)]">Found on your tailnet · Not linked</h2>
            <p className="mt-0.5 text-xs text-[var(--dim)]">
              Discovered via Tailscale peering, but not saved to your Veratheon account yet. Link a machine to keep it on this list even when other hosts are offline.
            </p>
          </div>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            {unlinkedPeers.map(({ peer, gateway, gatewayOnline }) => {
              const canOneClick = Boolean(gateway.slug && TS_ORIGIN_RE.test(gateway.origin || '') && peer.reachable);
              const linkHref = `/app/${encodeURIComponent(gateway.slug)}?link=${encodeURIComponent(peer.host_id)}`;
              return (
                <article
                  key={peer.host_id}
                  className="flex min-w-0 flex-col justify-between rounded-xl border border-[var(--warn)]/35 bg-[var(--panel)] p-5"
                >
                  <div className="min-w-0">
                    <div className="flex items-start justify-between gap-3">
                      <div className="flex items-center gap-2.5 min-w-0">
                        <span
                          className="h-2.5 w-2.5 shrink-0 rounded-full"
                          style={{ backgroundColor: peer.reachable ? 'var(--warn)' : 'var(--faint)' }}
                          title={peer.reachable ? 'Reachable on tailnet, not linked' : 'Unreachable on tailnet'}
                        />
                        <h3 className="truncate text-base font-semibold text-[var(--text-strong)]">{peer.name}</h3>
                      </div>
                      <span className="shrink-0 rounded border border-[var(--warn)]/40 bg-[var(--warn)]/10 px-2 py-0.5 font-mono text-[11px] text-[var(--warn)]">
                        Not linked
                      </span>
                    </div>

                    <div className="mt-3 space-y-1.5 text-xs text-[var(--dim)]">
                      <div className="flex items-center justify-between gap-2">
                        <span>Seen via</span>
                        <span className="truncate font-mono text-[var(--text)]">
                          {gateway.name}
                          {checkingCount < hosts.length && !gatewayOnline && ' (offline)'}
                        </span>
                      </div>
                      <div className="flex items-center justify-between gap-2">
                        <span>Address</span>
                        <span className="truncate font-mono text-[var(--text)]">{peer.origin}</span>
                      </div>
                      {peer.build && (
                        <div className="flex items-center justify-between">
                          <span>Build</span>
                          <span className="font-mono text-[var(--text)]">{peer.build}</span>
                        </div>
                      )}
                    </div>
                  </div>

                  <div className="mt-5 flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-4">
                    <div className="flex items-center gap-2">
                      {canOneClick ? (
                        <a
                          href={linkHref}
                          className="inline-flex items-center gap-1.5 rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
                        >
                          <Link2 className="h-3.5 w-3.5" />
                          Link machine
                        </a>
                      ) : (
                        <span className="text-xs text-[var(--dim)]">
                          Run <code className="rounded bg-[var(--panel-2)] px-1 py-0.5 text-[var(--text)]">veratheon link</code> on this host
                        </span>
                      )}
                      <CopyButton text="veratheon link" label="Copy CLI" />
                    </div>
                  </div>
                </article>
              );
            })}
          </div>
        </section>
      )}

      <section className="mt-8 grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div className="min-w-0 rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]">Link another machine</h3>
          <p className="mt-1.5 text-xs text-[var(--dim)]">
            Register any Mac or Linux host running Veratheon to your account with a one-time device code:
          </p>
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2">
            <code className="min-w-0 truncate text-xs text-[var(--text)]">veratheon link</code>
            <CopyButton text="veratheon link" />
          </div>
        </div>

        <div className="min-w-0 rounded-xl border border-[var(--line)] bg-[var(--panel)] p-5">
          <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--dim)]">Multiplexer MCP server</h3>
          <p className="mt-1.5 text-xs text-[var(--dim)]">
            Auto-register Veratheon in Antigravity, Claude Code, Codex, or Gemini CLI (no repo clone needed):
          </p>
          <div className="mt-3 flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--bg)] px-3 py-2">
            <code className="min-w-0 truncate text-xs text-[var(--text)]">veratheon mcp setup</code>
            <CopyButton text="veratheon mcp setup" />
          </div>
        </div>
      </section>
    </main>
  );
}
