import fs from 'node:fs';
import path from 'node:path';
import { execSync } from 'node:child_process';
import type { NextConfig } from 'next';

function resolveAppVersion(): string {
  for (const candidate of [
    path.resolve(process.cwd(), '../../VERSION'),
    path.resolve(process.cwd(), 'VERSION'),
  ]) {
    try {
      const v = fs.readFileSync(candidate, 'utf8').trim();
      if (v) return v.startsWith('v') ? v : `v${v}`;
    } catch {}
  }
  try {
    const pkg = JSON.parse(fs.readFileSync(path.resolve(process.cwd(), 'package.json'), 'utf8')) as {
      version?: string;
    };
    if (pkg.version) return pkg.version.startsWith('v') ? pkg.version : `v${pkg.version}`;
  } catch {}
  return 'v0.1.0';
}

function resolveAppCommit(): string {
  const vercelSha = (process.env.VERCEL_GIT_COMMIT_SHA || '').trim();
  if (vercelSha) return vercelSha.slice(0, 7);
  try {
    const rev = execSync('git rev-parse --short HEAD', { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
    if (rev) return rev;
  } catch {}
  return 'dev';
}

const APP_VERSION = resolveAppVersion();
const APP_COMMIT = resolveAppCommit();
const APP_BUILD = APP_COMMIT && APP_COMMIT !== APP_VERSION ? `${APP_VERSION}+${APP_COMMIT}` : APP_VERSION;

const nextConfig: NextConfig = {
  env: {
    NEXT_PUBLIC_APP_VERSION: APP_VERSION,
    NEXT_PUBLIC_APP_COMMIT: APP_COMMIT,
    NEXT_PUBLIC_APP_BUILD: APP_BUILD,
  },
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
  async redirects() {
    return [
      {
        source: '/:path*',
        has: [{ type: 'host', value: 'www.veratheon.com' }],
        destination: 'https://veratheon.com/:path*',
        permanent: true,
      },
      {
        source: '/:path*',
        has: [{ type: 'host', value: 'veratheon.vercel.app' }],
        destination: 'https://veratheon.com/:path*',
        permanent: true,
      },
      {
        source: '/docs',
        destination: '/docs/getting-started',
        permanent: true,
      },
    ];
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
    let supabaseHttps = 'https://*.supabase.co';
    let supabaseWss = 'wss://*.supabase.co';
    try {
      const raw = (process.env.NEXT_PUBLIC_SUPABASE_URL || '').trim();
      if (raw) {
        const u = new URL(raw);
        if (u.protocol === 'https:' && u.host) {
          supabaseHttps = `https://${u.host}`;
          supabaseWss = `wss://${u.host}`;
        }
      }
    } catch {}

    const baseHeaders = [
      { key: 'Strict-Transport-Security', value: 'max-age=63072000; includeSubDomains; preload' },
      { key: 'X-Frame-Options', value: 'DENY' },
      { key: 'X-Content-Type-Options', value: 'nosniff' },
      { key: 'Cross-Origin-Opener-Policy', value: 'same-origin' },
      { key: 'Permissions-Policy', value: 'camera=(), microphone=(), geolocation=(), payment=()' },
    ];
    const appDocHeaders = [
      { key: 'Referrer-Policy', value: 'strict-origin-when-cross-origin' },
      {
        key: 'Content-Security-Policy',
        value:
          `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ${supabaseHttps} ${supabaseWss}; base-uri 'none'; object-src 'none'; form-action 'self' https://github.com ${supabaseHttps}; frame-ancestors 'none'`,
      },
    ];
    const sensitivePageHeaders = [
      { key: 'Cache-Control', value: 'no-store, private' },
      { key: 'Referrer-Policy', value: 'same-origin' },
      { key: 'X-Robots-Tag', value: 'noindex, nofollow' },
      {
        key: 'Content-Security-Policy',
        value:
          `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ${supabaseHttps} ${supabaseWss}; base-uri 'none'; object-src 'none'; form-action 'self' https://github.com ${supabaseHttps}; frame-ancestors 'none'`,
      },
    ];
    const appDashboardHeaders = [
      { key: 'Cache-Control', value: 'no-store, private' },
      { key: 'Referrer-Policy', value: 'same-origin' },
      { key: 'X-Robots-Tag', value: 'noindex, nofollow' },
      {
        key: 'Content-Security-Policy',
        value:
          `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ${supabaseHttps} ${supabaseWss} https://*.ts.net https://*.ts.net:*; base-uri 'none'; object-src 'none'; form-action 'self' https://github.com ${supabaseHttps}; frame-ancestors 'none'`,
      },
    ];
    const svgSandboxHeaders = [
      { key: 'Content-Security-Policy', value: "default-src 'none'; style-src 'unsafe-inline'; sandbox" },
    ];
    return [
      {
        source: '/(.*)',
        headers: baseHeaders,
      },
      {
        // Exclude /app and /app/<slug> (handled separately below or by route.ts).
        source: '/((?!app(?:/|$)).*)',
        headers: appDocHeaders,
      },
      {
        source: '/auth',
        headers: sensitivePageHeaders,
      },
      {
        source: '/auth/:path*',
        headers: sensitivePageHeaders,
      },
      {
        source: '/link',
        headers: sensitivePageHeaders,
      },
      {
        source: '/link/:path*',
        headers: sensitivePageHeaders,
      },
      {
        source: '/app/security',
        headers: sensitivePageHeaders,
      },
      {
        source: '/app/security/:path*',
        headers: sensitivePageHeaders,
      },
      {
        source: '/app',
        headers: appDashboardHeaders,
      },
      {
        source: '/api/((?!docs/).*)',
        headers: [{ key: 'X-Robots-Tag', value: 'noindex, nofollow' }],
      },
      {
        source: '/.well-known/security.txt',
        headers: [
          { key: 'Content-Type', value: 'text/plain; charset=utf-8' },
          { key: 'Cache-Control', value: 'public, max-age=86400' },
        ],
      },
      {
        source: '/mark.svg',
        headers: svgSandboxHeaders,
      },
      {
        source: '/mux/favicon.svg',
        headers: svgSandboxHeaders,
      },
      {
        source: '/mux/icons/agents/:name.svg',
        headers: svgSandboxHeaders,
      },
      {
        source: '/mux/fonts/:pack/:file.svg',
        headers: svgSandboxHeaders,
      },
      {
        source: '/sw.js',
        headers: [
          { key: 'Cache-Control', value: 'no-cache, no-store, must-revalidate' },
          { key: 'Service-Worker-Allowed', value: '/' },
        ],
      },
      {
        source: '/manifest.webmanifest',
        headers: [
          { key: 'Content-Type', value: 'application/manifest+json; charset=utf-8' },
          { key: 'Cache-Control', value: 'no-cache' },
        ],
      },
      {
        source: '/mux/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=3600, stale-while-revalidate=86400' }],
      },
      {
        source: '/mux/app-:hash.js',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
      {
        source: '/mux/boot-:hash.js',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
      {
        source: '/mux/style-:hash.css',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
      {
        source: '/mux/fonts/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=31536000, immutable' }],
      },
      {
        source: '/mux/vendor/hljs/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=604800, stale-while-revalidate=86400' }],
      },
      {
        source: '/mux/icons/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=604800, stale-while-revalidate=86400' }],
      },
      {
        source: '/screenshots/:path*',
        headers: [{ key: 'Cache-Control', value: 'public, max-age=604800, stale-while-revalidate=86400' }],
      },
    ];
  },
};

export default nextConfig;
