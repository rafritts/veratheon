import { NextResponse } from 'next/server';
import { APP_BUILD } from '@/lib/build';

export const dynamic = 'force-dynamic';

export function GET() {
  return NextResponse.json(
    { ok: true, build: APP_BUILD },
    {
      status: 200,
      headers: {
        'Cache-Control': 'no-store',
      },
    },
  );
}
