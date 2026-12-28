import { permanentRedirect } from 'next/navigation';
import { DOCS } from '@/lib/docs';

export default function DocsIndexPage() {
  permanentRedirect(`/docs/${DOCS[0].slug}`);
}
