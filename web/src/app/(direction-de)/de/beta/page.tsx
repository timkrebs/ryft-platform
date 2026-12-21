import { DirectionBeta, directionBetaMetadata } from '@/components/direction/Beta';
import { BETA_OPEN, TESTFLIGHT_URL } from '@/lib/site';
import '@/styles/direction-beta.css';
import '@/styles/direction-motion.css';

export const metadata = directionBetaMetadata('de', BETA_OPEN, TESTFLIGHT_URL);

export default function Page() {
  return <DirectionBeta locale="de" open={BETA_OPEN} testflightUrl={TESTFLIGHT_URL} />;
}
