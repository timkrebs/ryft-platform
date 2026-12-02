import { PageShell } from '@/components/chrome';
import { Label, SampleNote } from '@/components/ui';
import { format, localePath, messages, type Locale } from '@/lib/i18n';
import styles from './Home.module.css';

const SCORES = {
  readiness: { value: '84', unit: '/ 100', bars: [36, 49, 40, 65, 81, 67, 88] },
  recovery: { value: '82', unit: '/ 100', bars: [38, 55, 49, 58, 76, 60, 85] },
  strain: { value: '12.4', unit: '/ 21', bars: [43, 65, 58, 82, 49, 34, 62] },
  sleep: { value: '7:48', unit: 'h', bars: [56, 64, 50, 72, 69, 79, 85] },
};
const SCORE_IDS = ['readiness', 'recovery', 'strain', 'sleep'] as const;

export function HomePage({ locale }: { locale: Locale }) {
  const { home: t, nav } = messages(locale);
  const c = t.redesign;
  const link = (path: string) => localePath(locale, path);
  const beta = link('/beta');
  const science = link('/science');

  return (
    <PageShell locale={locale} path="/" landing>
      <section className={styles.hero} aria-labelledby="hero-title">
        <div className={styles.paper} aria-hidden="true" data-landing-paper>
          <svg width="0" height="0" focusable="false">
            <defs>
              <mask id="paper-grain" className={styles.paperMask} maskContentUnits="objectBoundingBox">
                <image
                  href="/art/paper-grain.webp"
                  width="1"
                  height="1"
                  preserveAspectRatio="xMaxYMid slice"
                />
              </mask>
              <mask id="paper-contours" className={styles.paperMask} maskContentUnits="objectBoundingBox">
                <image
                  href="/art/paper-contours.webp"
                  width="1"
                  height="1"
                  preserveAspectRatio="xMaxYMid slice"
                />
              </mask>
            </defs>
          </svg>
          <div className={styles.paperContours} data-paper-contours />
        </div>
        <div className={styles.heroLayout}>
          <div className={styles.heroCopy}>
            <Label className={styles.label}>{c.heroLabel}</Label>
            <h1 id="hero-title">
              <Title lines={c.titleLines} />
            </h1>
            <p className={styles.lead}>{c.heroLead}</p>
            <div className={styles.actions}>
              <a className={styles.primary} href={beta}>
                {t.hero.primary}
              </a>
              <a className={styles.outline} href="#scores">
                {c.heroAction}
              </a>
            </div>
          </div>
          <ul className={styles.heroFacts}>
            {c.facts.map((fact) => (
              <li key={fact}>{fact}</li>
            ))}
          </ul>
        </div>
      </section>

      <section id="scores" className={styles.section} aria-labelledby="scores-title">
        <div className={styles.frame}>
          <div className={styles.intro}>
            <div>
              <Label className={styles.label}>{t.scores.label}</Label>
              <h2 id="scores-title">
                <Title lines={c.scoresTitle} />
              </h2>
            </div>
            <p>{c.scoresIntro}</p>
          </div>
          <ScoreExplorer locale={locale} />
          <SampleNote>
            {c.scoresNote} {t.scores.disclaimer}
          </SampleNote>
        </div>
      </section>

      <section id="features" className={styles.features} aria-labelledby="features-title">
        <div className={styles.frame}>
          <div className={styles.intro}>
            <div>
              <Label className={styles.label}>{c.featuresLabel}</Label>
              <h2 id="features-title">
                <Title lines={c.featuresTitle} />
              </h2>
            </div>
            <p>{c.featuresIntro}</p>
          </div>
          <FeatureCards locale={locale} />
          <SampleNote>{c.featuresNote}</SampleNote>
        </div>
      </section>

      <section id="how" className={styles.section} aria-labelledby="how-title">
        <div className={styles.split}>
          <div>
            <Label className={styles.label}>{t.how.label}</Label>
            <h2 id="how-title">
              <Title lines={c.howTitle} />
            </h2>
            <p>{c.howIntro}</p>
          </div>
          <div className={styles.disclosures}>
            {t.how.steps.map((step, index) => (
              <details key={step.title} name="setup-step" open={index === 0}>
                <summary>
                  <span className={styles.step} aria-hidden="true">
                    0{index + 1}
                  </span>
                  <span>{c.howSteps[index]}</span>
                </summary>
                <p>{step.body}</p>
              </details>
            ))}
          </div>
        </div>
      </section>

      <section id="science" className={styles.frame} aria-labelledby="science-title">
        <div className={styles.science}>
          {/* eslint-disable-next-line @next/next/no-img-element -- Pre-rendered local artwork. */}
          <img src="/art/wave.webp" width={1280} height={853} alt="" loading="lazy" decoding="async" />
          <div>
            <Label className={styles.label}>{nav.science}</Label>
            <h2 id="science-title">
              <Title lines={c.scienceTitle} />
            </h2>
            <p>{c.scienceIntro}</p>
            <a className={styles.outline} href={science}>
              {c.scienceLink}
            </a>
          </div>
        </div>
        <div className={styles.privacy} id="privacy">
          <div>
            <Label className={styles.label}>{t.privacy.label}</Label>
            <h3>{c.privacyTitle}</h3>
          </div>
          <p>{c.privacyIntro}</p>
          <a className={styles.textLink} href={link('/privacy')}>
            {t.privacy.link}
          </a>
        </div>
        <div className={styles.disclosures}>
          <details id="principles">
            <summary>{t.principles.title}</summary>
            <dl className={styles.principles}>
              {t.principles.items.map(({ title, body }) => (
                <div key={title}>
                  <dt>{title}</dt>
                  <dd>{body}</dd>
                </div>
              ))}
            </dl>
          </details>
          <details>
            <summary>{t.privacy.title}</summary>
            <dl className={styles.principles}>
              {t.privacy.items.map(({ title, body }) => (
                <div key={title}>
                  <dt>{title}</dt>
                  <dd>{body}</dd>
                </div>
              ))}
            </dl>
          </details>
        </div>
      </section>

      <section id="faq" className={styles.section} aria-labelledby="faq-title">
        <div className={styles.split}>
          <div>
            <Label className={styles.label}>{t.faq.label}</Label>
            <h2 id="faq-title">{c.faqTitle}</h2>
            <p>{c.faqIntro}</p>
          </div>
          <div className={styles.disclosures}>
            {t.faq.items.map(({ q, a }) => (
              <details key={q}>
                <summary>{q}</summary>
                <p>{a}</p>
              </details>
            ))}
          </div>
        </div>
      </section>

      <section className={styles.closing} aria-labelledby="cta-title">
        <Label className={styles.label}>{c.betaLabel}</Label>
        <h2 id="cta-title">{c.betaTitle}</h2>
        <p>{c.betaIntro}</p>
        <a className={styles.primary} href={beta}>
          {t.cta.button}
        </a>
      </section>
    </PageShell>
  );
}

