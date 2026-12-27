import { ResourceGuide } from '@/components/ResourceGuide';
import { PageShell } from '@/components/chrome';
import { Prose, mdxComponents } from '@/components/prose';
import { ButtonLink, Card, Label } from '@/components/ui';
import {
  format,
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
  loadLegal,
  publishedVersionsOf,
  versionsOf,
  type LegalDoc,
} from '@/lib/legal';
import { pageMetadata } from '@/lib/metadata';
import { SUPPORT_EMAIL } from '@/lib/site';
import styles from './Legal.module.css';

const docPath = (doc: LegalDoc, version?: string) => (version ? `/${doc}/${version}` : `/${doc}`);

/**
 * The path the language link and the navigation use: the page's own for a versioned document, the
 * alias for a single one (its German permalink /impressum/<version> pairs with English /impressum).
 */
const pairPath = (doc: LegalDoc, version?: string) => docPath(doc, isVersioned(doc) ? version : undefined);

export async function legalMetadata(locale: Locale, doc: LegalDoc, version?: string) {
  const { data } = await loadLegal(locale, doc, version);
  const latest = isVersioned(doc) ? await currentVersionOf(locale, doc) : data.version;
  const path = docPath(doc, version);
  // The alias is the newest version's canonical once it is served: always in English, in German
  // when published. A draft's permalink is its own canonical (its alias 301s to English).
  const aliasServed = locale === 'en' || publishedGermanPaths.has(docPath(doc));
  const canonical = version !== undefined && version === latest && aliasServed ? docPath(doc) : path;
  const own = pairPath(doc, version);
  const other = pairedLocale(locale, own);
  const noindex = isDraft(data);
  let translations;
  if (!noindex && other) {
    const otherVersion = isVersioned(doc) ? version : undefined;
    if (!isDraft((await loadLegal(other, doc, otherVersion)).data)) {
      const otherLatest = isVersioned(doc) ? await currentVersionOf(other, doc) : undefined;
      const ownUrl = ownPath(locale, canonical);
      const otherUrl = ownPath(other, version !== undefined && version === otherLatest ? docPath(doc) : own);
      translations = locale === 'en' ? { en: ownUrl, de: otherUrl } : { de: ownUrl, en: otherUrl };
    }
  }
  return pageMetadata({ locale, path, canonicalPath: canonical, title: data.title, noindex, translations });
}

export async function LegalPage({
  locale,
  doc,
  version,
}: {
  locale: Locale;
  doc: Exclude<LegalDoc, 'website-privacy'>;
  version?: string;
}) {
  const t = messages(locale);
  const { data, Content } = await loadLegal(locale, doc, version);
  const current = isVersioned(doc) ? await currentVersionOf(locale, doc) : data.version;
  const date = (iso: string) =>
    new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: 'long', timeZone: 'UTC' }).format(
      new Date(`${iso}T00:00:00Z`),
    );
  const draft = isDraft(data);
  // List published privacy versions in both languages. localePath() falls back to the
  // English permalink when a published version has no published translation.
  const allVersions =
    doc === 'privacy'
      ? await publishedVersionsOf('en', doc)
      : isVersioned(doc)
        ? await versionsOf('en', doc)
        : [];
  const older = allVersions.filter((v) => v !== data.version);
  const draftPrivacy = doc === 'privacy' && draft;
  const pagePath =
    locale === 'de' && doc === 'privacy' && version && !allVersions.includes(version)
      ? docPath(doc)
      : pairPath(doc, version);
  return (
    <PageShell locale={locale} path={pagePath}>
      <ResourceGuide
        locale={locale}
        kind={doc}
        notice={
          draft && (
            <aside className={styles.draft} aria-labelledby="draft-title">
              <p id="draft-title" className={styles.draftTitle}>
                {t.legal.draftTitle}
              </p>
              {data.draftNote && <p>{data.draftNote}</p>}
              {draftPrivacy && locale === 'en' && (
                <p>
                  <a href="/privacy">{messages(locale).legal.toCurrent}</a>
                </p>
              )}
            </aside>
          )
        }
        header={
          <header className={styles.header}>
            <h1>{data.title}</h1>
            {isVersioned(doc) && (
              <p className={styles.meta}>
                <span>
                  {format(t.legal.version, { version: data.version })}
                  {/* A draft is not what the app asks consent to: no note, whatever its front matter says. */}
                  {!draft && data.versionNote && ` (${data.versionNote})`}
                </span>
                <span>
                  {data.effective
                    ? format(t.legal.inForce, { date: date(data.effective) })
                    : t.legal.notInForce}
                </span>
                <span className={styles.previous}>
                  <span>{t.legal.previous}:</span>
                  {older.length === 0 ? (
                    <span>{t.legal.none}</span>
                  ) : (
                    <span className={styles.versions}>
                      {older.map((v) => (
                        <a key={v} href={localePath(locale, docPath(doc, v))}>
                          {v}
                        </a>
                      ))}
                    </span>
                  )}
                </span>
              </p>
            )}
            {locale === 'en' && version && version !== current && !draftPrivacy && (
              <p className={styles.archived}>
                {messages(locale).legal.archived}{' '}
                <a href={localePath(locale, docPath(doc))}>{messages(locale).legal.toCurrent}</a>
              </p>
            )}
          </header>
        }
      >
        <Prose>
          <Content components={mdxComponents} />
        </Prose>
        {doc === 'support' && <SupportExtras locale={locale} />}
      </ResourceGuide>
    </PageShell>
  );
}

/** Support: the export and deletion steps with the app's Account card, and contact. */
function SupportExtras({ locale }: { locale: Locale }) {
  const t = messages(locale).legal;
  return (
    <>
      <section className={styles.extra} aria-labelledby="steps-title">
        <h2 id="steps-title">{t.steps.title}</h2>
        <div className={styles.stepsGrid}>
          {[t.steps.export, t.steps.delete].map((block) => (
            <Card key={block.title} className={styles.stepBlock}>
              <Label as="h3">{block.title}</Label>
              <ol>
                {block.items.map((item) => (
                  <li key={item}>{item}</li>
                ))}
              </ol>
            </Card>
          ))}
        </div>
      </section>
      <section className={styles.extra} aria-labelledby="contact-title">
        <h2 id="contact-title">{t.contact.title}</h2>
        {SUPPORT_EMAIL && (
          <p>
            <ButtonLink href={`mailto:${SUPPORT_EMAIL}`}>{t.contact.button}</ButtonLink>
          </p>
        )}
      </section>
    </>
  );
}
