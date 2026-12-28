import type { Metadata } from 'next';
import { createClient } from '@/lib/supabase/server';
import { DOCS } from '@/lib/docs';
import { DocsShell } from '@/components/DocsShell';

export const metadata: Metadata = {
  title: 'Docs — Veratheon',
  description: DOCS[0].description,
  alternates: {
    canonical: `/docs/${DOCS[0].slug}`,
  },
};

export default async function DocsIndexPage() {
  let email: string | null = null;
  try {
    const supabase = await createClient();
    const { data } = await supabase.auth.getUser();
    email = data.user?.email ?? null;
  } catch {
    email = null;
  }

  return <DocsShell doc={DOCS[0]} email={email} />;
}
