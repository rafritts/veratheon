import type { Metadata } from 'next';
import { redirect } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getMfaStatus } from '@/lib/mfa';
import { BrandHeader } from '@/components/BrandHeader';
import { AuthForm } from '@/components/AuthForm';
import { sanitizeNextPath } from '@/lib/validate';

export const metadata: Metadata = {
  title: 'Sign in',
  robots: { index: false, follow: false },
};

const AUTH_ERROR_MESSAGES: Record<string, string> = {
  oauth: 'Sign-in was cancelled or refused by the identity provider. Please try again.',
  exchange: 'Could not complete sign-in. Your sign-in link may have expired — please try again.',
  rate_limit: 'Too many sign-in attempts. Wait a minute and try again.',
};

export default async function AuthPage({
  searchParams,
}: {
  searchParams: Promise<{ next?: string; error?: string }>;
}) {
  const { next, error } = await searchParams;
  const safeNext = sanitizeNextPath(next);
  const safeError = error ? (AUTH_ERROR_MESSAGES[error] ?? 'Sign-in failed. Please try again.') : '';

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

  const googleEnabled = Boolean(
    process.env.GOOGLE_CLIENT_ID?.trim() && process.env.GOOGLE_CLIENT_SECRET?.trim(),
  );

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={null} active="auth" />
      <main className="px-4">
        <AuthForm nextPath={safeNext} initialError={safeError} googleEnabled={googleEnabled} />
      </main>
    </div>
  );
}
