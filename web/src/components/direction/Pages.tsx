import type { Metadata } from 'next';
import type { ReactNode } from 'react';
import { messages } from '@/lib/i18n';
import { BETA_OPEN, SITE_NAME } from '@/lib/site';
import { brand } from './copy';
import { Icon, type IconName } from './Icon';
import { Button, Card, IconTile, OnThisPage, PageHeader } from './Parts';
import { DirectionFooter, DirectionNav } from './Shell';

const en = messages('en');
export const directionPageMetadata = {
  applicationName: brand(SITE_NAME),
  description: 'RYFT is an iPhone fitness app for training, sleep and recovery with Apple Health.',
} satisfies Metadata;

const faqTitle = brand('Frequently asked questions');
const topics = new Map([
  ['Getting started', 'getting-started'],
  ['Scores and signals', 'scores-and-signals'],
  ['Privacy and data', 'privacy-and-data'],
]);

function PreviewPage({
  className,
  children,
  alternate,
}: {
  className: string;
  alternate?: string;
  children: ReactNode;
}) {
  return (
    <div className={`dp-page ${className}`}>
      <DirectionNav home="/" publicPage={className === 'dp-message'} alternate={alternate} />
      <main id="main" className="dx-container" tabIndex={-1}>
        {children}
      </main>
      <DirectionFooter publicPage={className === 'dp-message'} />
    </div>
  );
}

export function DirectionFaq() {
  const groups = Map.groupBy(en.home.faq.items, (item) => item.topic);
  const orderedTopics = [...new Set([...topics.keys(), ...groups.keys()])].filter((topic) =>
    groups.has(topic),
  );
  const sections = orderedTopics.map((topic, index) => ({
    topic,
    id: topics.get(topic) ?? `faq-topic-${index + 1}`,
    items: groups.get(topic)!,
  }));

  return (
    <PreviewPage className="dp-faq">
      <PageHeader pill={en.direction.help} title={faqTitle} />
      <div className="dp-faq-grid">
        <OnThisPage
          label={en.direction.onThisPage}
          items={sections.map(({ id, topic }, index) => ({
            href: `#${id}`,
            label: brand(topic),
            current: index === 0,
          }))}
        />
        <div>
          <div className="dp-faq-topics">
            {sections.map(({ id, topic, items }, sectionIndex) => (
              <section key={topic} className="dp-faq-section" aria-labelledby={id}>
                <h2 id={id} className="dp-faq-topic dp-rise" tabIndex={-1}>
                  {brand(topic)}
                </h2>
                {items.map(({ q, a, access, link }, index) => (
                  <details key={q} className="dp-faq-item dp-rise" open={sectionIndex === 0 && index === 0}>
                    <summary>
                      {brand(q)}
                      <span className="dp-faq-mark" aria-hidden="true" />
                    </summary>
                    <div className="dp-faq-answer">
                      <p>{brand(a)}</p>
                      {access && <p>{BETA_OPEN ? access.open : access.before}</p>}
                      {link && (
                        <a className="dp-link" href={link.href}>
                          {brand(link.label)}
                        </a>
                      )}
                    </div>
                  </details>
                ))}
              </section>
            ))}
          </div>
          <a className="dp-link dp-faq-support" href="/support">
            Visit support <Icon name="right" />
          </a>
        </div>
      </div>
    </PreviewPage>
  );
}

function MessageCard({
  alternate,
  icon,
  title,
  children,
  actions,
}: {
  alternate?: string;
  icon: IconName;
  title: string;
  children: ReactNode;
  actions: ReactNode;
}) {
  return (
    <PreviewPage className="dp-message" alternate={alternate}>
      <Card className="dp-message-card">
        <IconTile name={icon} />
        <h1>{title}</h1>
        {children}
        <div className="dp-actions">{actions}</div>
      </Card>
    </PreviewPage>
  );
}

export function DirectionOpen({ open, testflightUrl }: { open: boolean; testflightUrl: string | null }) {
  const copy = en.open;
  const testflight = open && testflightUrl;
  return (
    <MessageCard
      alternate="https://www.ryftlab.de/de/open"
      icon="link"
      title={brand(copy.title)}
      actions={
        <>
          {testflight && <Button href={testflight}>{copy.testflight}</Button>}
          <Button href="/" variant={testflight ? 'secondary' : 'primary'}>
            {brand(copy.about)}
          </Button>
        </>
      }
    >
      <p>{brand(copy.body)}</p>
      <p>{brand(copy.beta)}</p>
    </MessageCard>
  );
}

export function DirectionSticker() {
  const de = messages('de').sticker;
  return (
    <MessageCard
      alternate="https://www.ryftlab.de/de/sticker"
      icon="drop"
      title={brand(en.sticker.title)}
      actions={<Button href="/">{brand(en.open.about)}</Button>}
    >
      <p>{brand(en.sticker.body)}</p>
      <section lang="de" aria-labelledby="sticker-de">
        <h2 id="sticker-de">{brand(de.title)}</h2>
        <p>{brand(de.body)}</p>
      </section>
    </MessageCard>
  );
}

export function DirectionNotFound() {
  const copy = en.notFound;
  return (
    <MessageCard
      icon="search"
      title={copy.title}
      actions={
        <>
          <Button href="/">{copy.home}</Button>
          <Button href="/support" variant="secondary">
            {copy.support}
          </Button>
        </>
      }
    >
      <p>{copy.body}</p>
    </MessageCard>
  );
}
