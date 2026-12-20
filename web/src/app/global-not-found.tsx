import type { Metadata } from 'next';
import { brand } from '@/components/direction/copy';
import { DirectionNotFound } from '@/components/direction/Pages';
import { SkipLink } from '@/components/direction/Shell';
import { messages } from '@/lib/i18n';
import { rootMetadata } from '@/lib/metadata';
import '@/styles/direction-base.css';
import '@/styles/direction.css';
import '@/styles/direction-pages.css';

// out/404.html, for every unknown URL (Firebase Hosting serves it on a 404, web D19). The Direction
// design's own document, like the (direction) layout (web D38).
export const metadata: Metadata = {
  ...rootMetadata('en'),
  title: { absolute: brand(`${messages('en').notFound.title} · ryft`) },
  robots: { index: false, follow: true },
};

export default function GlobalNotFound() {
  return (
    <html lang="en" className="direction">
      <body>
        <SkipLink />
        <DirectionNotFound />
      </body>
    </html>
  );
}
