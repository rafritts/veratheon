-- Security hardening for Veratheon Cloud control plane:
-- 1. Enforce strict Tailscale HTTPS origin and port bounds on public.hosts.
-- 2. Revoke direct client writes on public.hosts and all direct client access to
--    public.host_tokens and public.hosts.browser_token (all writes go through
--    authenticated Next.js server routes).
-- 3. Provide an atomic SECURITY DEFINER RPC for device code approval so concurrent
--    approvals cannot mint duplicate host tokens or leave partial state.

-- Normalize any unexpected pre-existing origin values before adding the check.
update public.hosts
set origin = ''
where origin <> ''
  and origin !~ '^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.ts\.net(:[0-9]{1,5})?$';

alter table public.hosts
  drop constraint if exists hosts_origin_tsnet_check,
  add constraint hosts_origin_tsnet_check check (
    origin = ''
    or origin ~ '^https://[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.ts\.net(:[0-9]{1,5})?$'
  );

alter table public.hosts
  drop constraint if exists hosts_port_range_check,
  add constraint hosts_port_range_check check (port >= 0 and port <= 65535);

-- Drop overly permissive client policies; server routes handle mutations via service_role.
drop policy if exists "hosts_insert_own" on public.hosts;
drop policy if exists "hosts_update_own" on public.hosts;
drop policy if exists "hosts_delete_own" on public.hosts;
drop policy if exists "host_tokens_select_own" on public.host_tokens;
drop policy if exists "host_tokens_delete_own" on public.host_tokens;

-- Restrict column-level SELECT on hosts so browser clients can never read browser_token.
revoke all on public.hosts from anon, authenticated;
grant select (
  id,
  user_id,
  host_id,
  slug,
  name,
  color,
  kind,
  origin,
  reach_state,
  build,
  os,
  port,
  sessions_count,
  waiting_count,
  last_seen_at,
  created_at,
  updated_at
) on public.hosts to authenticated;

revoke all on public.host_tokens from anon, authenticated;

-- Atomic device approval RPC (service_role only).
create or replace function public.approve_device_code(
  p_user_code text,
  p_user_id uuid,
  p_token_hash text,
  p_issued_token text,
  p_slug text
)
returns table (
  host_id text,
  host_name text,
  slug text
)
language plpgsql
security definer
set search_path = public
as $$
declare
  v_row public.device_auth_codes%rowtype;
  v_existing_slug text;
  v_slug text;
  v_suffix int := 1;
begin
  -- Lock and transition the pending code first to prevent TOCTOU races.
  update public.device_auth_codes
  set status = 'approved',
      user_id = p_user_id,
      issued_token_once = p_issued_token
  where user_code = p_user_code
    and status = 'pending'
    and expires_at > now()
  returning * into v_row;

  if not found then
    return;
  end if;

  insert into public.host_tokens (user_id, host_id, token_hash, label)
  values (p_user_id, v_row.host_id, p_token_hash, v_row.host_name);

  select h.slug into v_existing_slug
  from public.hosts h
  where h.user_id = p_user_id and h.host_id = v_row.host_id;

  if v_existing_slug is not null and v_existing_slug <> '' then
    v_slug := v_existing_slug;
  else
    v_slug := coalesce(nullif(p_slug, ''), 'machine');
    while exists (
      select 1 from public.hosts h
      where h.user_id = p_user_id and h.slug = v_slug and h.host_id <> v_row.host_id
    ) loop
      v_suffix := v_suffix + 1;
      v_slug := left(coalesce(nullif(p_slug, ''), 'machine'), 40) || '-' || v_suffix::text;
    end loop;
  end if;

  insert into public.hosts (
    user_id, host_id, slug, name, os, kind, last_seen_at, updated_at
  )
  values (
    p_user_id, v_row.host_id, v_slug, v_row.host_name, coalesce(v_row.os, ''), 'self_hosted', now(), now()
  )
  on conflict (user_id, host_id) do update
  set slug = excluded.slug,
      name = excluded.name,
      os = excluded.os,
      last_seen_at = excluded.last_seen_at,
      updated_at = excluded.updated_at;

  return query select v_row.host_id, v_row.host_name, v_slug;
end;
$$;

revoke all on function public.approve_device_code(text, uuid, text, text, text) from public, anon, authenticated;
grant execute on function public.approve_device_code(text, uuid, text, text, text) to service_role;
