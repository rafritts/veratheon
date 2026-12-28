import { NextResponse, type NextRequest } from 'next/server';
import { docToLLMMarkdown, getDoc } from '@/lib/docs';

export async function GET(
  _req: NextRequest,
  context: { params: Promise<{ slug: string }> },
) {
  const { slug } = await context.params;
  const clean = slug.replace(/\.md$/i, '').trim().toLowerCase();
  const doc = getDoc(clean);
  if (!doc) {
    return new NextResponse('Not found\n', {
      status: 404,
      headers: { 'Content-Type': 'text/plain; charset=utf-8' },
    });
  }
  return new NextResponse(docToLLMMarkdown(doc), {
    status: 200,
    headers: {
      'Content-Type': 'text/markdown; charset=utf-8',
      'Cache-Control': 'public, max-age=300, s-maxage=3600',
      'X-Robots-Tag': 'noindex, follow',
      Link: `<https://veratheon.com/docs/${doc.slug}>; rel="canonical"`,
    },
  });
}
