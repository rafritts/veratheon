-- Cleanup and concurrency hardening:
-- 1. Drop unused public.user_preferences table (reduces unnecessary RLS/JSONB surface).
-- 2. Serialize per-user slug allocation in approve_device_code with a transaction-scoped
--    advisory lock so concurrent device approvals for the same account cannot race into 23505.

drop table if exists public.user_preferences cascade;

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
#variable_conflict use_column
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

  -- Serialize per-user host token rotation and slug selection within this transaction.
  perform pg_advisory_xact_lock(hashtextextended(p_user_id::text, 0));

  -- Revoke any earlier tokens for this host so relinking rotates credentials cleanly.
  update public.host_tokens
  set revoked_at = now()
  where user_id = p_user_id
    and host_tokens.host_id = v_row.host_id
    and revoked_at is null;

  insert into public.host_tokens (user_id, host_id, token_hash, label)
  values (p_user_id, v_row.host_id, p_token_hash, v_row.host_name);

  select h.slug into v_existing_slug
  from public.hosts h
  where h.user_id = p_user_id and h.host_id = v_row.host_id;

  if v_existing_slug is not null and v_existing_slug <> '' and v_existing_slug <> 'security' then
    v_slug := v_existing_slug;
  else
    v_slug := coalesce(nullif(p_slug, ''), 'machine');
    while v_slug = 'security' or exists (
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
  on conflict on constraint hosts_user_id_host_id_key do update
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
