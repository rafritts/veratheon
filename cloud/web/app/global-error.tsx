'use client';

import { useEffect } from 'react';

export default function GlobalError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  useEffect(() => {
    console.error('[veratheon/global-error]', error.digest || error.message);
  }, [error]);

  return (
    <html lang="en" data-theme="dark">
      <body
        style={{
          margin: 0,
          minHeight: '100dvh',
          display: 'grid',
          placeItems: 'center',
          padding: '24px',
          background: '#101010',
          color: '#ece9e2',
          fontFamily: '-apple-system, BlinkMacSystemFont, "Segoe UI", system-ui, sans-serif',
        }}
      >
        <main
          style={{
            width: '100%',
            maxWidth: '440px',
            borderRadius: '12px',
            border: '1px solid #2a2a2a',
            background: '#141414',
            padding: '28px',
          }}
        >
          <p style={{ margin: 0, fontSize: '11px', letterSpacing: '0.08em', textTransform: 'uppercase', color: '#8c8880' }}>
            Veratheon
          </p>
          <h1 style={{ margin: '10px 0 8px', fontSize: '20px', fontWeight: 600, color: '#f5f2ec' }}>
            Something went wrong
          </h1>
          <p style={{ margin: 0, fontSize: '13.5px', lineHeight: 1.55, color: '#a7a39b' }}>
            An unexpected error occurred while loading the application. Your self-hosted machines and tmux sessions are unaffected.
          </p>
          {error.digest && (
            <p style={{ margin: '12px 0 0', fontSize: '11px', fontFamily: 'ui-monospace, monospace', color: '#8c8880' }}>
              Reference: {error.digest}
            </p>
          )}
          <div style={{ marginTop: '20px', display: 'flex', gap: '10px' }}>
            <button
              type="button"
              onClick={() => reset()}
              style={{
                padding: '8px 14px',
                borderRadius: '6px',
                border: '1px solid #4d93d9',
                background: '#4d93d9',
                color: '#101010',
                fontSize: '13px',
                fontWeight: 600,
                cursor: 'pointer',
              }}
            >
              Reload
            </button>
            <a
              href="/"
              style={{
                padding: '8px 14px',
                borderRadius: '6px',
                border: '1px solid #2a2a2a',
                background: '#1b1b1b',
                color: '#ece9e2',
                fontSize: '13px',
                fontWeight: 500,
                textDecoration: 'none',
              }}
            >
              Home
            </a>
          </div>
        </main>
      </body>
    </html>
  );
}
