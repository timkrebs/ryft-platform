import type { ReactNode } from 'react';
import { satoshi } from '@/lib/fonts';
import type { Locale } from '@/lib/i18n';
import '@/styles/tokens.css';
import '@/styles/nocturne.css';
import '@/styles/globals.css';
import '@/styles/atlas-palette.css';
import '@/styles/atlas-brand.css';
import '@/styles/public-motion.css';
import '@/styles/portal.css';

export function RootDocument({ locale, children }: { locale: Locale; children: ReactNode }) {
  return (
    <html lang={locale} className={'portal ' + satoshi.variable}>
      <head>
        <meta name="theme-color" content="white" />
      </head>
      <body>{children}</body>
    </html>
  );
}
