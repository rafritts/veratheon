import type { Metadata } from 'next';
import { notFound } from 'next/navigation';
import { DOCS, getDoc } from '@/lib/docs';
import { buildDocJsonLd, serializeJsonLd, SITE_URL } from '@/lib/seo';
import { DocsShell } from '@/components/DocsShell';

export const dynamicParams = false;

export function generateStaticParams() {
  return DOCS.map((doc) => ({ slug: doc.slug }));
}

export async function generateMetadata({
  params,
}: {
  params: Promise<{ slug: string }>;
}): Promise<Metadata> {
  const { slug } = await params;
  const doc = getDoc(slug);
  if (!doc) return { title: 'Not Found' };
  const fullTitle = `${doc.title} — Veratheon Docs`;
  const url = `${SITE_URL}/docs/${doc.slug}`;
  return {
    title: { absolute: fullTitle },
    description: doc.description,
    alternates: {
      canonical: `/docs/${doc.slug}`,
    },
    openGraph: {
      type: 'article',
      url,
      siteName: 'Veratheon',
      title: fullTitle,
      description: doc.description,
    },
    twitter: {
      card: 'summary_large_image',
      title: fullTitle,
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

  const jsonLd = serializeJsonLd(buildDocJsonLd(doc));

  return (
    <>
      <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: jsonLd }} />
      <DocsShell doc={doc} />
    </>
  );
}
