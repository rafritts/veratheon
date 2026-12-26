-- Audit hardening:
-- 1. Enforce MFA aal2 on profiles RLS and explicitly revoke anon/authenticated
--    privileges on server-only tables.
-- 2. Revoke prior host_tokens for (user_id, host_id) on relink and reserve
--    static /app/security slug in approve_device_code.
-- 3. Transactional replace_mfa_recovery_codes RPC so rotation cannot wipe codes.

drop policy if exists "profiles_require_mfa_if_enrolled" on public.profiles;
create policy "profiles_require_mfa_if_enrolled" on public.profiles
  as restrictive
  for all
  to authenticated
  using (public.mfa_satisfied())
  with check (public.mfa_satisfied());

revoke all on table public.device_auth_codes from anon, authenticated;
revoke all on table public.feedback from anon, authenticated;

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

create or replace function public.replace_mfa_recovery_codes(
  p_user_id uuid,
  p_code_hashes text[]
)
returns void
language plpgsql
security definer
set search_path = public
as $$
begin
  delete from public.mfa_recovery_codes where user_id = p_user_id;
  if p_code_hashes is not null and array_length(p_code_hashes, 1) > 0 then
    insert into public.mfa_recovery_codes (user_id, code_hash)
    select p_user_id, h
    from unnest(p_code_hashes) as h;
  end if;
end;
$$;

revoke all on function public.replace_mfa_recovery_codes(uuid, text[]) from public, anon, authenticated;
grant execute on function public.replace_mfa_recovery_codes(uuid, text[]) to service_role;
