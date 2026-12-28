import { DOCS, getDoc } from '@/lib/docs';
import { OG_SIZE, renderOgCard } from '@/lib/og';

export const alt = 'Veratheon Documentation';
export const size = OG_SIZE;
export const contentType = 'image/png';

export function generateStaticParams() {
  return DOCS.map((doc) => ({ slug: doc.slug }));
}

export default async function DocOpenGraphImage({
  params,
}: {
  params: Promise<{ slug: string }>;
}) {
  const { slug } = await params;
  const doc = getDoc(slug) ?? DOCS[0];

  return renderOgCard({
    eyebrow: `Veratheon Docs · ${doc.section}`,
    title: doc.title,
    description: doc.description,
    footerLeft: `veratheon.com/docs/${doc.slug}`,
    footerRight: 'Self-Hosted tmux & MCP',
  });
}
