import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { sanitizeNextPath } from '@/lib/validate';
import { BrandHeader } from '@/components/BrandHeader';
import { MfaVerifyCard } from '@/components/MfaVerifyCard';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Two-factor verification',
  robots: { index: false, follow: false },
};

export default async function MfaChallengePage({
  searchParams,
}: {
  searchParams: Promise<{ next?: string }>;
}) {
  const { next } = await searchParams;
  const safeNext = sanitizeNextPath(next);

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  if (!user) {
    redirect(`/auth?next=${encodeURIComponent(safeNext)}`);
  }

  const mfa = await getMfaStatus(supabase, user);
  if (!mfa.requiresChallenge) {
    redirect(safeNext);
  }

  const primaryFactorId = mfa.verifiedTotpFactors[0]?.id || '';

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="auth" hideAppLinks />
      <main className="px-4">
        <MfaVerifyCard email={user.email || ''} nextPath={safeNext} factorId={primaryFactorId} />
      </main>
    </div>
  );
}
