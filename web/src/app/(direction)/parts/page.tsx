import type { Metadata } from 'next';
import type { ReactNode } from 'react';
import { ICON_NAMES, Icon } from '@/components/direction/Icon';
import {
  Button,
  Card,
  CardText,
  CardTitle,
  IconTile,
  OnThisPage,
  PageHeader,
  Pill,
  TableCard,
  type TocItem,
} from '@/components/direction/Parts';
import { DirectionFooter, DirectionNav } from '@/components/direction/Shell';
import { Wordmark } from '@/components/direction/Wordmark';
import { messages } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';

// The Direction shell and parts on one page (web D33 step 3, D36). noindex by meta tag, not in the sitemap or
// robots.txt, linked from no page outside /preview/. English only. Nothing here is new copy for the site:
// the sample text is the site's own, or says what the part is.
export const metadata: Metadata = {
  ...pageMetadata({
    locale: 'en',
    path: '/preview/parts',
    description: 'The shared parts of the new site design on one page. A preview, not indexed.',
    noindex: true,
  }),
  // The name in capitals (web D33); the site's title template and social card still say "ryft" until the switch.
  title: { absolute: 'Direction parts · RYFT' },
  openGraph: undefined,
  twitter: undefined,
};

const t = messages('en');
const HOME = '/preview';

const SECTIONS: [id: string, title: string][] = [
  ['shell', 'Navigation and footer'],
  ['wordmark', 'Page header and wordmark'],
  ['buttons', 'Buttons and pills'],
  ['cards', 'Cards and icon tiles'],
  ['toc', 'On this page'],
  ['tables', 'Table cards'],
  ['icons', 'Icon set'],
];
const TOC: TocItem[] = SECTIONS.map(([id, title], i) => ({ href: `#${id}`, label: title, current: i === 0 }));

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section className="dx-section" id={id} aria-labelledby={`${id}-title`}>
      <h2 className="dx-section-title" id={`${id}-title`}>
        {title}
      </h2>
      {children}
    </section>
  );
}

export default function Page() {
  return (
    <>
      <DirectionNav home={HOME} />
      <main id="main" className="dx-container">
        <PageHeader
          pill="Preview"
          title="Direction parts"
          lead="The shared parts of the new site design on one page. Sample text only; this page is not indexed and nothing links to it."
        >
          <Button href="/preview/beta" arrow>
            {t.direction.join}
          </Button>
        </PageHeader>

        <div className="dx-doc">
          <OnThisPage label={t.direction.onThisPage} items={TOC} />
          <div className="dx-sections">
            <Section id="shell" title="Navigation and footer">
              <p className="dx-body">
                The glass bar at the top of this page and the footer at the bottom are the real parts. The bar
                is sticky. Below 960 px it shows the wordmark and the button only; the other links are in the
                footer.
              </p>
            </Section>

            <Section id="wordmark" title="Page header and wordmark">
              <p className="dx-body">
                The header above is the page header: a pill, the title and a lead. The wordmark is inline
                vector, in the colour of its surroundings, with the name &ldquo;RYFT&rdquo;.
              </p>
              <Card className="dx-wide">
                <div className="dx-row dx-row-wordmarks">
                  <Wordmark className="dx-mark-sm" />
                  <Wordmark className="dx-mark-lg" />
                </div>
              </Card>
            </Section>

            <Section id="buttons" title="Buttons and pills">
              <div className="dx-row">
                <Button href="/preview/beta">{t.direction.join}</Button>
                <Button href="/preview/science" variant="secondary">
                  Read the science
                </Button>
                <Button href="/preview/beta" arrow>
                  How to join
                </Button>
              </div>
              <div className="dx-row">
                <Button href="/preview/beta" small>
                  {t.direction.join}
                </Button>
                <Button href="/preview/science" variant="secondary" small>
                  Science
                </Button>
              </div>
              <div className="dx-row">
                <Pill>Legal</Pill>
                <Pill dot="recovery">For iPhone · Beta on TestFlight</Pill>
              </div>
            </Section>

            <Section id="cards" title="Cards and icon tiles">
              <ul className="dx-card-grid dx-wide">
                <Card as="li">
                  <IconTile name="moon" />
                  <CardTitle>Radius 32</CardTitle>
                  <CardText>The large card. On mobile its radius is 28.</CardText>
                </Card>
                <Card as="li" size="md">
                  <IconTile name="heart" />
                  <CardTitle>Radius 28</CardTitle>
                  <CardText>The medium card. On mobile its radius is 24.</CardText>
                </Card>
                <Card as="li" size="sm">
                  <IconTile name="bolt" />
                  <CardTitle>Radius 24</CardTitle>
                  <CardText>The small card. On mobile its radius is 20.</CardText>
                </Card>
              </ul>
              <Card volt className="dx-wide">
                <CardTitle as="h3">One Volt card per page at most</CardTitle>
                <CardText>The call to action. Its button is Carbon.</CardText>
                <p className="dx-row">
                  <Button href="/preview/beta" variant="dark" arrow>
                    How to join
                  </Button>
                </p>
              </Card>
            </Section>

            <Section id="toc" title="On this page">
              <p className="dx-body">
                The card at the left of this page is the part: 280 wide from 960 px, a closed row above it on
                narrower screens. Both hold the same links.
              </p>
            </Section>

            <Section id="tables" title="Table cards">
              <TableCard
                caption="One reading per source"
                head={['Data', 'Decided per', 'The source that wins']}
                rows={[
                  [
                    'Heart rate, steps, active energy',
                    'clock hour',
                    'the one with the most samples in that hour (tie: the name that sorts first)',
                  ],
                  ['Sleep', 'night', 'the one with the most minutes asleep, then the most minutes overall'],
                ]}
              />
            </Section>

            <Section id="icons" title="Icon set">
              <Card className="dx-wide">
                <ul className="dx-icon-grid">
                  {ICON_NAMES.map((name) => (
                    <li key={name}>
                      <Icon name={name} />
                      <span className="dx-icon-name">{name}</span>
                    </li>
                  ))}
                </ul>
              </Card>
            </Section>
          </div>
        </div>
      </main>
      <DirectionFooter />
    </>
  );
}
