import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { DeviceApproveCard } from '@/components/DeviceApproveCard';

export const dynamic = 'force-dynamic';

export default async function DeviceLoginPage({
  searchParams,
}: {
  searchParams: Promise<{ code?: string }>;
}) {
  const { code = '' } = await searchParams;
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  const next = code ? `/login/device?code=${encodeURIComponent(code)}` : '/login/device';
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
