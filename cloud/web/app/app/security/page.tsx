import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { countUnusedRecoveryCodes, getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { MfaSecurityPanel } from '@/components/MfaSecurityPanel';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Security',
  robots: { index: false, follow: false },
};

export default async function SecurityPage() {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  if (!user) {
    redirect('/auth?next=/app/security');
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    redirect('/auth/mfa?next=/app/security');
  }

  const remainingCodes = mfa.hasMfa ? await countUnusedRecoveryCodes(user.id) : 0;

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="security" />
      <MfaSecurityPanel
        email={user.email || ''}
        initialFactors={mfa.verifiedTotpFactors}
        initialRemainingCodes={remainingCodes}
      />
    </div>
  );
}
