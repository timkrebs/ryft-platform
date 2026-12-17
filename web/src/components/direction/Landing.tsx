import type { ReactNode } from 'react';
import { messages } from '@/lib/i18n';
import { BETA_OPEN } from '@/lib/site';
import { FAQ_QUESTIONS, brand } from './copy';
import { Icon, type IconName } from './Icon';
import { Button, Card, CardText, CardTitle, IconTile, Pill } from './Parts';
import { Picture } from './Picture';

// The sections of the landing page (web D33 steps 4–5): server components with CSS motion. The page
// is /preview until the switch, then `/`. The copy is the site's own (`messages/en.json`), with the name in
// capitals; docs/work/2026-12-16-direction-landing/review.md lists every line that is not. Styles:
// src/styles/direction-landing.css.
const t = messages('en');

/** Keep the spaces in the text while giving each word a box for its entrance. */
function Words({ text }: { text: string }) {
  return text.split(/([ \t\n\r]+)/).map((part, i) =>
    i % 2 === 0 ? (
      <span className="dl-word" key={i}>
        {part}
      </span>
    ) : (
      part
    ),
  );
}

/** A headline in the drawn lines: a block per line, a space between them for assistive technology. */
function Lines({ lines }: { lines: readonly string[] }) {
  return lines.map((line, i) => (
    <span key={line}>
      {i > 0 && ' '}
      <span className="dl-line">
        <Words text={line} />
      </span>
    </span>
  ));
}

function SectionHead({
  id,
  pill,
  title,
  lead,
}: {
  id: string;
  pill?: string;
  title: readonly string[];
  lead?: string;
}) {
  return (
    <header className="dl-head">
      <div className="dl-head-title">
        {pill && <Pill>{pill}</Pill>}
        <h2 className="dl-h2" id={id}>
          <Lines lines={title} />
        </h2>
      </div>
      {lead && <p className="dx-lead">{lead}</p>}
    </header>
  );
}

/** Where the join buttons lead, and what they say, before and after the beta opens (as /beta does, at build time). */
// `brand()` on every state: the open state's strings are the live site's, which still write the lower-case name.
export const betaCopy = (open: boolean) => ({
  hero: brand(open ? t.direction.join : t.landing.betaDetails),
  card: brand(open ? t.beta.join.title : t.landing.betaDetails),
  label: brand(open ? t.beta.title : t.landing.betaOpens),
  lead: brand(open ? t.home.redesign.betaIntro : t.landing.betaLeadSoon),
});
const BETA = betaCopy(BETA_OPEN);

export function Hero() {
  const r = t.home.redesign;
  return (
    <section className="dl-hero" aria-labelledby="hero-title">
      <div className="dl-hero-text">
        <Pill dot="recovery">{r.heroLabel}</Pill>
        <h1 className="dl-display" id="hero-title">
          <Lines lines={r.titleLines} />
        </h1>
        <p className="dx-lead dl-hero-lead">{brand(r.heroLead)}</p>
        <div className="dx-row dl-hero-actions">
          <Button href="/beta">{BETA.hero}</Button>
          <Button href="#scores" variant="secondary">
            {r.heroAction}
          </Button>
        </div>
        <ul className="dl-facts">
          {r.facts.map((fact) => (
            <li key={fact}>{fact}</li>
          ))}
        </ul>
      </div>
      <div className="dl-stage">
        <div className="dl-phone dl-phone-front">
          <Picture id="today" alt={t.landing.alt.today} sizes="330px" className="dl-shot" priority />
        </div>
        <div className="dl-phone dl-phone-back">
          <Picture id="sleep" alt={t.landing.alt.sleep} sizes="330px" className="dl-shot" />
        </div>
      </div>
    </section>
  );
}

// The sample values the cards draw (illustrative, and said to be: "Illustrative data."). The ring is the value's
// share of its range; every number it shows is in the text next to it.
const RING_RADIUS = 16;
const RING_LENGTH = 2 * Math.PI * RING_RADIUS;

