import { PageShell } from '@/components/chrome';
import { ResourceGuide } from '@/components/ResourceGuide';
import { FaqItems } from '@/components/FaqItems';
import { pageMetadata } from '@/lib/metadata';

const title = 'Frequently asked questions';
export const metadata = pageMetadata({
  locale: 'en',
  path: '/faq',
  title,
  description: 'Answers to common questions about Ryft, your wearable and your daily scores.',
});
export default function Page() {
  return (
    <PageShell locale="en" path="/faq">
      <ResourceGuide locale="en" kind="faq" header={<h1>{title}</h1>}>
        <div className="question-list">
          <FaqItems />
        </div>
        <a className="contact-link" href="/support">
          Visit support <span aria-hidden="true">↗</span>
        </a>
      </ResourceGuide>
    </PageShell>
  );
}
