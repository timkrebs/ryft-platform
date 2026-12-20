import { DirectionBeta, directionBetaMetadata } from '@/components/direction/Beta';
import { BETA_OPEN, TESTFLIGHT_URL } from '@/lib/site';
import '@/styles/direction-beta.css';
import '@/styles/direction-motion.css';

export const metadata = directionBetaMetadata('en', BETA_OPEN, TESTFLIGHT_URL);

export default function Page() {
  return <DirectionBeta locale="en" open={BETA_OPEN} testflightUrl={TESTFLIGHT_URL} />;
}
