import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { MDXComponents } from 'mdx/types';
import type { ReactNode } from 'react';
import {
  loadDirectionDocument,
  SUPPORT_CONTACT_ID,
  SUPPORT_STEPS_ID,
  type DocumentHeading,
} from '@/lib/direction-documents';
import { homes } from '@/lib/direction-home';
import {
  format,
  germanHref,
  intlLocale,
  localePath,
  messages,
  ownPath,
  pairedLocale,
  publishedGermanPaths,
  type Locale,
} from '@/lib/i18n';
import {
  currentVersionOf,
  isDraft,
  isVersioned,
  publishedVersionsOf,
  versionsOf,
  type LegalDoc,
  type LegalFrontMatter,
} from '@/lib/legal';
import { BUILD_YEAR, SUPPORT_EMAIL } from '@/lib/site';
import { brand } from './copy';
import { Icon } from './Icon';
import { directionMetadata } from './metadata';
import { Button, Card, CardTitle, IconTile, OnThisPage, PageHeader } from './Parts';
import { DirectionFooter, DirectionNav } from './Shell';
import '@/styles/direction-documents.css';

const descriptions: Record<Locale, Partial<Record<LegalDoc, string>>> = {
  en: {
    privacy:
      'Learn how RYFT uses your health and account data, how long we keep it and how to access or delete it.',
    terms:
      'Read the terms for the RYFT beta, including who can join, how to use the app and what happens when the beta ends.',
    impressum:
      'Find the provider of RYFT, contact details, the person responsible for this website and photo credits.',
    'website-privacy':
      'Find out how the RYFT website handles your data when you browse, join the waitlist or sign up for updates, and how to manage analytics consent.',
  },
  de: {
    privacy:
      'Wie RYFT deine Gesundheits- und Kontodaten verarbeitet, wie lange sie gespeichert bleiben und wie du sie einsehen oder löschen kannst.',
    terms:
      'Wer an der RYFT-Beta teilnehmen kann, was für die Nutzung der App gilt und was nach der Beta passiert.',
    impressum:
      'Wer hinter RYFT steht, wie du uns erreichst und wer für die Inhalte dieser Website verantwortlich ist.',
    support:
      'Hilfe zu RYFT auf dem iPhone. So meldest du dich an, prüfst die Verbindung zu Apple Health und exportierst oder löschst deine Daten.',
    'website-privacy':
      'Erfahre, welche Daten RYFT beim Besuch der Website und bei der Anmeldung zur Warteliste verarbeitet und wie du deine Einwilligung zur Analyse änderst.',
  },
};

const docPath = (doc: LegalDoc, version?: string) => (version ? `/${doc}/${version}` : `/${doc}`);

/**
 * The path the language link pairs on: the page's own for a versioned document, the alias for a single
 * one (its German permalink /impressum/<version> pairs with English /impressum).
 */
const pairPath = (doc: LegalDoc, version?: string) => docPath(doc, isVersioned(doc) ? version : undefined);

/**
 * A legal page's metadata (web D38; the rules of the former `legalMetadata`): the alias is the newest
 * version's canonical once it is served (always in English, in German once published); a draft's permalink is
 * its own canonical and `noindex` (its alias 301s to English); superseded versions remain readable but leave search.
 */
export async function directionDocumentMetadata(locale: Locale, doc: LegalDoc, version?: string) {
  const { data } = await loadDirectionDocument(locale, doc, version);
  const latest = isVersioned(doc) ? await currentVersionOf(locale, doc) : data.version;
  const path = docPath(doc, version);
  const aliasServed = locale === 'en' || publishedGermanPaths.has(docPath(doc));
  // An alias page (no version) is its own canonical: it shows the newest version.
  const canonical = version !== undefined && version === latest && aliasServed ? docPath(doc) : path;
  const own = pairPath(doc, version);
  const other = pairedLocale(locale, own);
  const archived = !isDraft(data) && version !== undefined && version !== latest;
  const noindex = isDraft(data) || archived;
  let translations;
  if (!noindex && other) {
    const otherVersion = isVersioned(doc) ? version : undefined;
    const otherLatest = isVersioned(doc) ? await currentVersionOf(other, doc) : undefined;
    if (
      (otherVersion === undefined || otherVersion === otherLatest) &&
      !isDraft((await loadDirectionDocument(other, doc, otherVersion)).data)
    ) {
      const ownUrl = ownPath(locale, canonical);
      const otherUrl = ownPath(other, docPath(doc));
      translations = locale === 'en' ? { en: ownUrl, de: otherUrl } : { de: ownUrl, en: otherUrl };
    }
  }
  return directionMetadata({
    locale,
    path,
    canonicalPath: canonical,
    ...(doc === 'support' && locale === 'en' && !noindex
      ? {
          title: 'RYFT Support — Sign in, sync Apple Health and get help',
          description:
            'Learn how to sign in with Apple, check for missing Apple Health data and report a problem in RYFT. Find out how to export your data or delete your account.',
        }
      : {
          title: archived ? data.title + ' · ' + version : data.title,
          description: noindex ? undefined : descriptions[locale][doc],
        }),
    noindex,
    translations,
  });
}

