import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { MDXComponents } from 'mdx/types';
import type { Metadata } from 'next';
import type { ReactNode } from 'react';
import {
  documentLinker,
  loadDirectionDocument,
  SUPPORT_CONTACT_ID,
  SUPPORT_STEPS_ID,
  type DocumentHeading,
} from '@/lib/direction-documents';
import { previewHomes } from '@/lib/direction-home';
import { format, intlLocale, localePath, messages, type Locale } from '@/lib/i18n';
import {
  currentVersionOf,
  isDraft,
  isVersioned,
  publishedVersionsOf,
  versionsOf,
  type LegalDoc,
  type LegalFrontMatter,
  type VersionedDoc,
} from '@/lib/legal';
import { pageMetadata } from '@/lib/metadata';
import { BUILD_YEAR, SITE_NAME, SUPPORT_EMAIL } from '@/lib/site';
import { brand } from './copy';
import { Icon } from './Icon';
import { Button, Card, CardTitle, IconTile, OnThisPage, PageHeader } from './Parts';
import { DirectionFooter, DirectionNav } from './Shell';
import '@/styles/direction-documents.css';

function previewMetadata(locale: Locale, path: string, title: string, description?: string): Metadata {
  return {
    ...pageMetadata({ locale, path, noindex: true }),
    title: { absolute: title },
    applicationName: brand(SITE_NAME),
    description: brand(description ?? `${title} · RYFT`),
    alternates: undefined,
    openGraph: undefined,
    twitter: undefined,
  };
}

export async function directionDocumentMetadata(locale: Locale, doc: LegalDoc, version?: string) {
  const { data } = await loadDirectionDocument(locale, doc, version);
  const own = version ? `/${doc}/${version}` : `/${doc}`;
  const path = `/preview${locale === 'de' ? '/de' : ''}${own}`;
  return previewMetadata(locale, path, data.title);
}

function DocumentFrame({ locale, children }: { locale: Locale; children: ReactNode }) {
  return (
    <div className="dd-page">
      <DirectionNav home={previewHomes[locale]} locale={locale} />
      <main className="dx-container" id="main" tabIndex={-1}>
        {children}
      </main>
      <DirectionFooter locale={locale} />
    </div>
  );
}

function DocumentLayout({
  locale,
  headings,
  meta,
  children,
}: {
  locale: Locale;
  headings: DocumentHeading[];
  meta?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="dd-layout">
      <div className="dd-sidebar">
        {meta}
        <div className="dd-rise">
          <OnThisPage
            label={brand(messages(locale).direction.onThisPage)}
            items={headings.map(({ id, text }) => ({ href: `#${id}`, label: text }))}
          />
        </div>
      </div>
      {children}
    </div>
  );
}

