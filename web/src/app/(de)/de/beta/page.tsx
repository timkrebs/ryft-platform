import { BetaPage, betaMetadata } from '@/views/Beta';

export const metadata = betaMetadata('de');

export default function Page() {
  return <BetaPage locale="de" />;
}
