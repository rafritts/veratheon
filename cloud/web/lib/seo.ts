import { APP_VERSION } from '@/lib/build';
import type { DocPage } from '@/lib/docs';

export const SITE_URL = 'https://veratheon.com';
export const GITHUB_URL = 'https://github.com/rafritts/veratheon';
export const SITE_UPDATED_AT = '2027-01-01';

export function serializeJsonLd(data: unknown): string {
  return JSON.stringify(data).replace(/</g, '\\u003c');
}

function stripMarkdown(md: string): string {
  return md
    .replace(/\[([^\]]+)\]\([^)]+\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/\*\*([^*]+)\*\*/g, '$1')
    .replace(/\*([^*]+)\*/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
}

function extractFaqItems(markdown: string): Array<{ question: string; answer: string }> {
  const sections = markdown.split(/\n##\s+/).slice(1);
  const items: Array<{ question: string; answer: string }> = [];
  for (const section of sections) {
    const [rawQ, ...rest] = section.split('\n');
    const question = stripMarkdown(rawQ || '');
    const answer = stripMarkdown(rest.join('\n'));
    if (question && answer) {
      items.push({ question, answer });
    }
  }
  return items;
}

export function buildHomeJsonLd() {
  const version = APP_VERSION.replace(/^v/i, '');
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'WebSite',
        '@id': `${SITE_URL}/#website`,
        name: 'Veratheon',
        url: SITE_URL,
        description:
          'Self-hosted pure-Go tmux web UI and MCP server over Tailscale. Bring your own machines and subscriptions.',
        inLanguage: 'en-US',
        sameAs: [GITHUB_URL],
      },
      {
        '@type': 'SoftwareApplication',
        '@id': `${SITE_URL}/#software`,
        name: 'Veratheon',
        alternateName: 'Veratheon Terminal Multiplexer',
        applicationCategory: 'DeveloperApplication',
        applicationSubCategory: 'Terminal Multiplexer',
        operatingSystem: 'macOS, Linux',
        softwareVersion: version,
        url: SITE_URL,
        screenshot: `${SITE_URL}/screenshots/desktop.png`,
        downloadUrl: `${GITHUB_URL}/releases`,
        installUrl: `${SITE_URL}/install`,
        license: 'https://www.elastic.co/licensing/elastic-license',
        isAccessibleForFree: true,
        description:
          'Self-hosted pure-Go terminal multiplexer over real tmux 3.4+ and 7-verb MCP server. Open live terminal sessions from any browser or phone over Tailscale with zero cloud relay.',
        sameAs: [GITHUB_URL],
        offers: {
          '@type': 'Offer',
          price: '0',
          priceCurrency: 'USD',
        },
        featureList: [
          'Live tmux 3.4+ control-mode web and mobile terminal multiplexer',
          'Installable PWA for iOS, macOS, Windows, and Linux',
          'Direct peer-to-peer Tailscale HTTPS and WebSockets with zero cloud relay',
          '7-verb MCP server for Claude Code, Codex, Antigravity, and Gemini CLI',
          'Live agent detection, git diff viewer, file browser, and native menu bar tray',
        ],
      },
    ],
  };
}

export function buildDocJsonLd(doc: DocPage) {
  const docUrl = `${SITE_URL}/docs/${doc.slug}`;
  const graph: Array<Record<string, unknown>> = [
    {
      '@type': 'BreadcrumbList',
      itemListElement: [
        {
          '@type': 'ListItem',
          position: 1,
          name: 'Veratheon',
          item: SITE_URL,
        },
        {
          '@type': 'ListItem',
          position: 2,
          name: 'Docs',
          item: `${SITE_URL}/docs/getting-started`,
        },
        {
          '@type': 'ListItem',
          position: 3,
          name: doc.title,
          item: docUrl,
        },
      ],
    },
    {
      '@type': 'TechArticle',
      headline: doc.title,
      description: doc.description,
      url: docUrl,
      dateModified: doc.updatedAt,
      inLanguage: 'en-US',
      isPartOf: {
        '@type': 'WebSite',
        '@id': `${SITE_URL}/#website`,
        name: 'Veratheon',
        url: SITE_URL,
      },
    },
  ];

  if (doc.slug === 'faq') {
    const faqs = extractFaqItems(doc.markdown);
    if (faqs.length > 0) {
      graph.push({
        '@type': 'FAQPage',
        mainEntity: faqs.map((item) => ({
          '@type': 'Question',
          name: item.question,
          acceptedAnswer: {
            '@type': 'Answer',
            text: item.answer,
          },
        })),
      });
    }
  }

  return {
    '@context': 'https://schema.org',
    '@graph': graph,
  };
}
