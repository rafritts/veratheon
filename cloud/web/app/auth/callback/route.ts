import { NextResponse, type NextRequest } from 'next/server';
import { createClient } from '@/lib/supabase/server';
import { requestOrigin } from '@/lib/origin';
import { sanitizeNextPath } from '@/lib/validate';

export async function GET(request: NextRequest) {
  const { searchParams } = request.nextUrl;
  const code = searchParams.get('code');
  const next = searchParams.get('next');
  const oauthErr = searchParams.get('error_description') || searchParams.get('error');
  const safeNext = sanitizeNextPath(next);
  const baseOrigin = requestOrigin(request);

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
