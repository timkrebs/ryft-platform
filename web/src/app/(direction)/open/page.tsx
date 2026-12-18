import type { Metadata } from 'next';
import { brand } from '@/components/direction/copy';
import { DirectionOpen, directionPageMetadata } from '@/components/direction/Pages';
import { messages } from '@/lib/i18n';
import { BETA_OPEN, TESTFLIGHT_URL } from '@/lib/site';
import '@/styles/direction-pages.css';

export const metadata: Metadata = {
  ...directionPageMetadata,
  title: { absolute: brand(`${messages('en').open.title} · ryft`) },
  robots: { index: false, follow: false },
  referrer: 'no-referrer',
};

export default function Page() {
  return <DirectionOpen open={BETA_OPEN} testflightUrl={TESTFLIGHT_URL} />;
}
