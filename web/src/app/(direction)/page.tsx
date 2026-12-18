import { DirectionHome } from '@/components/direction/Home';
import { directionHomeMetadata } from '@/lib/direction-home';

export const metadata = directionHomeMetadata('en');

export default function Page() {
  return <DirectionHome locale="en" />;
}
