import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { sanitizeNextPath } from '@/lib/validate';
import { BrandHeader } from '@/components/BrandHeader';
import { MfaSetupCard } from '@/components/MfaSetupCard';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Set up two-factor authentication',
  robots: { index: false, follow: false },
};

export default async function MfaSetupPage({
  searchParams,
}: {
  searchParams: Promise<{ next?: string; recovered?: string }>;
}) {
  const { next, recovered } = await searchParams;
  const safeNext = sanitizeNextPath(next);

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  if (!user) {
    redirect(`/auth?next=${encodeURIComponent(safeNext)}`);
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    redirect(`/auth/mfa?next=${encodeURIComponent(safeNext)}`);
  }
  if (mfa.hasMfa) {
    redirect('/app/security');
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="security" />
      <main className="px-4 pb-12">
        <MfaSetupCard
          email={user.email || ''}
          nextPath={safeNext}
          recovered={recovered === '1'}
        />
      </main>
    </div>
  );
}
