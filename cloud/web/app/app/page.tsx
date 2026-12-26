import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { HostsDashboard, type HostRow } from '@/components/HostsDashboard';

export const dynamic = 'force-dynamic';

export default async function AppDashboardPage() {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  if (!user) {
    redirect('/auth?next=/app');
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    redirect('/auth/mfa?next=/app');
  }
  if (!mfa.hasMfa && !(await isMfaPromptDismissed(user.id))) {
    redirect('/auth/mfa/setup?next=/app');
  }

  const { data: hosts } = await supabase
    .from('hosts')
    .select(
      'id, host_id, slug, name, color, kind, origin, reach_state, build, os, port, sessions_count, waiting_count, last_seen_at, peers',
    )
    .order('last_seen_at', { ascending: false });

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="app" />
      <HostsDashboard initialHosts={(hosts as HostRow[]) || []} email={user.email || ''} hasMfa={mfa.hasMfa} />
    </div>
  );
}
