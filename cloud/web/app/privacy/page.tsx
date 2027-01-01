import type { Metadata } from 'next';
import Link from 'next/link';
import { BrandHeader } from '@/components/BrandHeader';
import { GITHUB_URL, SITE_URL } from '@/lib/seo';

export const metadata: Metadata = {
  title: 'Privacy Policy',
  description:
    'Plain-English privacy policy for Veratheon: zero-knowledge control plane, direct Tailscale terminal traffic, minimal stored metadata, and instant account deletion.',
  alternates: { canonical: '/privacy' },
  openGraph: {
    type: 'article',
    url: `${SITE_URL}/privacy`,
    siteName: 'Veratheon',
    title: 'Privacy Policy — Veratheon',
    description:
      'Veratheon terminal I/O, tmux scrollback, files, and LLM keys never touch our servers.',
    images: [
      {
        url: '/opengraph-image',
        width: 1200,
        height: 630,
        alt: 'Veratheon — Self-Hosted tmux Web UI & MCP Server',
      },
    ],
  },
  twitter: {
    card: 'summary_large_image',
    title: 'Privacy Policy — Veratheon',
    description:
      'Veratheon terminal I/O, tmux scrollback, files, and LLM keys never touch our servers.',
    images: ['/opengraph-image'],
  },
};

export default function PrivacyPage() {
  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader />
      <main className="mx-auto max-w-3xl px-4 py-12 sm:px-6">
        <p className="text-xs font-semibold uppercase tracking-wider text-[var(--faint)]">Legal</p>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-3xl">
          Privacy Policy
        </h1>
        <p className="mt-2 text-xs text-[var(--faint)]">Effective date: December 28, 2026</p>

        <div className="mt-8 space-y-6 text-sm leading-relaxed text-[var(--dim)]">
          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">1. Zero-knowledge architecture</h2>
            <p className="mt-2">
              Veratheon is self-hosted software. When you open a machine from{' '}
              <code className="text-[var(--text)]">veratheon.com/app/&lt;slug&gt;</code>, your browser connects{' '}
              <strong className="text-[var(--text-strong)]">directly</strong> to your own hardware over private Tailscale
              HTTPS and WebSockets. Terminal output, keystrokes, tmux scrollback, local files, git diffs, pasted images,
              and your LLM subscriptions or API keys never pass through Veratheon servers.
            </p>
            <p className="mt-2">
              If you run the self-hosted binary without running{' '}
              <code className="text-[var(--text)]">veratheon link</code> (and without invoking the optional{' '}
              <code className="text-[var(--text)]">feedback</code> MCP verb), the binary sends zero data to{' '}
              <code className="text-[var(--text)]">veratheon.com</code>.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">2. What we store if you create an account</h2>
            <ul className="mt-2 list-disc space-y-1.5 pl-5">
              <li>
                <strong className="text-[var(--text-strong)]">Account identity:</strong> your email address and sign-in
                provider identifier (GitHub OAuth, Google OAuth, or email/password), plus optional TOTP two-factor
                metadata and hashed backup recovery codes.
              </li>
              <li>
                <strong className="text-[var(--text-strong)]">Linked host directory:</strong> when you run{' '}
                <code className="text-[var(--text)]">veratheon link</code>, we store your machine&apos;s host ID, display
                name, slug, accent color, OS/architecture, Veratheon build ID, Tailscale HTTPS origin, hashed sync token,
                and a server-verified, column-restricted per-host browser capability token.
              </li>
              <li>
                <strong className="text-[var(--text-strong)]">Optional feedback reports:</strong> if you or an agent
                explicitly submit a Veratheon bug report via the <code className="text-[var(--text)]">feedback</code>{' '}
                verb, we store the title, summary, and Veratheon version (scrubbed for secret patterns).
              </li>
            </ul>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">3. Infrastructure &amp; cookies</h2>
            <p className="mt-2">
              <code className="text-[var(--text)]">veratheon.com</code> is hosted on Vercel, uses Supabase (Postgres
              with Row Level Security) for authentication and your linked host directory, and uses Resend to deliver
              transactional authentication emails (sign-up confirmations and password resets). We use strictly necessary
              session cookies for authentication and local storage for UI preferences (theme, font, layout). We do not run
              third-party ad trackers, behavioral analytics, or sell user data.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">4. Retention &amp; deletion</h2>
            <p className="mt-2">
              You can unlink any machine anytime with <code className="text-[var(--text)]">veratheon unlink</code> or
              from <Link href="/app" className="text-[var(--accent)] hover:underline">/app</Link>. You can permanently
              delete your entire account and all stored host metadata immediately from{' '}
              <Link href="/app/security" className="text-[var(--accent)] hover:underline">
                Security settings
              </Link>
              .
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">5. Operator &amp; contact</h2>
            <p className="mt-2">
              Veratheon and <code className="text-[var(--text)]">veratheon.com</code> are operated by Ryan Fritts. For
              privacy inquiries or data requests, email{' '}
              <a href="mailto:privacy@veratheon.com" className="text-[var(--accent)] hover:underline">
                privacy@veratheon.com
              </a>
              . For general account or product support, email{' '}
              <a href="mailto:support@veratheon.com" className="text-[var(--accent)] hover:underline">
                support@veratheon.com
              </a>
              . For security vulnerabilities, please submit a private advisory on{' '}
              <a
                href={`${GITHUB_URL}/security/advisories/new`}
                target="_blank"
                rel="noopener noreferrer"
                className="text-[var(--accent)] hover:underline"
              >
                github.com/rafritts/veratheon
              </a>
              .
            </p>
          </section>
        </div>
      </main>
    </div>
  );
}
