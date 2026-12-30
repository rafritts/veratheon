import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { requestOrigin } from '@/lib/origin';
import { isSameOriginRequest } from '@/lib/validate';

const NO_STORE = { 'Cache-Control': 'no-store, private' };

export async function POST(request: NextRequest) {
  if (!isSameOriginRequest(request)) {
    return NextResponse.json({ error: 'Cross-origin request refused' }, { status: 403, headers: NO_STORE });
  }
  const supabase = await createClient();
  await supabase.auth.signOut();
  const res = NextResponse.redirect(`${requestOrigin(request)}/`, { status: 303 });
  res.headers.set('Cache-Control', 'no-store, private');
  return res;
}
