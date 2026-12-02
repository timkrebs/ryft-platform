import { LegalPage, legalMetadata } from '@/views/Legal';

export const generateMetadata = () => legalMetadata('de', 'privacy');

export default function Page() {
  return <LegalPage locale="de" doc="privacy" />;
}
