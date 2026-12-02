import { PageShell } from '@/components/chrome';
import { Prose, mdxComponents } from '@/components/prose';
import { ButtonLink, Card, Container, Label } from '@/components/ui';
import { format, intlLocale, localePath, messages, pairedLocale, type Locale } from '@/lib/i18n';
import { isDraft, isVersioned, loadLegal, versionsOf, type LegalDoc } from '@/lib/legal';
import { pageMetadata } from '@/lib/metadata';
import { SUPPORT_EMAIL } from '@/lib/site';
import styles from './Legal.module.css';

const docPath = (doc: LegalDoc, version?: string) => (version ? `/${doc}/${version}` : `/${doc}`);

export async function legalMetadata(locale: Locale, doc: LegalDoc, version?: string) {
  const { data } = await loadLegal(locale, doc, version);
  const latest = isVersioned(doc) ? (await versionsOf(locale, doc))[0] : undefined;
  const path = docPath(doc, version);
  const canonical = version === latest ? docPath(doc) : path;
  const other = pairedLocale(locale, path);
  const noindex = isDraft(data);
  let translations;
  if (!noindex && other && !isDraft((await loadLegal(other, doc, version)).data)) {
    const otherLatest = isVersioned(doc) ? (await versionsOf(other, doc))[0] : undefined;
    const ownPath = localePath(locale, canonical);
    const otherPath = localePath(other, version === otherLatest ? docPath(doc) : path);
    translations = locale === 'en' ? { en: ownPath, de: otherPath } : { de: ownPath, en: otherPath };
  }
  return pageMetadata({ locale, path, canonicalPath: canonical, title: data.title, noindex, translations });
}

export async function LegalPage({
  locale,
  doc,
  version,
}: {
  locale: Locale;
  doc: LegalDoc;
  version?: string;
}) {
  const t = messages(locale);
  const { data, Content } = await loadLegal(locale, doc, version);
  const versions = isVersioned(doc) ? await versionsOf(locale, doc) : [];
  const current = versions[0];
  const shown = version ?? current;
  const date = (iso: string) =>
    new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: 'long', timeZone: 'UTC' }).format(
      new Date(`${iso}T00:00:00Z`),
    );
  const draft = isDraft(data);
  // Every version exists in English (the root locale); a translation lists them all, and
  // localePath() sends a version without a translation to its English permalink.
  const allVersions = isVersioned(doc) ? await versionsOf('en', doc) : [];
  const older = allVersions.filter((v) => v !== shown);
  return (
    <PageShell locale={locale} path={docPath(doc, version)}>
      <Container narrow className={styles.page}>
        {draft && (
          <aside className={styles.draft} aria-labelledby="draft-title">
            <p id="draft-title" className={styles.draftTitle}>
              {t.legal.draftTitle}
            </p>
            {data.draftNote && <p>{data.draftNote}</p>}
          </aside>
        )}
        <header className={styles.header}>
          <h1>{data.title}</h1>
          {isVersioned(doc) && (
            <p className={styles.meta}>
              <span>
                {format(t.legal.version, { version: data.version })}
                {data.versionNote && ` (${data.versionNote})`}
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
          {locale === 'en' && version && version !== current && (
            <p className={styles.archived}>
              {messages(locale).legal.archived}{' '}
              <a href={localePath(locale, docPath(doc))}>{messages(locale).legal.toCurrent}</a>
            </p>
          )}
        </header>
        <Prose>
          <Content components={mdxComponents} />
        </Prose>
        {doc === 'support' && <SupportExtras locale={locale} />}
      </Container>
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
