import type { Metadata } from 'next';
import { messages } from '@/lib/i18n';
import { StickerPage } from '@/views/Sticker';

export const metadata: Metadata = {
  title: messages('en').sticker.title,
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
};

export default function Page() {
  return <StickerPage />;
}
