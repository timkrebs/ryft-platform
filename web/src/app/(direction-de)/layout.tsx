import type { ReactNode } from 'react';
import { SkipLink } from '@/components/direction/Shell';
import { rootMetadata } from '@/lib/metadata';
import tokens from '@/styles/tokens.json';
import '@/styles/tokens.css';
import '@/styles/direction-type.css';
import '@/styles/visually-hidden.css';
import '@/styles/direction.css';

const LOCALE = 'de';

export const metadata = rootMetadata(LOCALE);
export const viewport = { themeColor: tokens.direction.colors.cloud };

export default function DirectionGermanLayout({ children }: { children: ReactNode }) {
  return (
    <html lang={LOCALE} className="direction">
      <body>
        <SkipLink locale={LOCALE} />
        {children}
      </body>
    </html>
  );
}
