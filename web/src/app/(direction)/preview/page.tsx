import type { Metadata } from 'next';
import { brand } from '@/components/direction/copy';
import { Landing } from '@/components/direction/Landing';
import { DirectionFooter, DirectionNav } from '@/components/direction/Shell';
import { messages } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';
import '@/styles/direction-landing.css';
import '@/styles/direction-motion.css';

// The Direction landing page (web D33 steps 4–5), at /preview until the switch, when it becomes `/`. noindex by
// meta tag like /preview/parts, not in the sitemap or robots.txt, linked from no page outside /preview/. English
// only (web D27 keeps the home page English). The copy is the site's own with the name in capitals.
const t = messages('en');

export const metadata: Metadata = {
  ...pageMetadata({
    locale: 'en',
    path: '/preview',
    description: brand(t.site.description),
    noindex: true,
  }),
  // The name in capitals (web D33); the site's title template and social card still say "ryft" until the switch.
  title: { absolute: `RYFT — ${t.site.tagline}` },
  openGraph: undefined,
  twitter: undefined,
};

export default function Page() {
  return (
    <div className="dl-page">
      <div className="dl-glow" aria-hidden="true" />
      <DirectionNav home="/preview" how="#how" />
      <main id="main" className="dx-container dl-main">
        <Landing />
      </main>
      <DirectionFooter how="#how" />
    </div>
  );
}
