import { LegalPage, legalMetadata } from '@/views/Legal';

export const generateMetadata = () => legalMetadata('de', 'impressum');

export default function Page() {
  return <LegalPage locale="de" doc="impressum" />;
}
