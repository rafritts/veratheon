-- Go-live security hardening:
-- 1. Revoke direct client UPDATE on public.profiles and restrict SELECT columns.
-- 2. Fail-closed public.mfa_satisfied() when auth.uid() is null.
-- 3. Eliminate plaintext issued_token_once storage in Postgres:
--    - approve_device_code(p_user_code, p_user_id) only marks the code approved
--      and enforces a 50-host per-user cap.
--    - consume_approved_device_code(p_device_code_hash, p_token_hash, p_slug_base)
--      atomically consumes the approved code, stores ONLY the SHA-256 token hash
--      in host_tokens, allocates a unique non-reserved slug, and upserts hosts.

-- 1. Lock down public.profiles for client roles (server routes mutate via service_role).
drop policy if exists "profiles_update_own" on public.profiles;
revoke all on public.profiles from anon, authenticated;
grant select (id, email, display_name) on public.profiles to authenticated;

-- 2. Fail closed when auth.uid() is null.
create or replace function public.mfa_satisfied()
returns boolean
language sql
stable
security definer
set search_path = public, auth
as $$
  select
    auth.uid() is not null
    and (
      coalesce(auth.jwt()->>'aal', 'aal1') = 'aal2'
      or not exists (
        select 1
        from auth.mfa_factors f
        where f.user_id = auth.uid()
          and f.status = 'verified'
      )
    );
$$;

revoke all on function public.mfa_satisfied() from public;
grant execute on function public.mfa_satisfied() to authenticated;

-- 3. Erase any legacy plaintext tokens and replace device approval RPCs.
update public.device_auth_codes
set issued_token_once = null
where issued_token_once is not null;

drop function if exists public.approve_device_code(text, uuid, text, text, text);

create or replace function public.approve_device_code(
  p_user_code text,
  p_user_id uuid
)
returns table (
  host_id text,
  host_name text
)
language plpgsql
security definer
set search_path = public
as $$
#variable_conflict use_column
declare
  v_row public.device_auth_codes%rowtype;
  v_exists boolean;
  v_count int;
begin
  perform pg_advisory_xact_lock(hashtextextended(p_user_id::text, 0));

  select * into v_row
  from public.device_auth_codes
  where user_code = p_user_code
    and status = 'pending'
    and expires_at > now()
  for update;

  if not found then
    return;
  end if;

  select exists (
    select 1 from public.hosts h
    where h.user_id = p_user_id and h.host_id = v_row.host_id
  ) into v_exists;

  if not v_exists then
    select count(*) into v_count
    from public.hosts h
    where h.user_id = p_user_id;

    if v_count >= 50 then
      raise exception 'host_limit_reached' using errcode = 'P0001';
    end if;
  end if;

  update public.device_auth_codes
  set status = 'approved',
      user_id = p_user_id,
      issued_token_once = null
  where device_code_hash = v_row.device_code_hash;

  return query select v_row.host_id, v_row.host_name;
end;
$$;

revoke all on function public.approve_device_code(text, uuid) from public, anon, authenticated;
grant execute on function public.approve_device_code(text, uuid) to service_role;

create or replace function public.consume_approved_device_code(
  p_device_code_hash text,
  p_token_hash text,
  p_slug_base text
)
returns table (
  host_id text,
  host_name text,
  slug text,
  email text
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
  v_count int;
  v_email text;
begin
  update public.device_auth_codes
  set status = 'consumed',
      issued_token_once = null
  where device_code_hash = p_device_code_hash
    and status = 'approved'
    and user_id is not null
    and expires_at > now()
  returning * into v_row;

  if not found then
    return;
  end if;

  perform pg_advisory_xact_lock(hashtextextended(v_row.user_id::text, 0));

  select h.slug into v_existing_slug
  from public.hosts h
  where h.user_id = v_row.user_id and h.host_id = v_row.host_id;

  if v_existing_slug is null then
    select count(*) into v_count
    from public.hosts h
    where h.user_id = v_row.user_id;

    if v_count >= 50 then
      raise exception 'host_limit_reached' using errcode = 'P0001';
    end if;
  end if;

  -- Revoke any earlier tokens for this host so relinking rotates credentials cleanly.
  update public.host_tokens
  set revoked_at = now()
  where user_id = v_row.user_id
    and host_tokens.host_id = v_row.host_id
    and revoked_at is null;

  insert into public.host_tokens (user_id, host_id, token_hash, label)
  values (v_row.user_id, v_row.host_id, p_token_hash, v_row.host_name);

  if v_existing_slug is not null and v_existing_slug <> '' and v_existing_slug <> 'security' then
    v_slug := v_existing_slug;
  else
    v_slug := coalesce(nullif(p_slug_base, ''), 'machine');
    while v_slug = 'security' or exists (
      select 1 from public.hosts h
      where h.user_id = v_row.user_id and h.slug = v_slug and h.host_id <> v_row.host_id
    ) loop
      v_suffix := v_suffix + 1;
      v_slug := left(coalesce(nullif(p_slug_base, ''), 'machine'), 40) || '-' || v_suffix::text;
    end loop;
  end if;

  insert into public.hosts (
    user_id, host_id, slug, name, os, kind, last_seen_at, updated_at
  )
  values (
    v_row.user_id, v_row.host_id, v_slug, v_row.host_name, coalesce(v_row.os, ''), 'self_hosted', now(), now()
  )
  on conflict on constraint hosts_user_id_host_id_key do update
  set slug = excluded.slug,
      name = excluded.name,
      os = excluded.os,
      last_seen_at = excluded.last_seen_at,
      updated_at = excluded.updated_at;

  select coalesce(p.email, '') into v_email
  from public.profiles p
  where p.id = v_row.user_id;

  return query select v_row.host_id, v_row.host_name, v_slug, coalesce(v_email, '');
end;
$$;

revoke all on function public.consume_approved_device_code(text, text, text) from public, anon, authenticated;
grant execute on function public.consume_approved_device_code(text, text, text) to service_role;
