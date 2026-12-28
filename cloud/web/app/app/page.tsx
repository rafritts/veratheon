import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { createAdminClient } from '@/lib/supabase/admin';
import { getMfaStatus, isMfaPromptDismissed } from '@/lib/mfa';
import { validateBrowserToken } from '@/lib/validate';
import { BrandHeader } from '@/components/BrandHeader';
import { HostsDashboard, type HostRow } from '@/components/HostsDashboard';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Machines — Veratheon',
  robots: { index: false, follow: false },
};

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

  const admin = createAdminClient();
  const { data: rawHosts } = await admin
    .from('hosts')
    .select(
      'id, host_id, slug, name, color, kind, origin, reach_state, build, os, port, sessions_count, waiting_count, last_seen_at, peers, browser_token',
    )
    .eq('user_id', user.id)
    .order('last_seen_at', { ascending: false });

  const hosts: HostRow[] = (rawHosts || []).map((h) => ({
    ...h,
    browser_token:
      typeof h.browser_token === 'string' && validateBrowserToken(h.browser_token) ? h.browser_token : '',
  }));

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="app" />
      <HostsDashboard initialHosts={hosts} email={user.email || ''} hasMfa={mfa.hasMfa} />
    </div>
  );
}
