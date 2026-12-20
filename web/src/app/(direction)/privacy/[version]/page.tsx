import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';
import { versionParams } from '@/lib/legal';

type Props = { params: Promise<{ version: string }> };

export const dynamicParams = false;
export const generateStaticParams = () => versionParams('privacy');

export async function generateMetadata({ params }: Props) {
  return directionDocumentMetadata('en', 'privacy', (await params).version);
}

export default async function Page({ params }: Props) {
  return <DirectionDocument locale="en" doc="privacy" version={(await params).version} />;
}
