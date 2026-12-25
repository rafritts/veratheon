-- Opt-in TOTP MFA support, one-time recovery codes, and restrictive aal2 RLS.
-- When a user has no verified MFA factor, mfa_satisfied() evaluates to true.
-- Once a user enrolls a verified TOTP factor, Postgres itself requires aal2
-- on sensitive user tables (defense-in-depth alongside Next.js server checks).

alter table public.profiles
  add column if not exists mfa_prompt_dismissed_at timestamptz;

-- Backfill profiles for any existing auth.users row created before this migration.
insert into public.profiles (id, email, display_name)
select
  u.id,
  u.email,
  coalesce(
    u.raw_user_meta_data->>'full_name',
    u.raw_user_meta_data->>'user_name',
    split_part(coalesce(u.email, ''), '@', 1)
  )
from auth.users u
on conflict (id) do nothing;

-- Server-only hashed one-time recovery codes (SHA-256 of "<user_id>:<normalized_code>").
create table if not exists public.mfa_recovery_codes (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  code_hash text not null,
  used_at timestamptz,
  created_at timestamptz not null default now(),
  unique (user_id, code_hash)
);

create index if not exists mfa_recovery_codes_unused_idx
  on public.mfa_recovery_codes (user_id)
  where used_at is null;

alter table public.mfa_recovery_codes enable row level security;
revoke all on public.mfa_recovery_codes from anon, authenticated;

-- Atomic single-use recovery code consumption (service_role only).
create or replace function public.consume_mfa_recovery_code(
  p_user_id uuid,
  p_code_hash text
)
returns boolean
language plpgsql
security definer
set search_path = public
as $$
declare
  v_id uuid;
begin
  update public.mfa_recovery_codes
  set used_at = now()
  where user_id = p_user_id
    and code_hash = p_code_hash
    and used_at is null
  returning id into v_id;

  return v_id is not null;
end;
$$;

revoke all on function public.consume_mfa_recovery_code(uuid, text) from public, anon, authenticated;
grant execute on function public.consume_mfa_recovery_code(uuid, text) to service_role;

-- Returns true if the caller has no verified MFA factor OR holds an aal2 session.
create or replace function public.mfa_satisfied()
returns boolean
language sql
stable
security definer
set search_path = public, auth
as $$
  select
    coalesce(auth.jwt()->>'aal', 'aal1') = 'aal2'
    or not exists (
      select 1
      from auth.mfa_factors f
      where f.user_id = auth.uid()
        and f.status = 'verified'
    );
$$;

revoke all on function public.mfa_satisfied() from public;
grant execute on function public.mfa_satisfied() to authenticated;

drop policy if exists "hosts_require_mfa_if_enrolled" on public.hosts;
create policy "hosts_require_mfa_if_enrolled" on public.hosts
  as restrictive
  for all
  to authenticated
  using (public.mfa_satisfied())
  with check (public.mfa_satisfied());

drop policy if exists "user_preferences_require_mfa_if_enrolled" on public.user_preferences;
create policy "user_preferences_require_mfa_if_enrolled" on public.user_preferences
  as restrictive
  for all
  to authenticated
  using (public.mfa_satisfied())
  with check (public.mfa_satisfied());