/**
 * The other language of a document page, for the navigation's language link: every German page has an
 * English one (its same version when that exists, else the alias); an English page has a German one once
 * that is published.
 */
async function alternatePath(locale: Locale, doc: LegalDoc, version?: string) {
  const own = pairPath(doc, version);
  const other = pairedLocale(locale, own);
  if (other === 'de') return ownPath('de', own);
  if (other === 'en' && isVersioned(doc) && version) {
    const english = doc === 'privacy' ? await publishedVersionsOf('en', doc) : await versionsOf('en', doc);
    if (!english.includes(version)) return docPath(doc);
  }
  return other ? own : undefined;
}

function DocumentFrame({
  locale,
  alternate,
  children,
}: {
  locale: Locale;
  alternate?: string;
  children: ReactNode;
}) {
  return (
    <div className="dd-page">
      <DirectionNav publicPage home={homes[locale]} locale={locale} alternate={alternate} />
      <main className="dx-container" id="main" tabIndex={-1}>
        {children}
      </main>
      <DirectionFooter publicPage locale={locale} />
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
  doc: LegalDoc;
  data: LegalFrontMatter;
}) {
  if (!isVersioned(doc) && doc !== 'website-privacy') return null;
  const t = messages(locale).legal;
  const listed = doc === 'privacy' ? publishedVersionsOf : versionsOf;
  const versions = isVersioned(doc) ? await listed('en', doc) : undefined;
  const previous = versions?.filter((version) => version !== data.version);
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
      {previous && (
        <div className="dd-previous">
          <p>{brand(t.previous)}:</p>
          {previous.length ? (
            <ul>
              {previous.map((version) => (
                <li key={version}>
                  <a href={localePath(locale, `/${doc}/${version}`)}>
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
      )}
    </Card>
  );
}

// These explanations belong to the current help pages, outside the versioned legal text.
function DocumentGuidance({ locale, doc }: { locale: Locale; doc: LegalDoc }) {
  if (doc !== 'privacy' && doc !== 'terms' && doc !== 'support') return null;
  const t = messages(locale).legal.guidance;
  const privacy = doc === 'privacy';
  return (
    <aside className="dd-guidance dx-card dx-card-sm" aria-labelledby="dd-guidance-label">
      <strong id="dd-guidance-label">{privacy ? t.scope : t.export}</strong>
      {privacy && <p>{t.hosting}</p>}
      <p>{privacy ? t.marketing : t.end}</p>
      <a href={localePath(locale, privacy ? '/website-privacy' : '/privacy')}>
        {privacy ? t.siteLink : t.appLink}
      </a>
    </aside>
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
                <a href="/privacy">{brand(messages('en').legal.toCurrent)}</a>
              </p>
            )}
          </div>
        </aside>
      )}
      {archived && (
        <p className="dd-archived">
          {brand(messages('en').legal.archived)}{' '}
          <a href={`/${doc}`}>{brand(messages('en').legal.toCurrent)}</a>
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
  const { data, Content, Intro, headings } = await loadDirectionDocument(locale, doc, version);
  const alternate = await alternatePath(locale, doc, version);
  const components: MDXComponents = {
    // A link written in German content to a German page that is not published goes to the English page.
    a: ({ href, ...props }) => (
      <a
        href={
          href &&
          (/^https?:\/\/www\.ryftlab\.de\/?$/.test(href)
            ? 'https://www.ryftlab.de' + homes[locale]
            : germanHref(href))
        }
        {...props}
      />
    ),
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
    <DocumentFrame locale={locale} alternate={alternate}>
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
      {!version && !isDraft(data) && <DocumentGuidance locale={locale} doc={doc} />}
      <DocumentLayout
        locale={locale}
        headings={contents}
        meta={<DocumentMeta locale={locale} doc={doc} data={data} />}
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
  return directionMetadata({
    locale: 'en',
    path: '/licenses',
    title: brand(licences.title),
    description: licences.description,
  });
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
          <p lang="de">{brand(messages('de').licenses.intro)}</p>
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
