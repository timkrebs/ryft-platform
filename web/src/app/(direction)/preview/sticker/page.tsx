import type { Metadata } from 'next';
import { brand } from '@/components/direction/copy';
import { DirectionSticker, directionPageMetadata } from '@/components/direction/Pages';
import { messages } from '@/lib/i18n';
import '@/styles/direction-pages.css';

export const metadata: Metadata = {
  ...directionPageMetadata,
  title: { absolute: brand(`${messages('en').sticker.title} · ryft`) },
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
};

export default function Page() {
  return <DirectionSticker />;
}
