import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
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

  if (!user) {
    const next = code ? `/login/device?code=${encodeURIComponent(code)}` : '/login/device';
    redirect(`/auth?next=${encodeURIComponent(next)}`);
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
