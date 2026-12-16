import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';

export function generateMetadata() {
  return directionDocumentMetadata('en', 'impressum');
}

export default function Page() {
  return <DirectionDocument locale="en" doc="impressum" />;
}
