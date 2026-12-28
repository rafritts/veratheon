import Link from 'next/link';
import { ArrowLeft, ArrowRight, FileCode2 } from 'lucide-react';
import { DOCS, DOC_SECTIONS, docToLLMMarkdown, type DocPage } from '@/lib/docs';
import { BrandHeader } from './BrandHeader';
import { CopyForLLMButton } from './CopyForLLMButton';
import { DocMarkdown } from './DocMarkdown';

export function DocsShell({
  doc,
  email,
}: {
  doc: DocPage;
  email?: string | null;
}) {
  const idx = DOCS.findIndex((d) => d.slug === doc.slug);
  const prev = idx > 0 ? DOCS[idx - 1] : null;
  const next = idx >= 0 && idx < DOCS.length - 1 ? DOCS[idx + 1] : null;
  const llmMarkdown = docToLLMMarkdown(doc);

  return (
    <div className="min-h-screen bg-[var(--bg)] text-[var(--text)]">
      <BrandHeader email={email} active="docs" />

      <div className="mx-auto max-w-5xl px-4 py-8 sm:px-6 lg:grid lg:grid-cols-[220px_minmax(0,1fr)] lg:gap-10">
        {/* Mobile nav */}
        <nav
          aria-label="Documentation sections"
          className="mb-6 flex gap-1.5 overflow-x-auto pb-2 lg:hidden"
        >
          {DOCS.map((item) => {
            const active = item.slug === doc.slug;
            return (
              <Link
                key={item.slug}
                href={`/docs/${item.slug}`}
                aria-current={active ? 'page' : undefined}
                className={`shrink-0 rounded-md px-3 py-1.5 text-xs font-medium ${
                  active
                    ? 'border border-[var(--line)] bg-[var(--panel-2)] text-[var(--text-strong)]'
                    : 'text-[var(--dim)] hover:text-[var(--text)]'
                }`}
              >
                {item.shortTitle}
              </Link>
            );
          })}
        </nav>

        {/* Desktop sidebar */}
        <aside className="hidden lg:block">
          <nav aria-label="Documentation" className="sticky top-20 space-y-6">
            {DOC_SECTIONS.map((section) => {
              const items = DOCS.filter((d) => d.section === section);
              return (
                <div key={section}>
                  <p className="mb-2 px-2.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--faint)]">
                    {section}
                  </p>
                  <ul className="space-y-0.5">
                    {items.map((item) => {
                      const active = item.slug === doc.slug;
                      return (
                        <li key={item.slug}>
                          <Link
                            href={`/docs/${item.slug}`}
                            aria-current={active ? 'page' : undefined}
                            className={`block rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors ${
                              active
                                ? 'border border-[var(--line)] bg-[var(--panel)] text-[var(--text-strong)]'
                                : 'text-[var(--dim)] hover:bg-[var(--panel)]/60 hover:text-[var(--text)]'
                            }`}
                          >
                            {item.shortTitle}
                          </Link>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              );
            })}

            <div className="border-t border-[var(--line)] pt-4">
              <a
                href="/llms.txt"
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex items-center gap-1.5 px-2.5 text-xs text-[var(--dim)] hover:text-[var(--text)]"
              >
                <FileCode2 className="h-3.5 w-3.5" aria-hidden="true" />
                <span className="font-mono">llms.txt</span>
              </a>
            </div>
          </nav>
        </aside>

        {/* Main article */}
        <main className="min-w-0 pb-16">
          <article>
            <header className="border-b border-[var(--line)] pb-5">
              <div className="flex flex-wrap items-start justify-between gap-4">
                <div className="min-w-0 flex-1">
                  <nav
                    aria-label="Breadcrumb"
                    className="flex items-center gap-1.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--faint)]"
                  >
                    <Link href="/" className="hover:text-[var(--dim)]">
                      Veratheon
                    </Link>
                    <span aria-hidden="true">/</span>
                    <Link href="/docs/getting-started" className="hover:text-[var(--dim)]">
                      Docs
                    </Link>
                    <span aria-hidden="true">/</span>
                    <span>{doc.section}</span>
                  </nav>
                  <h1 className="mt-1.5 text-2xl font-semibold tracking-tight text-[var(--text-strong)] sm:text-3xl">
                    {doc.title}
                  </h1>
                  <p className="mt-2 text-sm leading-relaxed text-[var(--dim)]">
                    {doc.description}
                  </p>
                </div>
                <div className="shrink-0 pt-1">
                  <CopyForLLMButton
                    markdown={llmMarkdown}
                    rawHref={`/docs/${doc.slug}.md`}
                  />
                </div>
              </div>
            </header>

            <div className="pt-2">
              <DocMarkdown markdown={doc.markdown} />
            </div>

            <nav
              aria-label="Adjacent pages"
              className="mt-12 grid gap-3 border-t border-[var(--line)] pt-6 sm:grid-cols-2"
            >
              {prev ? (
                <Link
                  href={`/docs/${prev.slug}`}
                  className="group flex flex-col rounded-lg border border-[var(--line)] bg-[var(--panel)] p-4 transition-colors hover:border-[var(--accent)]"
                >
                  <span className="inline-flex items-center gap-1 text-[11px] text-[var(--dim)]">
                    <ArrowLeft className="h-3 w-3" aria-hidden="true" />
                    Previous
                  </span>
                  <span className="mt-1 text-sm font-semibold text-[var(--text-strong)] group-hover:text-[var(--accent)]">
                    {prev.title}
                  </span>
                </Link>
              ) : (
                <div />
              )}
              {next ? (
                <Link
                  href={`/docs/${next.slug}`}
                  className="group flex flex-col items-end rounded-lg border border-[var(--line)] bg-[var(--panel)] p-4 text-right transition-colors hover:border-[var(--accent)]"
                >
                  <span className="inline-flex items-center gap-1 text-[11px] text-[var(--dim)]">
                    Next
                    <ArrowRight className="h-3 w-3" aria-hidden="true" />
                  </span>
                  <span className="mt-1 text-sm font-semibold text-[var(--text-strong)] group-hover:text-[var(--accent)]">
                    {next.title}
                  </span>
                </Link>
              ) : (
                <div />
              )}
            </nav>
          </article>
        </main>
      </div>
    </div>
  );
}
