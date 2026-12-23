import type { Metadata } from 'next';
import './globals.css';

export const metadata: Metadata = {
  title: 'Veratheon — Terminal Multiplexer & Unified MCP Server',
  description:
    'Self-hosted pure-Go terminal multiplexer, local SQLite workspace engine, and unified MCP server. Bring your own machines and subscriptions.',
  icons: { icon: '/mark.svg', apple: '/icon-512.png' },
};

const THEME_BOOT = `(function(){try{var t=localStorage.getItem('veratheon.theme');if(t!=='light'&&t!=='dark'){t=matchMedia('(prefers-color-scheme: light)').matches?'light':'dark';}document.documentElement.dataset.theme=t;}catch(e){}})();`;

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: THEME_BOOT }} />
      </head>
      <body className="min-h-screen antialiased">{children}</body>
    </html>
  );
}
