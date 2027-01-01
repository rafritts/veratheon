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
  // Scope sign-out to this browser only so signing out on desktop doesn't kick off
  // your iPhone/other PWAs (password reset & MFA recovery use scope: 'others').
  await supabase.auth.signOut({ scope: 'local' });
  const accept = request.headers.get('accept') || '';
  if (accept.includes('application/json')) {
    return NextResponse.json({ ok: true }, { headers: NO_STORE });
  }
  const res = NextResponse.redirect(`${requestOrigin(request)}/`, { status: 303 });
  res.headers.set('Cache-Control', 'no-store, private');
  return res;
}
