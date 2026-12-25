-- Product feedback & bug reports submitted by agents via the `feedback` MCP verb.
-- Privacy rule: agents are explicitly instructed NEVER to send project data,
-- source code, datasets, or secrets — only generic reproduction steps for Veratheon itself.
-- Accessed strictly via Vercel API routes using service_role; RLS blocks direct client access.

create table public.feedback (
  id text primary key,
  kind text not null default 'bug' check (kind in ('bug', 'friction', 'suggestion')),
  area text not null default '',
  title text not null,
  steps text not null,
  expected text not null default '',
  actual text not null default '',
  build text not null default '',
  os text not null default '',
  agent text not null default '',
  status text not null default 'open' check (status in ('open', 'acknowledged', 'fixed', 'wontfix')),
  user_id uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now()
);

create index feedback_status_created_idx on public.feedback (status, created_at desc);

alter table public.feedback enable row level security;
