import Link from 'next/link';
import type { ReactNode } from 'react';
import { CopyButton } from './CopyButton';

function slugifyHeading(text: string): string {
  return text
    .toLowerCase()
    .replace(/[`*_~]/g, '')
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '');
}

function renderInline(text: string): ReactNode[] {
  const out: ReactNode[] = [];
  const tokenRe = /(`[^`]+`|\[[^\]]+\]\([^)]+\)|\*\*[^*]+\*\*|\*[^*]+\*)/g;
  let last = 0;
  let idx = 0;
  for (const m of text.matchAll(tokenRe)) {
    const start = m.index ?? 0;
    if (start > last) {
      out.push(text.slice(last, start));
    }
    const tok = m[0];
    if (tok.startsWith('`') && tok.endsWith('`')) {
      out.push(
        <code
          key={`c-${idx++}`}
          className="rounded border border-[var(--line)] bg-[var(--panel-2)] px-1.5 py-0.5 font-mono text-[0.84em] text-[var(--text-strong)]"
        >
          {tok.slice(1, -1)}
        </code>,
      );
    } else if (tok.startsWith('**') && tok.endsWith('**')) {
      out.push(
        <strong key={`b-${idx++}`} className="font-semibold text-[var(--text-strong)]">
          {renderInline(tok.slice(2, -2))}
        </strong>,
      );
    } else if (tok.startsWith('*') && tok.endsWith('*')) {
      out.push(
        <em key={`i-${idx++}`} className="italic text-[var(--text)]">
          {renderInline(tok.slice(1, -1))}
        </em>,
      );
    } else if (tok.startsWith('[')) {
      const lm = /^\[([^\]]+)\]\(([^)]+)\)$/.exec(tok);
      if (lm) {
        const [, label, href] = lm;
        if (href.startsWith('/') && !href.startsWith('//') && !href.includes('\\')) {
          out.push(
            <Link
              key={`l-${idx++}`}
              href={href}
              className="font-medium text-[var(--accent)] underline decoration-[var(--line)] underline-offset-4 hover:decoration-[var(--accent)]"
            >
              {renderInline(label)}
            </Link>,
          );
        } else if (/^https?:\/\//i.test(href)) {
          out.push(
            <a
              key={`a-${idx++}`}
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              className="font-medium text-[var(--accent)] underline decoration-[var(--line)] underline-offset-4 hover:decoration-[var(--accent)]"
            >
              {renderInline(label)}
            </a>,
          );
        } else {
          out.push(label);
        }
      } else {
        out.push(tok);
      }
    }
    last = start + tok.length;
  }
  if (last < text.length) {
    out.push(text.slice(last));
  }
  return out;
}

function splitTableRow(line: string): string[] {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  const cells: string[] = [];
  let cur = '';
  for (let i = 0; i < trimmed.length; i++) {
    if (trimmed[i] === '\\' && trimmed[i + 1] === '|') {
      cur += '|';
      i++;
      continue;
    }
    if (trimmed[i] === '|') {
      cells.push(cur.trim());
      cur = '';
    } else {
      cur += trimmed[i];
    }
  }
  cells.push(cur.trim());
  return cells;
}

