import { directionMetadata } from '@/components/direction/metadata';
import { DirectionFaq } from '@/components/direction/Pages';
import '@/styles/direction-pages.css';

export const metadata = directionMetadata({
  locale: 'en',
  path: '/faq',
  title: 'RYFT FAQ — Apple Health compatibility and daily scores',
  description:
    'Which watch or ring works with RYFT? Find out what data you need for recovery and strain, how long calibration takes and where your data is stored.',
});

export default function Page() {
  return <DirectionFaq />;
}