async function DocumentMeta({
  locale,
  doc,
  data,
}: {
  locale: Locale;
  doc: VersionedDoc;
  data: LegalFrontMatter;
}) {
  const t = messages(locale).legal;
  const versions = doc === 'privacy' ? await publishedVersionsOf('en', doc) : await versionsOf('en', doc);
  const previous = versions.filter((version) => version !== data.version);
  const date = data.effective
    ? new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: 'long', timeZone: 'UTC' }).format(
        new Date(`${data.effective}T00:00:00Z`),
      )
    : null;

  return (
    <Card size="md" className="dd-meta dd-rise">
      <p>
        {brand(format(t.version, { version: data.version }))}
        {!isDraft(data) && data.versionNote && ` (${data.versionNote})`}
      </p>
      <p>{brand(date ? format(t.inForce, { date }) : t.notInForce)}</p>
      <div className="dd-previous">
        <p>{brand(t.previous)}:</p>
        {previous.length ? (
          <ul>
            {previous.map((version) => (
              <li key={version}>
                <a href={`/preview${localePath(locale, `/${doc}/${version}`)}`}>
                  {version}
                  <Icon name="right" />
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <p>{brand(t.none)}</p>
        )}
      </div>
    </Card>
  );
}

async function DocumentNotice({
  locale,
  doc,
  version,
  data,
}: {
  locale: Locale;
  doc: LegalDoc;
  version?: string;
  data: LegalFrontMatter;
}) {
  const t = messages(locale).legal;
  const draft = isDraft(data);
  const draftPrivacy = doc === 'privacy' && draft;
  const archived =
    locale === 'en' &&
    version &&
    !draftPrivacy &&
    version !== (isVersioned(doc) ? await currentVersionOf(locale, doc) : data.version);

  return (
    <>
      {draft && (
        <aside className="dd-draft dx-card dx-card-sm" aria-labelledby="dd-draft-label">
          <span className="dx-dot dx-dot-strain" aria-hidden="true" />
          <div>
            <p id="dd-draft-label">{brand(t.draftTitle)}</p>
            {data.draftNote && <p>{data.draftNote}</p>}
            {draftPrivacy && locale === 'en' && (
              <p>
                <a href="/preview/privacy">{brand(messages('en').legal.toCurrent)}</a>
              </p>
            )}
          </div>
        </aside>
      )}
      {archived && (
        <p className="dd-archived">
          {brand(messages('en').legal.archived)}{' '}
          <a href={`/preview/${doc}`}>{brand(messages('en').legal.toCurrent)}</a>
        </p>
      )}
    </>
  );
}

const supportMail = SUPPORT_EMAIL ? `mailto:${SUPPORT_EMAIL}` : null;

function SupportExtras({ locale }: { locale: Locale }) {
  const { steps, contact } = messages(locale).legal;
  return (
    <>
      <section className="dd-steps-section" aria-labelledby={SUPPORT_STEPS_ID}>
        <h2 className="dx-section-title" id={SUPPORT_STEPS_ID}>
          {brand(steps.title)}
        </h2>
        <div className="dd-steps">
          {(
            [
              { step: steps.export, icon: 'download' },
              { step: steps.delete, icon: 'logout' },
            ] as const
          ).map(({ step, icon }) => (
            <Card key={step.title} size="md" className="dd-step dd-rise">
              <IconTile name={icon} />
              <CardTitle>{brand(step.title)}</CardTitle>
              <ol role="list">
                {step.items.map((item, index) => (
                  <li key={item}>
                    <span aria-hidden="true">{index + 1}</span>
                    {brand(item)}
                  </li>
                ))}
              </ol>
            </Card>
          ))}
        </div>
      </section>
      <Card volt as="section" className="dd-contact dd-rise">
        <h2 id={SUPPORT_CONTACT_ID} className="dx-card-title">
          {brand(contact.title)}
        </h2>
        {supportMail && (
          <Button href={supportMail} variant="dark" arrow>
            {brand(contact.button)}
          </Button>
        )}
      </Card>
    </>
  );
}

function SupportTopic({ children }: { children: ReactNode }) {
  return (
    <Card as="section" size="md" className="dd-topic">
      <div data-legal-text>{children}</div>
    </Card>
  );
}

export async function DirectionDocument({
  locale,
  doc,
  version,
}: {
  locale: Locale;
  doc: LegalDoc;
  version?: string;
}) {
  const { direction, legal } = messages(locale);
  const [{ data, Content, Intro, headings }, linkTo] = await Promise.all([
    loadDirectionDocument(locale, doc, version),
    documentLinker(),
  ]);
  const components: MDXComponents = {
    a: ({ href, ...props }) => <a href={href && linkTo(href)} {...props} />,
    Todo: 'mark',
    ...(Intro && { section: SupportTopic }),
  };
  const contents = Intro
    ? [
        ...headings,
        { id: SUPPORT_STEPS_ID, text: brand(legal.steps.title) },
        { id: SUPPORT_CONTACT_ID, text: brand(legal.contact.title) },
      ]
    : headings;

  return (
    <DocumentFrame locale={locale}>
      {/* The title is the legal text's own (front matter), shown unchanged. */}
      <PageHeader pill={brand(Intro ? direction.help : direction.legal)} title={data.title}>
        {Intro && (
          <>
            <div className="dd-lead" data-legal-text>
              <Intro components={components} />
            </div>
            {supportMail && (
              <Button href={supportMail} arrow>
                {brand(legal.contact.button)}
              </Button>
            )}
          </>
        )}
      </PageHeader>
      <DocumentNotice locale={locale} doc={doc} version={version} data={data} />
      <DocumentLayout
        locale={locale}
        headings={contents}
        meta={isVersioned(doc) && <DocumentMeta locale={locale} doc={doc} data={data} />}
      >
        {Intro ? (
          <div className="dd-support">
            <Content components={components} />
            <SupportExtras locale={locale} />
          </div>
        ) : (
          <article className="dd-prose" data-legal-text>
            <Content components={components} />
          </article>
        )}
      </DocumentLayout>
    </DocumentFrame>
  );
}

type ComponentLicence = { name: string; version: string; license: string; url: string; text: string | null };

const licences = messages('en').licenses;

export function directionLicencesMetadata() {
  return previewMetadata('en', '/preview/licenses', brand(licences.title), licences.description);
}

function LicenceGroup({
  id,
  title,
  intro,
  items,
}: {
  id: string;
  title: string;
  intro: string;
  items: ComponentLicence[];
}) {
  return (
    <section aria-labelledby={id} className="dd-licence-group dd-rise">
      <h2 id={id} className="dx-section-title">
        {brand(title)}
      </h2>
      <p>
        {brand(intro)} {brand(format(licences.count, { n: items.length }))}.
      </p>
      <Card size="md" className="dd-licence-card">
        <ul className="dd-licences-list" role="list">
          {items.map((item) => (
            <li key={`${item.name}@${item.version}`}>
              <details className="dd-licence">
                <summary>
                  <span>{item.name}</span>
                  <span>{item.version}</span>
                  <span>{item.license}</span>
                  <Icon name="down" />
                </summary>
                <div className="dd-licence-body">
                  <p>
                    {brand(licences.source)}: <a href={item.url}>{item.url.replace(/^https?:\/\//, '')}</a>
                  </p>
                  {item.text ? (
                    <pre>{item.text}</pre>
                  ) : (
                    <p>{brand(format(licences.noText, { license: item.license }))}</p>
                  )}
                </div>
              </details>
            </li>
          ))}
        </ul>
      </Card>
    </section>
  );
}

export function DirectionLicences() {
  const data = JSON.parse(readFileSync(join(process.cwd(), 'src/generated/licenses.json'), 'utf8')) as Record<
    'app' | 'web',
    ComponentLicence[]
  >;
  const t = licences;
  const groups = [
    { id: 'app-title', text: t.app, intro: t.appIntro, items: data.app },
    { id: 'web-title', text: t.web, intro: t.webIntro, items: data.web },
  ];
  const headings = [...groups, { id: 'data-title', text: t.data }].map(({ id, text }) => ({
    id,
    text: brand(text),
  }));

  return (
    <DocumentFrame locale="en">
      <PageHeader pill={brand(t.label)} title={brand(t.title)}>
        <div className="dd-lead">
          <p>{brand(format(t.copyright, { year: BUILD_YEAR, holder: t.holder }))}</p>
          <p>{brand(t.intro)}</p>
          <p>{brand(t.photos)}</p>
          <p lang="de">{brand(messages('de').licenses.photos)}</p>
        </div>
      </PageHeader>
      <DocumentLayout locale="en" headings={headings}>
        <div className="dd-licence-groups">
          {groups.map(({ id, text, intro, items }) => (
            <LicenceGroup key={id} id={id} title={text} intro={intro} items={items} />
          ))}
          <section aria-labelledby="data-title" className="dd-licence-group dd-rise">
            <h2 id="data-title" className="dx-section-title">
              {brand(t.data)}
            </h2>
            <p>{brand(t.dataIntro)}</p>
            <Card size="md" className="dd-credits">
              <ul>
                <li>
                  <p>
                    {brand(t.blsCitation)} {brand(t.doi)} <a href={t.blsDoiUrl}>{brand(t.blsDoi)}</a>
                  </p>
                  <p>{brand(t.blsChanges)}</p>
                  <p>
                    {brand(t.blsLicence)} <a href={t.ccBy4Url}>{t.ccBy4Url.replace(/^https?:\/\//, '')}</a>
                  </p>
                </li>
              </ul>
            </Card>
          </section>
        </div>
      </DocumentLayout>
    </DocumentFrame>
  );
}
