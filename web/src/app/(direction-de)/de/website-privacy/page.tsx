import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';

// The alias shows the German file. It is exported either way, but Hosting serves it only once that file
// is published; until then /de/website-privacy is a 301 to English (web D27, D38).
export function generateMetadata() {
  return directionDocumentMetadata('de', 'website-privacy');
}

export default function Page() {
  return <DirectionDocument locale="de" doc="website-privacy" />;
}
