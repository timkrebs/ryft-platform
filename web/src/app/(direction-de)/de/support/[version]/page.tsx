import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';
import { versionParams } from '@/lib/legal';

type Props = { params: Promise<{ version: string }> };

export const dynamicParams = false;
export const generateStaticParams = () => versionParams('support', 'de');

export async function generateMetadata({ params }: Props) {
  return directionDocumentMetadata('de', 'support', (await params).version);
}

export default async function Page({ params }: Props) {
  return <DirectionDocument locale="de" doc="support" version={(await params).version} />;
}
