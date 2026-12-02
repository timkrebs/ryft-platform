import { LegalPage, legalMetadata } from '@/views/Legal';
import { versionParams } from '@/lib/legal';

type Props = { params: Promise<{ version: string }> };

export const dynamicParams = false;
export const generateStaticParams = () => versionParams('privacy', 'de');

export async function generateMetadata({ params }: Props) {
  return legalMetadata('de', 'privacy', (await params).version);
}

export default async function Page({ params }: Props) {
  return <LegalPage locale="de" doc="privacy" version={(await params).version} />;
}