function Title({ lines }: { lines: string[] }) {
  return (
    <>
      {lines[0]}
      <br />
      {lines[1]}
    </>
  );
}

function ScoreExplorer({ locale }: { locale: Locale }) {
  const { scores: t, redesign: c } = messages(locale).home;
  const notes = {
    readiness: c.scoreHigh,
    recovery: c.scoreHigh,
    strain: c.scoreModerate,
    sleep: c.scoreAsleep,
  };
  return (
    <fieldset className={styles.scoreExplorer}>
      <legend className="visually-hidden">{c.scoresLabel}</legend>
      {SCORE_IDS.map((id) => (
        <input
          key={id}
          className={styles.scoreChoice}
          type="radio"
          name="home-score"
          id={'score-choice-' + id}
          data-score={id}
          aria-controls={'score-panel-' + id}
          defaultChecked={id === 'readiness'}
        />
      ))}
      <div className={styles.scoreGrid}>
        {SCORE_IDS.map((id) => {
          const { value, unit, bars } = SCORES[id];
          return (
            <label
              key={id}
              id={'score-' + id}
              className={styles.score}
              data-score={id}
              htmlFor={'score-choice-' + id}
            >
              <span className={styles.scoreName}>{t.items[id].name}</span>
              <span className={styles.scoreValue}>
                {value}
                <small>{unit}</small>
              </span>
              <span className={styles.scoreNote}>{notes[id]}</span>
              <Bars values={bars} className={styles.spark} />
            </label>
          );
        })}
      </div>
      {SCORE_IDS.map((id) => {
        const score = t.items[id];
        return (
          <section
            key={id}
            id={'score-panel-' + id}
            className={styles.scorePanel}
            data-panel={id}
            aria-label={score.name}
          >
            <div className={styles.scoreDetail}>
              <h3>{score.measures}</h3>
              <a className={styles.textLink} href={localePath(locale, '/science') + '#' + id}>
                {format(c.formula, { name: score.name })}
              </a>
            </div>
            <details className={styles.formula}>
              <summary>{c.scoreDetails}</summary>
              <div className={styles.formulaBody}>
                <div>
                  <h4>{t.inputs}</h4>
                  <ul>
                    {score.inputs.map(([input, weight]) => (
                      <li key={input}>
                        <span>{input}</span>
                        <span>{weight}</span>
                      </li>
                    ))}
                  </ul>
                  {score.note && <p>{score.note}</p>}
                </div>
                <div>
                  <h4>{t.bands}</h4>
                  <dl>
                    {score.bands.map(([range, description]) => (
                      <div key={range}>
                        <dt>{range}</dt>
                        <dd>{description}</dd>
                      </div>
                    ))}
                  </dl>
                </div>
              </div>
            </details>
          </section>
        );
      })}
    </fieldset>
  );
}