const SCORES = [
  { id: 'readiness', value: '78', unit: '', share: 0.78 },
  { id: 'recovery', value: '82', unit: '', share: 0.82 },
  { id: 'sleep', value: '91', unit: '%', share: 0.91 },
  { id: 'strain', value: '12.4', unit: '', share: 12.4 / 21 },
] as const;

function Ring({ id, share }: { id: (typeof SCORES)[number]['id']; share: number }) {
  const arc = (share * RING_LENGTH).toFixed(2);
  return (
    <svg className="dl-ring" width={40} height={40} viewBox="0 0 40 40" aria-hidden="true" focusable="false">
      <circle className="dl-ring-track" cx={20} cy={20} r={RING_RADIUS} fill="none" strokeWidth={5} />
      <circle
        className={`dl-ring-arc dl-ring-${id}`}
        cx={20}
        cy={20}
        r={RING_RADIUS}
        fill="none"
        strokeWidth={5}
        strokeLinecap="round"
        strokeDasharray={`${arc} ${RING_LENGTH.toFixed(2)}`}
        transform="rotate(-90 20 20)"
      />
    </svg>
  );
}

export function Scores() {
  const r = t.home.redesign;
  const s = t.home.scores;
  return (
    <section className="dl-section" id="scores" aria-labelledby="scores-title">
      <SectionHead id="scores-title" title={r.scoresTitle} lead={r.scoresIntro} />
      {/* A scroll area needs a tab stop, so a keyboard can reach the cards that scroll off on a phone. */}
      <div className="dl-scores-scroll" role="region" aria-label={t.landing.scoreList} tabIndex={0}>
        <ul className="dl-scores">
          {SCORES.map(({ id, value, unit, share }) => {
            const item = s.items[id];
            return (
              <Card as="li" key={id} className="dl-score">
                <div className="dl-score-top">
                  <Ring id={id} share={share} />
                  <div>
                    <h3 className="dl-score-name">{item.name}</h3>
                    <p className="dl-score-range">{item.range}</p>
                  </div>
                </div>
                <p className="dl-score-value">
                  <span className="dl-score-number">{value}</span>
                  {unit && <span className="dl-score-unit">{unit}</span>}
                </p>
                <p className="dl-score-measures">{item.measures}</p>
                <dl className="dl-inputs">
                  {item.inputs.map(([label, weight]) => (
                    <div key={label}>
                      <dt>{label}</dt>
                      <dd>{weight}</dd>
                    </div>
                  ))}
                </dl>
                <a className="dl-score-link" href={`/preview/science#${id}`}>
                  <span>
                    {s.more}
                    <span className="visually-hidden">: {item.name}</span>
                  </span>
                  <Icon name="right" />
                </a>
              </Card>
            );
          })}
        </ul>
      </div>
      <p className="dl-note">
        {r.scoresNote} {brand(s.disclaimer)}
      </p>
    </section>
  );
}

function Trend() {
  // Seven sample days, Mon to Sun, in a 220 × 72 box (higher is up).
  const points: [number, number][] = [
    [0, 52],
    [37, 42],
    [73, 47],
    [110, 30],
    [147, 35],
    [183, 20],
    [220, 8],
  ];
  const line = points.map(([x, y]) => `${x},${y}`).join(' ');
  return (
    <svg
      className="dl-trend"
      viewBox="0 0 220 72"
      preserveAspectRatio="none"
      aria-hidden="true"
      focusable="false"
    >
      <mask id="dl-trend-reveal" maskUnits="userSpaceOnUse" x="-4" y="-4" width="228" height="80">
        <rect className="dl-trend-reveal" x="-4" y="-4" width="228" height="80" />
      </mask>
      <polygon className="dl-trend-area" points={`${line} 220,72 0,72`} />
      <polyline className="dl-trend-line" points={line} fill="none" mask="url(#dl-trend-reveal)" />
    </svg>
  );
}

