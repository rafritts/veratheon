import { ImageResponse } from 'next/og';

export const OG_SIZE = { width: 1200, height: 630 };

export function renderOgCard({
  eyebrow,
  title,
  description,
  footerLeft,
  footerRight,
}: {
  eyebrow: string;
  title: string;
  description: string;
  footerLeft: string;
  footerRight: string;
}) {
  return new ImageResponse(
    (
      <div
        style={{
          width: '100%',
          height: '100%',
          display: 'flex',
          flexDirection: 'column',
          justifyContent: 'space-between',
          backgroundColor: '#101010',
          color: '#ece9e2',
          padding: '56px 64px',
          fontFamily: 'sans-serif',
          position: 'relative',
        }}
      >
        {/* Top 5-stripe brand accent bar */}
        <div
          style={{
            position: 'absolute',
            top: 0,
            left: 0,
            right: 0,
            height: '8px',
            display: 'flex',
          }}
        >
          <div style={{ flex: 1, backgroundColor: '#FFF8DC' }} />
          <div style={{ flex: 1, backgroundColor: '#E31C23' }} />
          <div style={{ flex: 1, backgroundColor: '#007A33' }} />
          <div style={{ flex: 1, backgroundColor: '#005EB8' }} />
          <div style={{ flex: 1, backgroundColor: '#2A3439' }} />
        </div>

        {/* Header: Flag mark + Brand + Domain */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
          }}
        >
          <div style={{ display: 'flex', alignItems: 'center', gap: '16px' }}>
            <svg
              width="48"
              height="32"
              viewBox="0 0 600 400"
              style={{ borderRadius: '4px', border: '2px solid #2a2a2a' }}
            >
              <polygon points="0,0 145.99,0 16.03,400 0,400" fill="#FFF8DC" />
              <polygon points="145.99,0 291.99,0 162.02,400 16.03,400" fill="#E31C23" />
              <polygon points="291.99,0 437.98,0 308.01,400 162.02,400" fill="#007A33" />
              <polygon points="437.98,0 583.97,0 454.01,400 308.01,400" fill="#005EB8" />
              <polygon points="583.97,0 600,0 600,400 454.01,400" fill="#2A3439" />
            </svg>
            <span
              style={{
                fontSize: '30px',
                fontWeight: 700,
                color: '#fff8dc',
                letterSpacing: '-0.02em',
              }}
            >
              Veratheon
            </span>
          </div>

          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: '10px',
              padding: '8px 18px',
              borderRadius: '999px',
              border: '1px solid #2a2a2a',
              backgroundColor: '#141414',
              fontSize: '20px',
              color: '#9a9d9f',
            }}
          >
            <div
              style={{
                width: '10px',
                height: '10px',
                borderRadius: '999px',
                backgroundColor: '#4ec97b',
              }}
            />
            <span>{eyebrow}</span>
          </div>
        </div>

        {/* Center copy */}
        <div
          style={{
            display: 'flex',
            flexDirection: 'column',
            gap: '22px',
            maxWidth: '1020px',
          }}
        >
          <div
            style={{
              fontSize: '60px',
              fontWeight: 700,
              lineHeight: 1.12,
              letterSpacing: '-0.03em',
              color: '#fff8dc',
            }}
          >
            {title}
          </div>
          <div
            style={{
              fontSize: '27px',
              lineHeight: 1.45,
              color: '#9a9d9f',
            }}
          >
            {description}
          </div>
        </div>

        {/* Footer bar */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            borderTop: '1px solid #2a2a2a',
            paddingTop: '24px',
          }}
        >
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              padding: '10px 18px',
              borderRadius: '8px',
              border: '1px solid #2a2a2a',
              backgroundColor: '#141414',
              fontSize: '20px',
              color: '#ece9e2',
              fontFamily: 'monospace',
            }}
          >
            {footerLeft}
          </div>
          <div
            style={{
              fontSize: '22px',
              color: '#6b6e70',
              fontWeight: 600,
            }}
          >
            {footerRight}
          </div>
        </div>
      </div>
    ),
    {
      ...OG_SIZE,
    },
  );
}
