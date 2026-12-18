import { DirectionHome } from '@/components/direction/Home';
import { directionHomeMetadata } from '@/lib/direction-home';

export const metadata = directionHomeMetadata('de');

export default function Page() {
  return <DirectionHome locale="de" />;
}
