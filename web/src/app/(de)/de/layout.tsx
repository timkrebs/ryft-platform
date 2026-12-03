import type { ReactNode } from 'react';
import { RootDocument } from '@/components/RootDocument';
import { rootMetadata } from '@/lib/metadata';

export const metadata = rootMetadata('de');

export default function GermanLayout({ children }: { children: ReactNode }) {
  return <RootDocument locale="de">{children}</RootDocument>;
}
