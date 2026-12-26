import type { NextConfig } from 'next';

const nextConfig: NextConfig = {
  poweredByHeader: false,
  reactStrictMode: true,
  turbopack: {
    rules: {
      '*.css': {
        loaders: ['@tailwindcss/turbopack'],
        as: '*.css',
      },
    },
  },
  async rewrites() {
    return [
      {
        source: '/docs/:slug.md',
        destination: '/api/docs/:slug',
      },
    ];
  },
  async headers() {
    const baseHeaders = [
      { key: 'Strict-Transport-Security', value: 'max-age=63072000; includeSubDomains; preload' },
      { key: 'X-Frame-Options', value: 'DENY' },
      { key: 'X-Content-Type-Options', value: 'nosniff' },
    ];
    const appDocHeaders = [
      { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
      {
        key: 'Content-Security-Policy',
        value:
          "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self' data:; connect-src 'self' https://*.supabase.co wss://*.supabase.co; base-uri 'none'; object-src 'none'; form-action 'self' https://github.com https://*.supabase.co; frame-ancestors 'none'",
      },
    ];
    return [
      {
        source: '/(.*)',
        headers: baseHeaders,
      },
      {
        // Exclude /app/<slug> (except /app/security) so the Route Handler's per-host
        // strict CSP and Referrer-Policy: no-referrer are never overridden.
        source: '/((?!app/(?!security(?:/|$))).*)',
        headers: appDocHeaders,
      },
      {
        source: '/mux/:path*',
        headers: [{ key: 'Cache-Control', value: 'no-cache' }],
      },
      {
        source: '/mux/fonts/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
    ];
  },
};

export default nextConfig;