export function InTheApp() {
  const r = t.home.redesign;
  const f = t.home.features;
  const l = t.landing;
  return (
    <section className="dl-section" id="app" aria-labelledby="app-title">
      <SectionHead id="app-title" pill={r.featuresLabel} title={r.featuresTitle} lead={r.featuresIntro} />
      <div className="dl-app">
        <Card className="dl-train">
          <CardTitle>{f.train.title}</CardTitle>
          <CardText>{brand(f.train.body)}</CardText>
          <div className="dl-train-art">
            <Picture
              id="train-card"
              alt={l.alt.train}
              sizes="(max-width: 639px) 280px, 365px"
              className="dl-train-shot"
            />
          </div>
        </Card>

        <Card className="dl-feature">
          <div className="dl-feature-text">
            <CardTitle>{f.journal.title}</CardTitle>
            <CardText>{brand(f.journal.body)}</CardText>
          </div>
          <div className="dl-panel">
            <p className="dl-panel-row">
              <span className="dl-panel-label">{f.journal.behavior}</span>
              <span className="dl-panel-meta">{f.journal.card}</span>
            </p>
            <p className="dl-panel-big">
              <span className="dl-panel-number">−14</span>{' '}
              <span className="dl-panel-unit">{r.samplePoints}</span>
            </p>
            <p className="dl-panel-meta">{r.sampleRecovery}</p>
            <div className="dl-bars">
              <p className="dl-panel-row">
                <span>{l.journalWith}</span>
                <span className="dl-panel-figure">61</span>
              </p>
              <div className="dl-bar" aria-hidden="true">
                <div className="dl-bar-fill dl-bar-strain dl-w-61" />
              </div>
              <p className="dl-panel-row">
                <span>{l.journalWithout}</span>
                <span className="dl-panel-figure">75</span>
              </p>
              <div className="dl-bar" aria-hidden="true">
                <div className="dl-bar-fill dl-bar-recovery dl-w-75" />
              </div>
            </div>
          </div>
        </Card>

        <Card className="dl-feature">
          <div className="dl-feature-text">
            <CardTitle>{f.insights.title}</CardTitle>
            <CardText>{brand(f.insights.body)}</CardText>
          </div>
          <div className="dl-panel">
            <p className="dl-panel-row">
              <span className="dl-panel-label">{r.sampleHrv}</span>
              <span className="dl-panel-meta">{r.sampleDays}</span>
            </p>
            <p className="dl-panel-big">
              <span className="dl-panel-number">68</span>{' '}
              <span className="dl-panel-unit">{r.sampleHrvUnit}</span>
            </p>
            <Trend />
            <p className="dl-panel-row dl-panel-meta">
              <span>{r.sampleFirstDay}</span>
              <span>{r.sampleLastDay}</span>
            </p>
          </div>
        </Card>
      </div>
      <p className="dl-note">{r.featuresNote}</p>
    </section>
  );
}

const STEP_ICONS: IconName[] = ['watch', 'link', 'sun'];

export function HowItWorks() {
  const r = t.home.redesign;
  return (
    <section className="dl-section" id="how" aria-labelledby="how-title">
      <SectionHead id="how-title" title={r.howTitle} lead={r.howIntro} />
      <ol className="dl-grid-3">
        {r.howSteps.map((title, i) => (
          <Card as="li" size="md" key={title} className="dl-step">
            <div className="dl-step-top">
              <IconTile name={STEP_ICONS[i]!} />
              <span className="dl-step-number" aria-hidden="true">
                {String(i + 1).padStart(2, '0')}
              </span>
            </div>
            <CardTitle>{title}</CardTitle>
            <CardText>{t.landing.howBodies[i]!}</CardText>
          </Card>
        ))}
      </ol>
    </section>
  );
}

