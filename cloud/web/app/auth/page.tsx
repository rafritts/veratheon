import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { AuthForm } from '@/components/AuthForm';
import { sanitizeNextPath } from '@/lib/validate';

export default async function AuthPage({
  searchParams,
}: {
  searchParams: Promise<{ next?: string; error?: string }>;
}) {
  const { next, error } = await searchParams;
  const safeNext = sanitizeNextPath(next);

  const supabase = await createClient();
  const {
    data: { user },
  } = await supabase.auth.getUser();
  if (user) {
    const mfa = await getMfaStatus(supabase, user);
    if (mfa.requiresChallenge) {
      redirect(`/auth/mfa?next=${encodeURIComponent(safeNext)}`);
    }
    redirect(safeNext);
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader active="auth" />
      <main className="px-4">
        <AuthForm nextPath={safeNext} initialError={error || ''} />
      </main>
    </div>
  );
}
