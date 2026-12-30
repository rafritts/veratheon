import { createServerClient } from '@supabase/ssr';
import { NextResponse, type NextRequest } from 'next/server';

export async function proxy(request: NextRequest) {
  const host = request.headers.get('host')?.toLowerCase().split(':')[0];
  if (host === 'www.veratheon.com' || host === 'veratheon.vercel.app') {
    const target = new URL(request.url);
    target.protocol = 'https:';
    target.hostname = 'veratheon.com';
    target.port = '';
    return NextResponse.redirect(target, 308);
  }

  let response = NextResponse.next({ request });

  const hasAuthCookie = request.cookies.getAll().some((c) => c.name.startsWith('sb-'));
  const url = process.env.NEXT_PUBLIC_SUPABASE_URL;
  const anon = process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY;
  if (hasAuthCookie && url && anon) {
    const supabase = createServerClient(url, anon, {
      cookies: {
        getAll() {
          return request.cookies.getAll();
        },
        setAll(cookiesToSet) {
          for (const { name, value } of cookiesToSet) {
            request.cookies.set(name, value);
          }
          response = NextResponse.next({ request });
          for (const { name, value, options } of cookiesToSet) {
            response.cookies.set(name, value, options);
          }
        },
      },
    });
    await supabase.auth.getUser();
  }

  return response;
}

export const config = {
  matcher: [
    '/app/:path*',
    '/auth/:path*',
    '/link/:path*',
    '/api/account',
    '/api/mfa/:path*',
    '/api/device/approve',
    '/api/hosts/:path*',
    '/api/feedback',
  ],
};
