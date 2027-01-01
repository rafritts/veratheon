import type { Metadata } from 'next';
import Link from 'next/link';
import { BrandHeader } from '@/components/BrandHeader';
import { GITHUB_URL, SITE_URL } from '@/lib/seo';

export const metadata: Metadata = {
  title: 'Terms of Service',
  description:
    'Terms of service for the veratheon.com control plane and Elastic License 2.0 (ELv2) overview for the Veratheon self-hosted binary.',
  alternates: { canonical: '/terms' },
  openGraph: {
    type: 'article',
    url: `${SITE_URL}/terms`,
    siteName: 'Veratheon',
    title: 'Terms of Service — Veratheon',
    description:
      'Straightforward terms for veratheon.com and Elastic License 2.0 (ELv2) for the self-hosted binary.',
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
    title: 'Terms of Service — Veratheon',
    description:
      'Straightforward terms for veratheon.com and Elastic License 2.0 (ELv2) for the self-hosted binary.',
    images: ['/opengraph-image'],
  },
};

export default function TermsPage() {
  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader />
      <main className="mx-auto max-w-3xl px-4 py-12 sm:px-6">
        <p className="text-xs font-semibold uppercase tracking-wider text-[var(--faint)]">Legal</p>
        <h1 className="mt-1 text-2xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-3xl">
          Terms of Service
        </h1>
        <p className="mt-2 text-xs text-[var(--faint)]">Effective date: December 28, 2026</p>

        <div className="mt-8 space-y-6 text-sm leading-relaxed text-[var(--dim)]">
          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">1. What Veratheon provides</h2>
            <p className="mt-2">
              Veratheon consists of (a) the self-hosted <code className="text-[var(--text)]">veratheon</code> and{' '}
              <code className="text-[var(--text)]">veratheon-tray</code> binaries that run on your own hardware, and (b)
              the optional <code className="text-[var(--text)]">veratheon.com</code> web control plane that stores a
              lightweight directory of your linked Tailscale machines.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">2. Software license (ELv2)</h2>
            <p className="mt-2">
              The Veratheon source code and binaries are licensed under the{' '}
              <a
                href={`${GITHUB_URL}/blob/main/LICENSE`}
                target="_blank"
                rel="noopener noreferrer"
                className="text-[var(--accent)] hover:underline"
              >
                Elastic License 2.0 (ELv2)
              </a>
              . You may freely use, inspect, modify, and self-host Veratheon for personal or internal commercial use. You
              may not provide Veratheon to third parties as a hosted or managed service, circumvent license restrictions,
              or remove copyright notices.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">3. Your machines &amp; security</h2>
            <p className="mt-2">
              Veratheon gives you remote shell access to machines you own or are authorized to administer. You are
              responsible for securing your Tailscale account, your <code className="text-[var(--text)]">veratheon.com</code>{' '}
              credentials (we strongly recommend enabling Authenticator 2FA under{' '}
              <Link href="/app/security" className="text-[var(--accent)] hover:underline">
                /app/security
              </Link>
              ), and any commands executed by you or AI agents you grant terminal access to.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">4. Acceptable use</h2>
            <p className="mt-2">
              Do not abuse, probe, disrupt, or overload the <code className="text-[var(--text)]">veratheon.com</code>{' '}
              control plane, or attempt to access accounts or machine metadata that do not belong to you.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">5. Warranty &amp; liability</h2>
            <p className="mt-2">
              Veratheon and <code className="text-[var(--text)]">veratheon.com</code> are provided &ldquo;as is&rdquo;
              without warranties of any kind. To the maximum extent permitted by law, the maintainers are not liable for
              indirect, incidental, or consequential damages, data loss, or service interruptions resulting from your use
              of the software or control plane.
            </p>
          </section>

          <section>
            <h2 className="text-base font-semibold text-[var(--text-strong)]">6. Privacy, contact &amp; termination</h2>
            <p className="mt-2">
              Veratheon and <code className="text-[var(--text)]">veratheon.com</code> are operated by Ryan Fritts. See our{' '}
              <Link href="/privacy" className="text-[var(--accent)] hover:underline">
                Privacy Policy
              </Link>{' '}
              for details on what minimal data we store. You may stop using <code className="text-[var(--text)]">veratheon.com</code>{' '}
              and permanently delete your account at any time from{' '}
              <Link href="/app/security" className="text-[var(--accent)] hover:underline">
                /app/security
              </Link>
              . Questions or support requests can be sent to{' '}
              <a href="mailto:support@veratheon.com" className="text-[var(--accent)] hover:underline">
                support@veratheon.com
              </a>
              .
            </p>
          </section>
        </div>
      </main>
    </div>
  );
}
