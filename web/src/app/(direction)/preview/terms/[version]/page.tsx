import { DirectionDocument, directionDocumentMetadata } from '@/components/direction/Documents';
import { versionParams } from '@/lib/legal';

type Props = { params: Promise<{ version: string }> };

export const dynamicParams = false;
export const generateStaticParams = () => versionParams('terms');

export async function generateMetadata({ params }: Props) {
  return directionDocumentMetadata('en', 'terms', (await params).version);
}

export default async function Page({ params }: Props) {
  return <DirectionDocument locale="en" doc="terms" version={(await params).version} />;
}
