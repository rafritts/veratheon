-- Store lightweight Tailscale peer summaries reported by linked hosts so
-- /app can surface unlinked tailnet machines and offer one-click linking.
alter table public.hosts
  add column if not exists peers jsonb not null default '[]'::jsonb;

alter table public.hosts
  drop constraint if exists hosts_peers_array_check,
  add constraint hosts_peers_array_check check (jsonb_typeof(peers) = 'array');

grant select (peers) on public.hosts to authenticated;
