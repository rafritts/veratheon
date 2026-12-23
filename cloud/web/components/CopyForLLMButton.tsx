'use client';

import { useState } from 'react';
import { Check, Copy, FileText } from 'lucide-react';

export function CopyForLLMButton({
  markdown,
  rawHref,
}: {
  markdown: string;
  rawHref: string;
}) {
  const [copied, setCopied] = useState(false);

  async function onCopy() {
    try {
      await navigator.clipboard.writeText(markdown);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard blocked in non-secure context.
    }
  }

  return (
    <div className="inline-flex items-center overflow-hidden rounded-md border border-[var(--line)] bg-[var(--panel)]">
      <button
        type="button"
        onClick={onCopy}
        className="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium text-[var(--text)] transition-colors hover:bg-[var(--panel-2)] hover:text-[var(--text-strong)]"
      >
        {copied ? (
          <Check className="h-3.5 w-3.5 text-[var(--ok)]" />
        ) : (
          <Copy className="h-3.5 w-3.5 text-[var(--dim)]" />
        )}
        <span>{copied ? 'Copied Markdown' : 'Copy for LLMs'}</span>
      </button>
      <a
        href={rawHref}
        target="_blank"
        rel="noopener noreferrer"
        title="Open raw Markdown (.md)"
        className="inline-flex items-center gap-1 border-l border-[var(--line)] px-2.5 py-1.5 font-mono text-[11px] text-[var(--dim)] transition-colors hover:bg-[var(--panel-2)] hover:text-[var(--text)]"
      >
        <FileText className="h-3 w-3" />
        <span>.md</span>
      </a>
    </div>
  );
}
