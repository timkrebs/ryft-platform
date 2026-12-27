import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';

export function generateMetadata() {
  return directionDocumentMetadata('en', 'website-privacy');
}

export default function Page() {
  return <DirectionDocument locale="en" doc="website-privacy" />;
}
