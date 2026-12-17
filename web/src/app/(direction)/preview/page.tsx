import { DirectionHome } from '@/components/direction/Home';
import { directionHomeMetadata, previewHomes } from '@/lib/direction-home';

export const metadata = directionHomeMetadata('en', previewHomes, true);

export default function Page() {
  return <DirectionHome locale="en" />;
}
