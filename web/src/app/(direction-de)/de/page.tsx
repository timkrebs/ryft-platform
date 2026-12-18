import { DirectionHome } from '@/components/direction/Home';
import { directionHomeMetadata, previewHomes } from '@/lib/direction-home';

export const metadata = directionHomeMetadata('de', previewHomes, true);

export default function Page() {
  return <DirectionHome locale="de" />;
}
