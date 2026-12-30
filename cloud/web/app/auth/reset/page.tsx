import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { ResetPasswordCard } from '@/components/ResetPasswordCard';

export const dynamic = 'force-dynamic';

export const metadata: Metadata = {
  title: 'Reset password',
  robots: { index: false, follow: false },
};

export default async function ResetPasswordPage() {
  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();

  if (!user) {
    redirect('/auth?error=exchange');
  }

  const mfa = await getMfaStatus(supabase, user);
  if (mfa.requiresChallenge) {
    redirect('/auth/mfa?next=/auth/reset');
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={user.email} active="auth" />
      <main className="px-4">
        <ResetPasswordCard email={user.email || ''} />
      </main>
    </div>
  );
}
