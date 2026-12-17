import type { Metadata } from 'next';
import { DirectionNotFound, directionPageMetadata } from '@/components/direction/Pages';
import { messages } from '@/lib/i18n';
import '@/styles/direction-pages.css';

export const metadata: Metadata = {
  ...directionPageMetadata,
  title: { absolute: `${messages('en').notFound.title} · RYFT` },
  robots: { index: false, follow: true },
};

export default function Page() {
  return <DirectionNotFound />;
}
