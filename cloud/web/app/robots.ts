import type { MetadataRoute } from 'next';

export default function robots(): MetadataRoute.Robots {
  return {
    rules: [
      {
        userAgent: '*',
        allow: ['/', '/docs', '/docs/'],
        disallow: ['/app', '/app/', '/auth', '/auth/', '/link', '/api/'],
      },
    ],
    sitemap: 'https://veratheon.com/sitemap.xml',
    host: 'https://veratheon.com',
  };
}
