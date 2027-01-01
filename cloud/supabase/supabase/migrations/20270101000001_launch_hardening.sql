-- Launch-readiness security, performance, and durable rate-limiting hardening:
-- 1. Move internal trigger/RLS SECURITY DEFINER functions out of exposed `public`
--    into `private` schema so PostgREST never exposes them to `anon`/`authenticated`.
-- 2. Wrap `auth.uid()` and `private.mfa_satisfied()` in scalar subqueries in RLS
--    policies to avoid per-row re-evaluation (`auth_rls_initplan`).
-- 3. Add covering partial indexes on foreign keys (`device_auth_codes.user_id`,
--    `feedback.user_id`) for fast account-deletion cascades.
-- 4. Add durable cross-isolate Postgres rate limiting (`private.rate_limits` +
--    `public.consume_rate_limit`, service_role only).

create schema if not exists private;
revoke all on schema private from public, anon, authenticated;
grant usage on schema private to authenticated, service_role;

-- 1a. Move auth.users signup trigger function out of exposed `public`.
create or replace function private.handle_new_user()
returns trigger
language plpgsql
security definer
set search_path = public
as $$
begin
  insert into public.profiles (id, email, display_name)
  values (
    new.id,
    new.email,
    coalesce(
      new.raw_user_meta_data->>'full_name',
      new.raw_user_meta_data->>'user_name',
      split_part(coalesce(new.email, ''), '@', 1)
    )
  )
  on conflict (id) do nothing;
  return new;
end;
$$;

revoke all on function private.handle_new_user() from public, anon, authenticated;

drop trigger if exists on_auth_user_created on auth.users;
create trigger on_auth_user_created
  after insert on auth.users
  for each row execute procedure private.handle_new_user();

drop function if exists public.handle_new_user();

-- 1b. Move RLS helper `mfa_satisfied()` out of exposed `public` and fail closed on null uid.
create or replace function private.mfa_satisfied()
returns boolean
language sql
stable
security definer
set search_path = private, public, auth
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

revoke all on function private.mfa_satisfied() from public, anon;
grant execute on function private.mfa_satisfied() to authenticated;

-- 2. Update RLS policies to use `(select ...)` initplans and `private.mfa_satisfied()`.
drop policy if exists "profiles_select_own" on public.profiles;
create policy "profiles_select_own" on public.profiles
  for select
  to authenticated
  using ((select auth.uid()) = id);

drop policy if exists "profiles_require_mfa_if_enrolled" on public.profiles;
create policy "profiles_require_mfa_if_enrolled" on public.profiles
  as restrictive
  for all
  to authenticated
  using ((select private.mfa_satisfied()))
  with check ((select private.mfa_satisfied()));

drop policy if exists "hosts_select_own" on public.hosts;
create policy "hosts_select_own" on public.hosts
  for select
  to authenticated
  using ((select auth.uid()) = user_id);

drop policy if exists "hosts_require_mfa_if_enrolled" on public.hosts;
create policy "hosts_require_mfa_if_enrolled" on public.hosts
  as restrictive
  for all
  to authenticated
  using ((select private.mfa_satisfied()))
  with check ((select private.mfa_satisfied()));

drop function if exists public.mfa_satisfied();

-- 3. Covering partial indexes on nullable foreign keys.
create index if not exists device_auth_codes_user_id_idx
  on public.device_auth_codes (user_id)
  where user_id is not null;

create index if not exists feedback_user_id_idx
  on public.feedback (user_id)
  where user_id is not null;

-- 4. Durable cross-isolate fixed-window rate limiter (service_role only).
create table if not exists private.rate_limits (
  key text primary key,
  count integer not null,
  reset_at timestamptz not null
);

create index if not exists rate_limits_reset_at_idx
  on private.rate_limits (reset_at);

revoke all on table private.rate_limits from public, anon, authenticated;

create or replace function public.consume_rate_limit(
  p_key text,
  p_limit integer,
  p_window_seconds integer
)
returns boolean
language plpgsql
security definer
set search_path = private, public
as $$
declare
  v_now timestamptz := now();
  v_reset timestamptz := v_now + make_interval(secs => greatest(1, p_window_seconds));
  v_count integer;
begin
  if p_key is null or length(p_key) = 0 or length(p_key) > 200 or p_limit < 1 then
    return false;
  end if;

  if random() < 0.02 then
    delete from private.rate_limits where reset_at <= v_now;
  end if;

  insert into private.rate_limits (key, count, reset_at)
  values (p_key, 1, v_reset)
  on conflict (key) do update
  set count = case
        when private.rate_limits.reset_at <= v_now then 1
        else private.rate_limits.count + 1
      end,
      reset_at = case
        when private.rate_limits.reset_at <= v_now then v_reset
        else private.rate_limits.reset_at
      end
  returning count into v_count;

  return v_count <= p_limit;
end;
$$;

revoke all on function public.consume_rate_limit(text, integer, integer) from public, anon, authenticated;
grant execute on function public.consume_rate_limit(text, integer, integer) to service_role;
