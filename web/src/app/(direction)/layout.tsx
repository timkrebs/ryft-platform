import type { ReactNode } from 'react';
import { SkipLink } from '@/components/direction/Shell';
import { rootMetadata } from '@/lib/metadata';
import tokens from '@/styles/tokens.json';
import '@/styles/direction-base.css';
import '@/styles/direction.css';

// The Direction design's own root layout (web D33, D36, D38): the English site at its final paths. System
// font stack, no font file; the Direction tokens and type file; one fixed light theme. English: `lang` is the
// locale of its pages. A page sets its own `noindex` (the app-link pages, /parts).
const LOCALE = 'en';

export const metadata = rootMetadata(LOCALE);
// The browser bar takes the page's ground, Cloud, from the generated tokens (no colour typed here).
export const viewport = { themeColor: tokens.direction.colors.cloud };

export default function DirectionLayout({ children }: { children: ReactNode }) {
  return (
    <html lang={LOCALE} className="direction">
      <body>
        {/* Every page gets the skip link; each page's <main> carries id="main". */}
        <SkipLink />
        {children}
      </body>
    </html>
  );
}
