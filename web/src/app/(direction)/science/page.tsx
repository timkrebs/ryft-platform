import { DirectionScience, directionScienceMetadata } from '@/components/direction/Science';
import '@/styles/direction-science.css';
import '@/styles/direction-motion.css';

export const generateMetadata = directionScienceMetadata;

export default function Page() {
  return <DirectionScience />;
}
