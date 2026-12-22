import type { Metadata } from 'next';
import type { ReactNode } from 'react';
import trackerData from '@/content/trackers.json';
import { brandText } from '@/lib/brand';
import { format, localePath, messages, ownPath, type Locale } from '@/lib/i18n';
import { homes } from '@/lib/direction-home';
import { SUPPORT_EMAIL, WAITLIST_OPEN } from '@/lib/site';
import { brand } from './copy';
import { Icon, type IconName } from './Icon';
import { directionMetadata } from './metadata';
import { Button, Card, CardTitle, IconTile, PageHeader, TableCard } from './Parts';
import { Waitlist } from './Waitlist';
import { DirectionFooter, DirectionNav } from './Shell';

/** The TestFlight link when the beta is open and the link exists; otherwise null (the before state). */
const joinLink = (open: boolean, testflightUrl: string | null) =>
  open && testflightUrl ? testflightUrl : null;

export function directionBetaMetadata(locale: Locale, open: boolean, testflightUrl: string | null): Metadata {
  const t = messages(locale).beta;
  // Indexable in both languages: `/beta` and `/de/beta` are each other's hreflang, x-default is English.
  return directionMetadata({
    locale,
    path: '/beta',
    title:
      locale === 'de' ? 'RYFT-Beta für das iPhone über TestFlight' : 'RYFT beta for iPhone on TestFlight',
    description: joinLink(open, testflightUrl) ? t.description : t.preLaunch.description,
    translations: { en: '/beta', de: '/de/beta' },
  });
}

function BetaSection({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section className="dx-section db-section" id={id} aria-labelledby={`${id}-title`}>
      <h2 className="dx-section-title" id={`${id}-title`}>
        {title}
      </h2>
      {children}
    </section>
  );
}

const TESTER_ICONS: IconName[] = ['watch', 'gauge', 'camera'];
const trackerText = (text: string) => brand(brandText(text));

function JoinSteps({ locale }: { locale: Locale }) {
  const t = messages(locale).beta.join;
  const steps: [IconName, string][] = [
    ['download', t.install],
    ['user', t.signIn],
    ['heart', t.allow],
    ['shield', t.consent],
  ];
  return (
    <ol className="dx-card-grid db-steps dx-wide" role="list">
      {steps.map(([icon, text], index) => (
        <Card as="li" key={icon} className="db-rise db-tile-card">
          <div className="db-step-top">
            <IconTile name={icon} />
            <span aria-hidden="true">{String(index + 1).padStart(2, '0')}</span>
          </div>
          <p className="dx-body">{brand(text)}</p>
          {icon === 'heart' && (
            <ol className="db-health-steps">
              {trackerData.health_access.steps[locale].map((step) => (
                <li key={step}>{trackerText(step)}</li>
              ))}
            </ol>
          )}
        </Card>
      ))}
    </ol>
  );
}

const STATUS_DOTS = {
  yes: 'dx-dot-recovery',
  partial: 'dx-dot-strain',
  no: 'db-dot-muted',
  unverified: 'db-dot-inactive',
};