export function DocMarkdown({ markdown }: { markdown: string }) {
  const lines = markdown.replace(/\r\n/g, '\n').split('\n');
  const blocks: ReactNode[] = [];
  let i = 0;
  let key = 0;

  // Skip leading H1 because the page header renders the canonical title + Copy for LLMs bar.
  while (i < lines.length && lines[i].trim() === '') i++;
  if (i < lines.length && lines[i].startsWith('# ')) {
    i++;
  }

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code block
    if (trimmed.startsWith('```')) {
      const lang = trimmed.slice(3).trim();
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith('```')) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      const code = codeLines.join('\n');
      blocks.push(
        <div
          key={`code-${key++}`}
          className="my-4 overflow-hidden rounded-lg border border-[var(--line)] bg-[var(--panel)]"
        >
          <div className="flex items-center justify-between border-b border-[var(--line)] bg-[var(--panel-2)] px-3 py-1.5">
            <span className="font-mono text-[11px] uppercase tracking-wider text-[var(--dim)]">
              {lang || 'text'}
            </span>
            <CopyButton text={code} />
          </div>
          <pre className="overflow-x-auto bg-[var(--bg)] px-4 py-3 font-mono text-[13px] leading-relaxed text-[var(--text-strong)]">
            <code>{code}</code>
          </pre>
        </div>,
      );
      continue;
    }

    // Headings
    if (trimmed.startsWith('## ')) {
      const text = trimmed.slice(3).trim();
      const id = slugifyHeading(text);
      blocks.push(
        <h2
          key={`h2-${key++}`}
          id={id}
          className="mt-9 mb-3 scroll-mt-20 border-b border-[var(--line)] pb-2 text-lg font-semibold tracking-tight text-[var(--text-strong)]"
        >
          <a href={`#${id}`} className="hover:text-[var(--accent)]">
            {renderInline(text)}
          </a>
        </h2>,
      );
      i++;
      continue;
    }
    if (trimmed.startsWith('### ')) {
      const text = trimmed.slice(4).trim();
      const id = slugifyHeading(text);
      blocks.push(
        <h3
          key={`h3-${key++}`}
          id={id}
          className="mt-6 mb-2 scroll-mt-20 text-[15px] font-semibold text-[var(--text-strong)]"
        >
          {renderInline(text)}
        </h3>,
      );
      i++;
      continue;
    }

    if (trimmed.startsWith('#### ')) {
      const text = trimmed.slice(5).trim();
      const id = slugifyHeading(text);
      blocks.push(
        <h4
          key={`h4-${key++}`}
          id={id}
          className="mt-5 mb-1.5 scroll-mt-20 text-sm font-semibold text-[var(--text-strong)]"
        >
          {renderInline(text)}
        </h4>,
      );
      i++;
      continue;
    }
    if (trimmed.startsWith('> ')) {
      const quoteLines: string[] = [];
      while (i < lines.length && lines[i].trim().startsWith('> ')) {
        quoteLines.push(lines[i].trim().slice(2));
        i++;
      }
      blocks.push(
        <blockquote
          key={`q-${key++}`}
          className="my-4 rounded-r-lg border-l-2 border-[var(--accent)] bg-[var(--panel)] px-4 py-3 text-sm leading-relaxed text-[var(--text)]"
        >
          {renderInline(quoteLines.join(' '))}
        </blockquote>,
      );
      continue;
    }

    // Markdown table
    if (
      trimmed.startsWith('|') &&
      i + 1 < lines.length &&
      /^\|[\s:|-]+\|$/.test(lines[i + 1].trim())
    ) {
      const headers = splitTableRow(trimmed);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim().startsWith('|')) {
        rows.push(splitTableRow(lines[i]));
        i++;
      }
      blocks.push(
        <div
          key={`tbl-${key++}`}
          className="my-4 overflow-x-auto rounded-lg border border-[var(--line)] bg-[var(--panel)]"
        >
          <table className="w-full border-collapse text-left text-xs sm:text-[13px]">
            <thead>
              <tr className="border-b border-[var(--line)] bg-[var(--panel-2)]">
                {headers.map((h, hi) => (
                  <th
                    key={hi}
                    className="px-3.5 py-2.5 font-semibold text-[var(--text-strong)]"
                  >
                    {renderInline(h)}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--line)]">
              {rows.map((r, ri) => (
                <tr key={ri}>
                  {r.map((cell, ci) => (
                    <td
                      key={ci}
                      className="px-3.5 py-2.5 align-top leading-relaxed text-[var(--text)]"
                    >
                      {renderInline(cell)}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }

    // Unordered list
    if (/^[-*]\s+/.test(trimmed)) {
      const items: string[] = [];
      while (i < lines.length && /^[-*]\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^[-*]\s+/, ''));
        i++;
      }
      blocks.push(
        <ul
          key={`ul-${key++}`}
          className="my-3.5 list-disc space-y-1.5 pl-5 text-sm leading-relaxed text-[var(--text)]"
        >
          {items.map((it, ii) => (
            <li key={ii}>{renderInline(it)}</li>
          ))}
        </ul>,
      );
      continue;
    }

    // Ordered list
    if (/^\d+\.\s+/.test(trimmed)) {
      const items: string[] = [];
      while (i < lines.length && /^\d+\.\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^\d+\.\s+/, ''));
        i++;
      }
      blocks.push(
        <ol
          key={`ol-${key++}`}
          className="my-3.5 list-decimal space-y-1.5 pl-5 text-sm leading-relaxed text-[var(--text)]"
        >
          {items.map((it, ii) => (
            <li key={ii}>{renderInline(it)}</li>
          ))}
        </ol>,
      );
      continue;
    }

    // Paragraph
    const para: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      (para.length === 0 ||
        (!lines[i].trim().startsWith('#') &&
          !lines[i].trim().startsWith('```') &&
          !lines[i].trim().startsWith('> ') &&
          !lines[i].trim().startsWith('|') &&
          !/^[-*]\s+/.test(lines[i].trim()) &&
          !/^\d+\.\s+/.test(lines[i].trim())))
    ) {
      para.push(lines[i].trim());
      i++;
    }
    blocks.push(
      <p key={`p-${key++}`} className="my-3.5 text-sm leading-relaxed text-[var(--text)]">
        {renderInline(para.join(' '))}
      </p>,
    );
  }

  return <div>{blocks}</div>;
}
