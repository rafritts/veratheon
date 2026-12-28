'use client';

import { useEffect, useState } from 'react';
import Link from 'next/link';
import { ArrowRight } from 'lucide-react';
import { createClient } from '@/lib/supabase/client';

export function HomePrimaryCta() {
  const [signedIn, setSignedIn] = useState(false);

  useEffect(() => {
    if (typeof document === 'undefined' || !document.cookie.includes('sb-')) {
      return;
    }
    let cancelled = false;
    try {
      const supabase = createClient();
      supabase.auth
        .getSession()
        .then(({ data }) => {
          if (!cancelled && data.session?.user) {
            setSignedIn(true);
          }
        })
        .catch(() => {});
    } catch {}
    return () => {
      cancelled = true;
    };
  }, []);

  return (
    <Link
      href={signedIn ? '/app' : '/auth'}
      className="inline-flex items-center gap-2 rounded-md bg-[var(--accent)] px-4 py-2.5 text-sm font-semibold text-[var(--accent-ink)] hover:bg-[var(--accent-hover)]"
    >
      <span>{signedIn ? 'Open Machines Dashboard' : 'Sign in to Control Plane'}</span>
      <ArrowRight className="h-4 w-4" aria-hidden="true" />
    </Link>
  );
}
