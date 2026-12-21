import { DirectionAbout } from '@/components/direction/About';
import { directionAboutMetadata } from '@/lib/direction-about';
import '@/styles/direction-about.css';

export const metadata = directionAboutMetadata('en');

export default function Page() {
  return <DirectionAbout locale="en" />;
}
