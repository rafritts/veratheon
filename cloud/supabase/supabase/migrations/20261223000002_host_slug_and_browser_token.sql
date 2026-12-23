-- Add URL slug and per-host RLS-protected browser capability token to public.hosts
-- so https://veratheon.com/app/[slug] can connect directly to the user's host over HTTPS/WSS.

alter table public.hosts
  add column if not exists slug text not null default '',
  add column if not exists browser_token text not null default '';

-- Backfill any existing rows with a clean lowercase slug.
update public.hosts
set slug = coalesce(
  nullif(
    trim(both '-' from regexp_replace(lower(name), '[^a-z0-9]+', '-', 'g')),
    ''
  ),
  lower(host_id)
)
where slug = '';

create unique index if not exists hosts_user_slug_idx
  on public.hosts (user_id, slug)
  where slug <> '';