function Bars({ values, className }: { values: number[]; className: string }) {
  return (
    <svg
      className={className}
      viewBox="0 0 70 40"
      preserveAspectRatio="none"
      aria-hidden="true"
      focusable="false"
    >
      {values.map((value, index) => (
        <rect key={index} x={index * 10} y={40 - value * 0.4} width="6" height={value * 0.4} rx="1" />
      ))}
    </svg>
  );
}

function FeatureCards({ locale }: { locale: Locale }) {
  const { features: t, redesign: c } = messages(locale).home;
  const set = t.train.sample;
  const j = t.journal;
  return (
    <div className={styles.featureGrid}>
      <article className={styles.feature} data-feature="train">
        <div className={styles.featureVisual} aria-hidden="true">
          <div className={styles.mini}>
            <div className={styles.sampleHeading}>
              <span>{set.exercise}</span>
              <span>{c.sampleSets}</span>
            </div>
            <div className={styles.sampleRow}>
              <span>{set.set}</span>
              <span>{set.kg}</span>
              <span>{set.reps}</span>
            </div>
            {[1, 2, 3].map((n) => (
              <div className={styles.sampleRow} key={n}>
                <span>0{n}</span>
                <span>80 kg</span>
                <span>5</span>
              </div>
            ))}
          </div>
        </div>
        <div className={styles.featureCopy}>
          <h3>{t.train.title}</h3>
          <p>{t.train.body}</p>
        </div>
      </article>
      <article className={styles.feature} data-feature="journal">
        <div className={styles.featureVisual} aria-hidden="true">
          <div className={styles.mini}>
            <div className={styles.sampleHeading}>
              <span>{j.card}</span>
              <span>{j.behavior}</span>
            </div>
            <p className={styles.sampleNumber}>
              −8.4 <small>{c.samplePoints}</small>
            </p>
            <p className={styles.sampleDescription}>{c.sampleRecovery}</p>
            <div className={styles.interval}>
              <span />
            </div>
            <div className={styles.sampleScale}>
              <span>−12.1</span>
              <span>−4.6</span>
            </div>
          </div>
        </div>
        <div className={styles.featureCopy}>
          <h3>{j.title}</h3>
          <p>{j.body}</p>
        </div>
      </article>
      <article className={styles.feature} data-feature="insights">
        <div className={styles.featureVisual} aria-hidden="true">
          <div className={styles.mini}>
            <div className={styles.sampleHeading}>
              <span>{c.sampleHrv}</span>
              <span>{c.sampleDays}</span>
            </div>
            <p className={styles.sampleNumber}>
              58 <small>{c.sampleHrvUnit}</small>
            </p>
            <Bars values={[32, 39, 35, 50, 45, 62, 83]} className={styles.miniBars} />
            <div className={styles.sampleScale}>
              <span>{c.sampleFirstDay}</span>
              <span>{c.sampleLastDay}</span>
            </div>
          </div>
        </div>
        <div className={styles.featureCopy}>
          <h3>{t.insights.title}</h3>
          <p>{t.insights.body}</p>
        </div>
      </article>
    </div>
  );
}
