import { LegalPage, legalMetadata } from '@/views/Legal';
import { versionParams } from '@/lib/legal';

// The permalink of the German Impressum: its front matter's version. Always served, so that a
// draft is reachable by its direct URL while /de/impressum still redirects to English (web D27).
type Props = { params: Promise<{ version: string }> };

export const dynamicParams = false;
export const generateStaticParams = () => versionParams('impressum', 'de');

export async function generateMetadata({ params }: Props) {
  return legalMetadata('de', 'impressum', (await params).version);
}

export default async function Page({ params }: Props) {
  return <LegalPage locale="de" doc="impressum" version={(await params).version} />;
}
