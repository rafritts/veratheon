import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';

export async function GET(request: NextRequest) {
  const { searchParams, origin } = request.nextUrl;
  const code = searchParams.get('code');
  const next = searchParams.get('next');
  const oauthErr = searchParams.get('error_description') || searchParams.get('error');
  const safeNext = next && next.startsWith('/') && !next.startsWith('//') ? next : '/app';

  const fwdHost = request.headers.get('x-forwarded-host');
  const baseOrigin =
    process.env.NODE_ENV === 'production' && fwdHost ? `https://${fwdHost}` : origin;

  if (oauthErr) {
    return NextResponse.redirect(`${baseOrigin}/auth?error=${encodeURIComponent(oauthErr)}`);
  }

  if (code) {
    const supabase = await createClient();
    const { error } = await supabase.auth.exchangeCodeForSession(code);
    if (error) {
      return NextResponse.redirect(`${baseOrigin}/auth?error=${encodeURIComponent(error.message)}`);
    }
  }

  return NextResponse.redirect(`${baseOrigin}${safeNext}`);
}
