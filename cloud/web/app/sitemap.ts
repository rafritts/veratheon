import type { MetadataRoute } from 'next';
import { DOCS } from '@/lib/docs';

const SITE = 'https://veratheon.com';

export default function sitemap(): MetadataRoute.Sitemap {
  const now = new Date();
  return [
    {
      url: SITE,
      lastModified: now,
      changeFrequency: 'weekly',
      priority: 1,
    },
    ...DOCS.map((doc) => ({
      url: `${SITE}/docs/${doc.slug}`,
      lastModified: now,
      changeFrequency: 'weekly' as const,
      priority: doc.slug === 'getting-started' ? 0.9 : 0.8,
    })),
  ];
}
