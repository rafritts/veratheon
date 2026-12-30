import type { MetadataRoute } from 'next';
import { DOCS } from '@/lib/docs';
import { SITE_UPDATED_AT, SITE_URL } from '@/lib/seo';

export default function sitemap(): MetadataRoute.Sitemap {
  return [
    {
      url: SITE_URL,
      lastModified: new Date(SITE_UPDATED_AT),
      changeFrequency: 'weekly',
      priority: 1,
    },
    ...DOCS.map((doc) => ({
      url: `${SITE_URL}/docs/${doc.slug}`,
      lastModified: new Date(doc.updatedAt),
      changeFrequency: 'weekly' as const,
      priority: doc.slug === 'getting-started' ? 0.9 : 0.8,
    })),
    {
      url: `${SITE_URL}/privacy`,
      lastModified: new Date(SITE_UPDATED_AT),
      changeFrequency: 'monthly',
      priority: 0.4,
    },
    {
      url: `${SITE_URL}/terms`,
      lastModified: new Date(SITE_UPDATED_AT),
      changeFrequency: 'monthly',
      priority: 0.4,
    },
  ];
}
