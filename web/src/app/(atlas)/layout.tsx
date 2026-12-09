import type { ReactNode } from 'react';
import { rootMetadata } from '@/lib/metadata';
import '@/styles/atlas-palette.css';
import '@/views/atlas/landing.css';
import '@/styles/atlas-brand.css';
export const metadata = rootMetadata('en');
export const viewport = { themeColor: 'white' };
export default function AtlasLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body id="top">{children}</body>
    </html>
  );
}
