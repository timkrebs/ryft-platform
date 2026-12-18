import { brand } from '@/components/direction/copy';
import { directionMetadata } from '@/components/direction/metadata';
import { DirectionFaq } from '@/components/direction/Pages';
import '@/styles/direction-pages.css';

export const metadata = directionMetadata({
  locale: 'en',
  path: '/faq',
  title: brand('Frequently asked questions · ryft'),
  description: 'Answers to common questions about ryft, your wearable and your daily scores.',
});

export default function Page() {
  return <DirectionFaq />;
}