function TrackerPanel({
  tracker,
  locale,
}: {
  tracker: (typeof trackerData.trackers)[number];
  locale: Locale;
}) {
  const t = messages(locale).beta.sources;
  type Signal = keyof typeof t.signals;
  type Form = keyof typeof t.forms;
  type Status = keyof typeof t.statuses;
  const notes: Partial<Record<Signal, Record<Locale, string>>> = tracker.capability_notes;
  const name = trackerText(tracker.name);

  return (
    <section className="db-panel" id={`source-${tracker.id}`} aria-labelledby={`source-title-${tracker.id}`}>
      <h3 className="visually-hidden" id={`source-title-${tracker.id}`}>
        {name}
      </h3>
      <p className="db-form">{brand(t.forms[tracker.form as Form])}</p>
      <div className="db-panel-grid">
        <TableCard
          caption={brand(format(t.caption, { name }))}
          head={[t.signal, t.availability]}
          scroll={false}
          rows={(Object.keys(t.signals) as Signal[]).map((signal) => {
            const status = tracker.capabilities[signal] as Status;
            const note = notes[signal]?.[locale];
            return [
              t.signals[signal],
              <>
                <span className="db-status">
                  <span className={`dx-dot ${STATUS_DOTS[status]}`} aria-hidden="true" />
                  {t.statuses[status]}
                </span>
                {note && <span className="db-signal-note">{trackerText(note)}</span>}
              </>,
            ];
          })}
        />
        {tracker.limits[locale].length > 0 && (
          <div className="db-limits">
            <h4>{t.limits}</h4>
            <ul>
              {tracker.limits[locale].map((limit) => (
                <li key={limit}>{trackerText(limit)}</li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </section>
  );
}

function TrackerSources({ locale }: { locale: Locale }) {
  const t = messages(locale).beta.sources;
  return (
    <Card className="db-rise db-sources dx-wide">
      <p className="dx-card-text">{brand(t.sourceInfo)}</p>
      <fieldset className="db-fieldset">
        <legend className="visually-hidden">{t.title}</legend>
        <div className="db-picker">
          {trackerData.trackers.map((tracker, index) => (
            <div className="db-choice" key={tracker.id}>
              <div className="db-option">
                <input
                  id={`pick-${tracker.id}`}
                  type="radio"
                  name="beta-source"
                  value={tracker.id}
                  defaultChecked={index === 0}
                  aria-controls={`source-${tracker.id}`}
                />
                <label htmlFor={`pick-${tracker.id}`}>{trackerText(tracker.name)}</label>
              </div>
              <TrackerPanel tracker={tracker} locale={locale} />
            </div>
          ))}
        </div>
      </fieldset>
      <p className="db-recovery">
        <Icon name="info" />
        <span>
          {brand(t.recovery)} {t.connections}
          <a className="db-link" href={ownPath(locale, '/about#partnerships')}>
            {t.partnerships} <Icon name="right" />
          </a>
        </span>
      </p>
    </Card>
  );
}

export function DirectionBeta({
  locale,
  open,
  testflightUrl,
}: {
  locale: Locale;
  open: boolean;
  testflightUrl: string | null;
}) {
  const { beta: t, landing, footer } = messages(locale);
  const joinUrl = joinLink(open, testflightUrl);
  const waitlist = WAITLIST_OPEN && !joinUrl;
  // A German page is linked only once its file is published; until then the English page.
  const supportPage = localePath(locale, '/support');
  const supportEmail = SUPPORT_EMAIL ?? 'support@ryftlab.de';

  return (
    <div className="db-page">
      <DirectionNav
        home={homes[locale]}
        locale={locale}
        open={Boolean(joinUrl)}
        alternate={ownPath(locale === 'en' ? 'de' : 'en', '/beta')}
      />
      <main className="dx-container db-main" id="main" tabIndex={-1}>
        <header className="db-hero" id={waitlist ? 'waitlist' : undefined}>
          {waitlist ? (
            <Waitlist locale={locale} />
          ) : (
            <PageHeader
              pill={brand(joinUrl ? t.title : landing.betaOpens)}
              dot={joinUrl ? 'recovery' : undefined}
              title={brand(t.heading)}
              lead={brand(joinUrl ? t.lead : t.preLaunch.lead)}
            >
              <div className="dx-row db-actions">
                {joinUrl && (
                  <Button href={joinUrl} arrow>
                    {brand(t.join.testflight)}
                  </Button>
                )}
                <Button href={supportPage} variant="secondary">
                  {brand(t.support.title)}
                </Button>
              </div>
            </PageHeader>
          )}
          <Card className="db-rise db-needs">
            <CardTitle as="h2">{brand(t.who.title)}</CardTitle>
            <ul role="list">
              {t.who.items.map((item) => (
                <li key={item}>
                  <span className="db-check">
                    <Icon name="check" />
                  </span>
                  {brand(item)}
                </li>
              ))}
            </ul>
          </Card>
        </header>

        {!waitlist && (
          <BetaSection id="join" title={brand(joinUrl ? t.join.title : t.preLaunch.joinTitle)}>
            {joinUrl ? (
              <JoinSteps locale={locale} />
            ) : (
              <Card className="db-rise db-before dx-wide">
                <p className="dx-body">{brand(t.join.opens)}</p>
                <p className="dx-body">{brand(t.preLaunch.joinBody)}</p>
              </Card>
            )}
          </BetaSection>
        )}

        <BetaSection id="sources" title={brand(t.sources.title)}>
          <TrackerSources locale={locale} />
        </BetaSection>

        <div className="db-end">
          <BetaSection id="testers" title={brand(t.testers.title)}>
            <ul className="dx-card-grid db-testers dx-wide" role="list">
              {t.testers.items.map((item, index) => (
                <Card as="li" key={item} className="db-rise db-tile-card">
                  <IconTile name={TESTER_ICONS[index]} />
                  <p className="dx-body">{brand(item)}</p>
                </Card>
              ))}
            </ul>
          </BetaSection>
          <div className="db-resources">
            <Card className="db-rise">
              <CardTitle as="h2">{brand(t.support.title)}</CardTitle>
              <a className="db-link" href={supportPage}>
                {brand(t.support.page)} <Icon name="right" />
              </a>
              <a className="db-link" href={`mailto:${supportEmail}`}>
                {supportEmail}
              </a>
            </Card>
            <Card className="db-rise">
              <CardTitle as="h2">{brand(footer.privacy)}</CardTitle>
              <p className="dx-card-text">{brand(t.privacy)}</p>
              <a className="db-link" href={localePath(locale, '/privacy')}>
                {brand(t.privacyLink)} <Icon name="right" />
              </a>
            </Card>
          </div>
          <p className="db-wellness">{brand(t.wellness)}</p>
        </div>
      </main>
      <DirectionFooter locale={locale} />
    </div>
  );
}
