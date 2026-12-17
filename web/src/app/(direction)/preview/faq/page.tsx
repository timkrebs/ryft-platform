import type { Metadata } from 'next';
import { brand } from '@/components/direction/copy';
import { DirectionFaq, directionPageMetadata } from '@/components/direction/Pages';
import '@/styles/direction-pages.css';

export const metadata: Metadata = {
  ...directionPageMetadata,
  title: { absolute: brand('Frequently asked questions · ryft') },
  description: brand('Answers to common questions about ryft, your wearable and your daily scores.'),
  robots: { index: false, follow: false },
};

export default function Page() {
  return <DirectionFaq />;
}