export function Science() {
  const r = t.home.redesign;
  const recovery = t.home.scores.items.recovery;
  return (
    <section className="dl-section" aria-labelledby="science-title">
      <div className="dl-science">
        <div className="dl-science-text">
          <Pill>{t.science.label}</Pill>
          <h2 className="dl-h2-dark" id="science-title">
            <Lines lines={r.scienceTitle} />
          </h2>
          <p className="dl-science-lead">{r.scienceIntro}</p>
          <Button href="/preview/science" arrow>
            {r.scienceLink}
          </Button>
        </div>
        <div className="dl-science-panel">
          <h3 className="dl-science-name">{recovery.name}</h3>
          <p className="dl-science-sub">{t.landing.inputsAndWeights}</p>
          <ul className="dl-weights">
            {recovery.inputs.map(([label, weight]) => (
              <li key={label}>
                <p className="dl-panel-row">
                  <span>{label}</span>
                  <span className="dl-panel-figure">{weight}</span>
                </p>
                <div className="dl-bar dl-bar-dark" aria-hidden="true">
                  <div className={`dl-bar-fill dl-bar-volt dl-w-${Number.parseInt(weight, 10)}`} />
                </div>
              </li>
            ))}
          </ul>
          <p className="dl-science-note">{recovery.note}</p>
        </div>
      </div>
    </section>
  );
}

const PRIVACY: { icon: IconName; item: number; body?: string }[] = [
  { icon: 'shield', item: 0 },
  { icon: 'download', item: 3, body: t.landing.privacyExport },
  { icon: 'lock', item: 2 },
];

export function Privacy() {
  const r = t.home.redesign;
  const items = t.home.privacy.items;
  return (
    <section className="dl-section" id="privacy" aria-labelledby="privacy-title">
      <SectionHead id="privacy-title" title={[r.privacyTitle]} />
      <ul className="dl-grid-3">
        {PRIVACY.map(({ icon, item, body }) => (
          <Card as="li" size="md" key={item} className="dl-step">
            <IconTile name={icon} />
            <CardTitle>{items[item]!.title}</CardTitle>
            <CardText>{brand(body ?? items[item]!.body)}</CardText>
          </Card>
        ))}
      </ul>
    </section>
  );
}

export function Faq() {
  const r = t.home.redesign;
  const items = FAQ_QUESTIONS.map((q) => {
    const item = t.home.faq.items.find((i) => brand(i.q) === q);
    if (!item) throw new Error(`landing: no FAQ item "${q}" in messages/en.json`);
    return item;
  });
  return (
    <section className="dl-section dl-faq" id="faq" aria-labelledby="faq-title">
      <SectionHead id="faq-title" title={[r.faqTitle]} lead={brand(r.faqIntro)} />
      <div className="dl-faq-list">
        {items.map((item, i) => (
          <details className="dl-faq-item" key={item.q} open={i === 0}>
            <summary>
              <span>{brand(item.q)}</span>
              <span className="dl-faq-mark" aria-hidden="true" />
            </summary>
            <p className="dl-faq-answer">{brand(item.a)}</p>
          </details>
        ))}
      </div>
    </section>
  );
}

export function BetaCard() {
  const r = t.home.redesign;
  return (
    <section className="dl-section" id="beta" aria-labelledby="beta-title">
      <Card volt className="dl-beta">
        <div className="dl-beta-text">
          <Pill tone="dark">{BETA.label}</Pill>
          <h2 className="dl-cta" id="beta-title">
            <Words text={r.betaTitle} />
          </h2>
          <p className="dl-beta-lead">{BETA.lead}</p>
          <Button href="/beta" variant="dark" arrow>
            {BETA.card}
          </Button>
        </div>
        <div className="dl-beta-art">
          <div className="dl-phone">
            <Picture id="health" alt={t.landing.alt.health} sizes="330px" className="dl-shot" />
          </div>
        </div>
      </Card>
    </section>
  );
}

/** The page: sections in the drawn order inside `main`. */
export function Landing(): ReactNode {
  return (
    <>
      <Hero />
      <Scores />
      <InTheApp />
      <HowItWorks />
      <Science />
      <Privacy />
      <Faq />
      <BetaCard />
    </>
  );
}
