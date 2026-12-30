import type { Metadata, Viewport } from 'next';
import { PwaRegister } from '@/components/PwaRegister';
import './globals.css';

export const viewport: Viewport = {
  width: 'device-width',
  initialScale: 1,
  viewportFit: 'cover',
  themeColor: [
    { media: '(prefers-color-scheme: dark)', color: '#101010' },
    { media: '(prefers-color-scheme: light)', color: '#f5f2ec' },
  ],
};

export const metadata: Metadata = {
  metadataBase: new URL('https://veratheon.com'),
  title: {
    default: 'Veratheon — Self-Hosted tmux Web UI & MCP Server',
    template: '%s — Veratheon',
  },
  description:
    'Self-hosted pure-Go tmux web UI and MCP server. Open real tmux sessions from any browser or phone over Tailscale — zero cloud relay, BYOS/BYOK.',
  keywords: [
    'tmux',
    'tmux web ui',
    'web terminal',
    'terminal multiplexer',
    'mobile tmux',
    'self-hosted',
    'tailscale',
    'mcp server',
    'pwa',
    'claude code',
    'codex',
  ],
  applicationName: 'Veratheon',
  alternates: {
    canonical: '/',
  },
  openGraph: {
    type: 'website',
    locale: 'en_US',
    url: 'https://veratheon.com',
    siteName: 'Veratheon',
    title: 'Veratheon — Self-Hosted tmux Web UI & MCP Server',
    description:
      'Self-hosted pure-Go tmux web UI and MCP server. Open real tmux sessions from any browser or phone over Tailscale — zero cloud relay.',
  },
  twitter: {
    card: 'summary_large_image',
    title: 'Veratheon — Self-Hosted tmux Web UI & MCP Server',
    description:
      'Self-hosted pure-Go tmux web UI and MCP server over Tailscale. Zero cloud relay — bring your own machines and subscriptions.',
  },
  manifest: '/manifest.webmanifest',
  appleWebApp: {
    capable: true,
    title: 'Veratheon',
    statusBarStyle: 'black-translucent',
  },
  icons: {
    icon: [
      { url: '/mark.svg', type: 'image/svg+xml' },
      { url: '/favicon-32.png', type: 'image/png', sizes: '32x32' },
      { url: '/icon-192.png', type: 'image/png', sizes: '192x192' },
    ],
    apple: [{ url: '/apple-touch-icon.png', sizes: '180x180', type: 'image/png' }],
  },
};

const THEME_BOOT = `(function(){try{var s={};try{s=JSON.parse(localStorage.getItem('veratheon.settings'))||{};}catch(e){}var t=localStorage.getItem('veratheon.theme');if(t!=='light'&&t!=='dark'){t=(s.theme==='light'||s.theme==='dark')?s.theme:(matchMedia('(prefers-color-scheme: light)').matches?'light':'dark');}document.documentElement.dataset.theme=t;var c=t==='light'?'#f5f2ec':'#101010';document.querySelectorAll('meta[name="theme-color"]').forEach(function(m){m.setAttribute('content',c);});var ua=navigator.userAgent||'';if(matchMedia('(display-mode: standalone)').matches&&/Macintosh/.test(ua)&&/AppleWebKit/.test(ua)&&!/Chrome|Chromium|CriOS|Edg|Firefox|FxiOS|OPR|Brave/.test(ua)&&!(navigator.maxTouchPoints>1)){document.documentElement.setAttribute('data-mac-webapp','1');}}catch(e){}})();`;

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: THEME_BOOT }} />
      </head>
      <body className="min-h-screen antialiased">
        <PwaRegister />
        {children}
      </body>
    </html>
  );
}
