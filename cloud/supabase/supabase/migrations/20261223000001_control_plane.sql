-- Veratheon Cloud Control Plane schema.
-- Privacy boundary: stores only user account metadata, host directory metadata
-- (names, colors, reachability URLs, build info), device-code auth state, and UI preferences.
-- Terminal I/O, tmux scrollback, files, and LLM tokens NEVER touch this database.

create extension if not exists pgcrypto;

-- 1. User profiles (auto-populated on auth.users signup)
create table public.profiles (
  id uuid primary key references auth.users(id) on delete cascade,
  email text,
  display_name text not null default '',
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

alter table public.profiles enable row level security;

create policy "profiles_select_own" on public.profiles
  for select using (auth.uid() = id);

create policy "profiles_update_own" on public.profiles
  for update using (auth.uid() = id) with check (auth.uid() = id);

create or replace function public.handle_new_user()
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
    coalesce(new.raw_user_meta_data->>'full_name', new.raw_user_meta_data->>'user_name', split_part(coalesce(new.email, ''), '@', 1))
  )
  on conflict (id) do nothing;
  return new;
end;
$$;

drop trigger if exists on_auth_user_created on auth.users;
create trigger on_auth_user_created
  after insert on auth.users
  for each row execute procedure public.handle_new_user();

-- 2. Registered hosts (self-hosted boxes or future Fly.io Sprites)
create table public.hosts (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  host_id text not null,
  name text not null,
  color text not null default '',
  kind text not null default 'self_hosted' check (kind in ('self_hosted', 'sprite')),
  origin text not null default '',
  reach_state text not null default 'unknown',
  build text not null default '',
  os text not null default '',
  port integer not null default 8372,
  sessions_count integer not null default 0,
  waiting_count integer not null default 0,
  last_seen_at timestamptz not null default now(),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (user_id, host_id)
);

create index hosts_user_idx on public.hosts (user_id, last_seen_at desc);

alter table public.hosts enable row level security;

create policy "hosts_select_own" on public.hosts
  for select using (auth.uid() = user_id);

create policy "hosts_insert_own" on public.hosts
  for insert with check (auth.uid() = user_id);

create policy "hosts_update_own" on public.hosts
  for update using (auth.uid() = user_id) with check (auth.uid() = user_id);

create policy "hosts_delete_own" on public.hosts
  for delete using (auth.uid() = user_id);

-- 3. Per-host hashed bearer tokens (for CLI/daemon heartbeats; server-side only)
create table public.host_tokens (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references auth.users(id) on delete cascade,
  host_id text not null,
  token_hash text not null unique,
  label text not null default '',
  created_at timestamptz not null default now(),
  last_used_at timestamptz,
  revoked_at timestamptz
);

create index host_tokens_user_idx on public.host_tokens (user_id, host_id);

alter table public.host_tokens enable row level security;

create policy "host_tokens_select_own" on public.host_tokens
  for select using (auth.uid() = user_id);

create policy "host_tokens_delete_own" on public.host_tokens
  for delete using (auth.uid() = user_id);

-- 4. Short-lived OAuth device-code auth flow (`veratheon login`)
-- Accessed strictly via Vercel server routes using service_role key; RLS blocks direct client reads/writes.
create table public.device_auth_codes (
  device_code_hash text primary key,
  user_code text not null unique,
  host_id text not null,
  host_name text not null,
  os text not null default '',
  status text not null default 'pending' check (status in ('pending', 'approved', 'consumed', 'expired')),
  user_id uuid references auth.users(id) on delete cascade,
  issued_token_once text,
  expires_at timestamptz not null,
  created_at timestamptz not null default now()
);

create index device_auth_codes_expires_idx on public.device_auth_codes (expires_at);

alter table public.device_auth_codes enable row level security;

-- 5. Synced UI preferences & device settings (theme, font, key bar, sidebar width)
create table public.user_preferences (
  user_id uuid primary key references auth.users(id) on delete cascade,
  settings jsonb not null default '{}'::jsonb,
  updated_at timestamptz not null default now()
);

alter table public.user_preferences enable row level security;

create policy "user_preferences_all_own" on public.user_preferences
  for all using (auth.uid() = user_id) with check (auth.uid() = user_id);
