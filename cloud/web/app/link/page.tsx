import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { DeviceApproveCard } from '@/components/DeviceApproveCard';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Link machine — Veratheon',
  robots: { index: false, follow: false },
};

export default async function LinkMachinePage({
  searchParams,
}: {
  searchParams: Promise<{ code?: string }>;
}) {
  const { code = '' } = await searchParams;
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  const next = code ? `/link?code=${encodeURIComponent(code)}` : '/link';
  if (!user) {
    redirect(`/auth?next=${encodeURIComponent(next)}`);
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    redirect(`/auth/mfa?next=${encodeURIComponent(next)}`);
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="app" />
      <main className="px-4">
        <DeviceApproveCard initialCode={code} email={user.email || ''} />
      </main>
    </div>
  );
}
