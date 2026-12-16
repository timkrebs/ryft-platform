import { brandText } from '@/lib/brand';
import { PageShell } from '@/components/chrome';
import { ButtonLink, Card, Container, Section } from '@/components/ui';
import trackerData from '@/content/trackers.json';
import { format, localePath, messages, type Locale } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';
import { BETA_OPEN, SUPPORT_EMAIL, TESTFLIGHT_URL } from '@/lib/site';
import styles from './Beta.module.css';

export function betaMetadata(locale: Locale) {
  const t = messages(locale).beta;
  return pageMetadata({
    locale,
    path: '/beta',
    title: t.title,
    // Before the launch the page does not invite anyone to join (web D27, #312 r1).
    description: BETA_OPEN ? t.description : t.preLaunch.description,
    translations: { en: '/beta', de: localePath('de', '/beta') },
  });
}

export function BetaPage({ locale }: { locale: Locale }) {
  const t = messages(locale).beta;
  const supportEmail = SUPPORT_EMAIL ?? 'support@ryftlab.de';
  return (
    <PageShell locale={locale} path="/beta">
      <Container>
        <header className={styles.header}>
          <h1>{t.heading}</h1>
          <p className={styles.lead}>{BETA_OPEN ? t.lead : t.preLaunch.lead}</p>
        </header>

        <Section id="who" title={t.who.title}>
          <ul className={styles.list}>
            {t.who.items.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </Section>

        {/* Launch content only with NEXT_PUBLIC_BETA_OPEN=1 and a TestFlight link; before that the
            date and nothing to follow: no steps, no sign-in, no consent, no button. */}
        {BETA_OPEN && TESTFLIGHT_URL ? (
          <Section id="join" title={t.join.title}>
            <ol className={styles.list}>
              <li>{t.join.install}</li>
              <li>{t.join.signIn}</li>
              <li>
                {t.join.allow}
                <ol className={styles.list}>
                  {trackerData.health_access.steps[locale].map((step) => (
                    <li key={step}>{brandText(step)}</li>
                  ))}
                </ol>
              </li>
              <li>{t.join.consent}</li>
            </ol>
            <p>
              <ButtonLink href={TESTFLIGHT_URL}>{t.join.testflight}</ButtonLink>
            </p>
          </Section>
        ) : (
          <Section id="join" title={t.preLaunch.joinTitle}>
            <p>{t.join.opens}</p>
            <p>{t.preLaunch.joinBody}</p>
          </Section>
        )}

        <Section id="sources" title={t.sources.title}>
          <TrackerSources locale={locale} />
          <p className={styles.note}>{t.sources.recovery}</p>
          <p className={styles.note}>{t.wellness}</p>
        </Section>

        <Section id="testers" title={t.testers.title}>
          <ul className={styles.list}>
            {t.testers.items.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
        </Section>

        <Section id="support" title={t.support.title}>
          <ul className={styles.list}>
            <li>
              <a href={localePath(locale, '/support')}>{t.support.page}</a>
            </li>
            <li>
              <a href={`mailto:${supportEmail}`}>{supportEmail}</a>
            </li>
          </ul>
          <p className={styles.note}>
            {t.privacy} <a href={localePath(locale, '/privacy')}>{t.privacyLink}</a>
          </p>
        </Section>
      </Container>
    </PageShell>
  );
}

function TrackerSources({ locale }: { locale: Locale }) {
  const t = messages(locale).beta.sources;
  type Signal = keyof typeof t.signals;
  type Status = keyof typeof t.statuses;
  type Form = keyof typeof t.forms;
  const signals = Object.keys(t.signals) as Signal[];

  return (
    <div className={styles.sources}>
      {trackerData.trackers.map((tracker) => {
        const notes: Partial<Record<Signal, Record<Locale, string>>> = tracker.capability_notes;
        return (
          <Card key={tracker.id}>
            <h3>{tracker.name}</h3>
            <p>{t.forms[tracker.form as Form]}</p>
            <table className={styles.capabilities}>
              <caption>{format(t.caption, { name: tracker.name })}</caption>
              <thead>
                <tr>
                  <th scope="col">{t.signal}</th>
                  <th scope="col">{t.availability}</th>
                </tr>
              </thead>
              <tbody>
                {signals.map((signal) => (
                  <tr key={signal}>
                    <th scope="row">{t.signals[signal]}</th>
                    <td>
                      {t.statuses[tracker.capabilities[signal] as Status]}
                      {notes[signal] && (
                        <span className={styles.signalNote}>{brandText(notes[signal][locale])}</span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {tracker.limits[locale].length > 0 && (
              <>
                <h4>{t.limits}</h4>
                <ul className={styles.list}>
                  {tracker.limits[locale].map((limit) => (
                    <li key={limit}>{brandText(limit)}</li>
                  ))}
                </ul>
              </>
            )}
          </Card>
        );
      })}
    </div>
  );
}
