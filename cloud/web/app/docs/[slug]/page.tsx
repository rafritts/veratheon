import type { Metadata } from 'next';
import { notFound } from 'next/navigation';
import { createClient } from '@/lib/supabase/server';
import { getDoc } from '@/lib/docs';
import { DocsShell } from '@/components/DocsShell';

export async function generateMetadata({
  params,
}: {
  params: Promise<{ slug: string }>;
}): Promise<Metadata> {
  const { slug } = await params;
  const doc = getDoc(slug);
  if (!doc) return { title: 'Not Found — Veratheon Docs' };
  return {
    title: `${doc.title} — Veratheon Docs`,
    description: doc.description,
    alternates: {
      canonical: `/docs/${doc.slug}`,
    },
    openGraph: {
      type: 'article',
      url: `https://veratheon.com/docs/${doc.slug}`,
      title: `${doc.title} — Veratheon Docs`,
      description: doc.description,
    },
  };
}

export default async function DocSlugPage({
  params,
}: {
  params: Promise<{ slug: string }>;
}) {
  const { slug } = await params;
  const doc = getDoc(slug);
  if (!doc) notFound();

  let email: string | null = null;
  try {
    const supabase = await createClient();
    const { data } = await supabase.auth.getUser();
    email = data.user?.email ?? null;
  } catch {
    email = null;
  }

  return <DocsShell doc={doc} email={email} />;
}
