import { Fragment } from 'react';
import { localePath, type Locale } from '@/lib/i18n';
import { BETA_OPEN, WAITLIST_OPEN } from '@/lib/site';
import photos from '../../../config/direction-landing.json';
import { brand } from './copy';
import { Icon } from './Icon';
import { betaCopy, landingCopy, type LandingCopy } from './landing-copy';
import { Button } from './Parts';
import { Picture } from './Picture';

export { betaCopy };

// The device derivatives come from scripts/direction-today.mjs.
const images = { ...photos, 'today-pro': { width: 960, height: 1963, widths: [320, 640, 960] } };
function Photo({ id, alt, sizes }: { id: keyof typeof images; alt: string; sizes: string }) {
  const { width, height, widths } = images[id];
  const srcSet = (ext: string) => widths.map((w) => `/studio/${id}-${w}.${ext} ${w}w`).join(', ');
  return (
    <picture>
      {(id === 'dawn' || (id === 'stride' && WAITLIST_OPEN)) &&
        (['avif', 'webp'] as const).map((ext) => (
          <source
            key={ext}
            media="(max-width: 759px)"
            sizes="100vw"
            width={1200}
            height={1500}
            type={'image/' + ext}
            srcSet={photos[`${id}-portrait`].widths
              .map((w) => `/studio/${id}-portrait-${w}.${ext} ${w}w`)
              .join(', ')}
          />
        ))}
      <source type="image/avif" srcSet={srcSet('avif')} sizes={sizes} />
      <img
        alt={alt}
        width={width}
        height={height}
        sizes={sizes}
        srcSet={srcSet('webp')}
        src={`/studio/${id}-${widths[Math.floor(widths.length / 2)]}.webp`}
        {...(id === 'dawn' || id === 'today-pro'
          ? {
              loading: 'eager' as const,
              fetchPriority: id === 'dawn' ? ('high' as const) : ('low' as const),
            }
          : { loading: 'lazy' as const, decoding: 'async' as const })}
      />
    </picture>
  );
}

type Content = { copy: LandingCopy };

// The four rows and segment positions follow the supplied Today and Sleep exports.
const segments = [
  [2, 0, 6],
  [3, 6, 8],
  [2, 14, 6],
  [1, 20, 6],
  [2, 26, 6],
  [3, 32, 8],
  [2, 40, 6],
  [1, 46, 6],
  [0, 52, 2],
  [2, 54, 6],
  [3, 60, 6],
  [2, 66, 6],
  [1, 72, 6],
  [0, 78, 2],
  [2, 80, 4],
  [1, 84, 4],
];

function PulseBars() {
  return (
    <svg className="dl-hrv" viewBox="0 0 280 72" aria-hidden="true">
      {[11, 21, 15, 28, 21, 38, 33, 19, 29, 44, 32, 47, 37, 55, 43, 59, 48, 70].map((h, i) => (
        <rect key={i} x={i * 16} y={72 - h} width={8} height={h} rx={4} />
      ))}
    </svg>
  );
}

function SleepChart({ copy: c }: Content) {
  return (
    <>
      <div className="dl-timeline">
        <div>
          {c.stages.map((name) => (
            <span key={name}>{name}</span>
          ))}
        </div>
        <svg viewBox="0 0 264 100" preserveAspectRatio="none" aria-hidden="true">
          {segments.map(([row, x, w], i) => (
            <g key={x}>
              {i > 0 && (
                <path
                  d={`M${3 * x},${12 + 25 * segments[i - 1][0]} V${12 + 25 * row}`}
                  strokeDasharray="2 2"
                />
              )}
              <rect
                className={'dl-phase-' + row}
                x={x * 3}
                y={9 + 25 * row}
                width={w * 3}
                height={6}
                rx={3}
              />
            </g>
          ))}
        </svg>
      </div>
      <div className="dl-axis">
        23:38 <span>03:00</span> 07:10
      </div>
    </>
  );
}

function ScoreArt({ id, copy: c }: Content & { id: keyof LandingCopy['scores'] }) {
  const [label, value] = c.scores[id];
  return (
    <div className={'dl-art dl-art-' + id}>
      <h3>{label}</h3>
      <strong>{value}</strong>
      {id === 'recovery' ? (
        <>
          <PulseBars />
          <div>HRV 68 ms · +9% {c.week}</div>
        </>
      ) : id === 'strain' ? (
        <>
          <svg className="dl-gauge" viewBox="0 0 420 48" aria-hidden="true">
            <rect x="0" y="18" width="420" height="12" rx="6" />
            <rect x="244" y="12" width="80" height="24" rx="12" />
            <circle cx="248" cy="24" r="13" strokeWidth="5" />
          </svg>
          <div className="dl-axis">
            0 <b>{c.target}</b> 21
          </div>
        </>
      ) : (
        <>
          <span>{c.duration}</span>
          <SleepChart copy={c} />
        </>
      )}
    </div>
  );
}

const chapters = [
  ['how', '07:10'],
  ['journal', '12:30'],
  ['workout', '18:00'],
  ['night', '23:38'],
] as const;

// `hours` are decorative copies of times the page already shows (the sleep chart's axis). The morning stage
// crosses them with the real time while it scrolls; without scroll-driven animation they are not shown.
function Chapter({
  copy,
  index,
  hours,
}: {
  copy: LandingCopy;
  index: 0 | 1 | 2 | 3;
  hours?: readonly string[];
}) {
  const time = chapters[index][1];
  return (
    <div className="dl-time">
      <time dateTime={time}>{time}</time>
      {hours && (
        <span className="dl-hours" aria-hidden="true">
          {hours.map((hour) => (
            <span key={hour}>{hour}</span>
          ))}
        </span>
      )}
      <span>{copy.chapters[index]}</span>
    </div>
  );
}

// The morning's three sample rings, drawn from 12 o'clock. The offset of each arc (pathLength 100) is 100 minus
// the share it shows: Recovery 82 %, Sleep 91 %, Strain 12.4 of the 0–21 scale (59 %). Labels and values are the
// page's own, `scores`.
const nightHours = ['23:38', '03:00'] as const;
const rings = [
  ['recovery', 18],
  ['sleep', 9],
  ['strain', 41],
] as const;

function MorningRings({ copy: c }: Content) {
  return (
    <div className="dl-rings">
      {rings.map(([id, offset]) => (
        <div key={id} className={'dl-ring dl-ring-' + id}>
          <svg viewBox="0 0 100 100" aria-hidden="true">
            <g transform="rotate(-90 50 50)">
              <circle className="dl-ring-track" cx="50" cy="50" r="42" />
              <circle
                className="dl-ring-arc"
                cx="50"
                cy="50"
                r="42"
                pathLength="100"
                strokeDasharray="100"
                strokeDashoffset={offset}
              />
            </g>
          </svg>
          <div className="dl-ring-text">
            <span>{c.scores[id][0]}</span>
            <b>{c.scores[id][1]}</b>
          </div>
        </div>
      ))}
      <small>{c.sample}</small>
    </div>
  );
}

function Scores({ copy: c }: Content) {
  const scores = Object.keys(c.scores) as (keyof typeof c.scores)[];
  return (
    <section id="how" className="dl-how">
      <div className="dl-runner">
        <div className="dl-morning">
          <div className="dl-sky" aria-hidden="true" />
          <div className="dl-glow" aria-hidden="true" />
          <Chapter index={0} copy={c} hours={nightHours} />
          <h2>{c.how}</h2>
          <p>{c.howBody}</p>
          <MorningRings copy={c} />
        </div>
      </div>
      <fieldset id="scores">
        <legend>{c.choose}</legend>
        <div className="dl-options">
          {scores.map((id, i) => (
            <Fragment key={id}>
              <input type="radio" name="score" id={id} defaultChecked={!i} aria-controls={id + '-panel'} />
              <label htmlFor={id}>{c.scores[id][0]}</label>
            </Fragment>
          ))}
        </div>
        <div className="dl-panels">
          {scores.map((id) => (
            <div key={id} id={id + '-panel'} className="dl-score-panel">
              <ScoreArt id={id} copy={c} />
              <div className="dl-interpretation">
                <p>{c.scores[id][2]}</p>
                <a href={'/science#' + id}>
                  {c.formula}
                  <Icon name="right" />
                </a>
              </div>
            </div>
          ))}
        </div>
        <small>{c.wellness}</small>
      </fieldset>
    </section>
  );
}

function Day({ copy: c }: Content) {
  return (
    <>
      <section id="journal" className="dl-journal">
        <div className="dl-photo">
          <Photo id="walk" alt={c.walk} sizes="(max-width:759px) 100vw, 52vw" />
        </div>
        <div>
          <Chapter copy={c} index={1} />
          <h2>{c.journal}</h2>
          <p>{c.patterns}</p>
          <figure className="dl-log">
            {c.groups.map((group) => (
              <div key={group} className="dl-days">
                <span>{group}</span>
                {Array.from({ length: 5 }, (_, i) => (
                  <i key={i} aria-hidden="true" />
                ))}
                <b>{c.days}</b>
              </div>
            ))}
            <figcaption>{c.compare}</figcaption>
          </figure>
        </div>
      </section>
      <section id="workout" className="dl-lift">
        <div className="dl-training">
          <div className="dl-photo">
            <Photo id="strength" alt={c.hands} sizes="(max-width:759px) 100vw, 60vw" />
          </div>
          <Picture id="train-card" sizes="(max-width:759px) 74vw, 390px" className="dl-bench" alt={c.bench} />
        </div>
        <div>
          <Chapter copy={c} index={2} />
          <h2>{c.strength}</h2>
          <p>{c.lift}</p>
          <figure className="dl-effort">
            <figcaption>
              {c.after} <b>{c.scores.strain[1]}</b>
            </figcaption>
            <div className="dl-scale" aria-hidden="true">
              <span />
              <i />
            </div>
            <div className="dl-axis">
              0 <b>{c.target}</b> 21
            </div>
          </figure>
        </div>
      </section>
      <section id="night" className="dl-night">
        <Photo id="sleep" alt={c.room} sizes="100vw" />
        <div>
          <Chapter copy={c} index={3} />
          <h2>{c.night}</h2>
          <p>{c.rest}</p>
        </div>
        <figure className="dl-stages">
          <figcaption>
            {c.scores.sleep[0]} · {c.duration}
          </figcaption>
          {c.stages.map((name, i) => (
            <div key={name}>
              <span>{name}</span>
              <svg viewBox="0 0 100 8" preserveAspectRatio="none" aria-hidden="true">
                <rect className={'dl-phase-' + i} width={[3, 23, 50, 24][i]} height={8} rx="2" />
              </svg>
              <b>{[3, 23, 50, 24][i]}%</b>
            </div>
          ))}
          <small>{c.sample}</small>
        </figure>
      </section>
    </>
  );
}

export function Landing({ locale = 'en' }: { locale?: Locale } = {}) {
  const c = landingCopy[locale];
  const beta = betaCopy(BETA_OPEN, locale);
  return (
    <>
      <section className="dl-hero">
        <div className="dl-intro">
          <h1>
            {c.headline[0]} <em>{c.headline[1]}</em>
          </h1>
          <p>{c.intro}</p>
          <Button href="#scores">
            {c.action}
            <Icon name="down" />
          </Button>
        </div>
        <div className="dl-stage">
          <Photo id="dawn" alt={c.dawn} sizes="100vw" />
          <div className="dl-rail">
            <div className="dl-pin">
              <figure className="dl-device">
                <div className="dl-layers" aria-hidden="true">
                  <div className="dl-window">
                    <div className="dl-sheet" />
                  </div>
                  <div className="dl-offset">
                    <div className="dl-card" />
                  </div>
                </div>
                <Photo
                  id="today-pro"
                  alt={c.todayAlt}
                  sizes="(max-width: 759px) clamp(244px, 71vw, 300px), clamp(173px, min(21vw, 33svh), 312px)"
                />
                <figcaption>{c.previewCaption}</figcaption>
              </figure>
              <div className="dl-face" aria-hidden="true">
                <div className="dl-axis">
                  <b>{c.scores.sleep[0]}</b>
                  {c.bedBy}
                </div>
                <div>
                  <strong>91</strong> <b>%</b> {c.duration}
                </div>
                <SleepChart copy={c} />
              </div>
            </div>
          </div>
          <figure className="dl-callout">
            <figcaption>
              <strong>{c.share}</strong> {c.need}
            </figcaption>
            <div>
              <dl className="dl-times">
                <div>
                  <dt>{c.scores.sleep[0]}</dt>
                  <dd>{c.duration}</dd>
                </div>
                <div>
                  <dt>{c.needLabel}</dt>
                  <dd>{c.needed}</dd>
                </div>
              </dl>
              <div className="dl-balance" aria-hidden="true" />
              <em>{c.shortfall}</em>
            </div>
          </figure>
        </div>
        <nav className="dl-track" aria-label={c.track}>
          {chapters.map(([id, time], i) => (
            <a key={id} href={'#' + id}>
              <time dateTime={time}>{time}</time>
              <span>{c.chapters[i]}</span>
            </a>
          ))}
        </nav>
      </section>
      <Scores copy={c} />
      <Day copy={c} />
      <section className="dl-split dl-science">
        <div>
          <h2>{c.science}</h2>
          <p>{c.missing}</p>
          <a href="/science#recovery">
            {c.formula}
            <Icon name="right" />
          </a>
        </div>
        <figure>
          <figcaption>{c.weights}</figcaption>
          <dl>
            {[45, 25, 25, 5].map((weight, i) => (
              <div key={c.inputs[i]}>
                <dt>{c.inputs[i]}</dt>
                <dd>{weight} %</dd>
                <svg aria-hidden="true" viewBox="0 0 100 1" preserveAspectRatio="none">
                  <rect width={weight} height="1" />
                </svg>
              </div>
            ))}
          </dl>
        </figure>
      </section>
      <section className="dl-split dl-setup">
        <h2>{c.setup}</h2>
        <ol>
          {c.steps.map((step) => (
            <li key={step}>{step}</li>
          ))}
        </ol>
      </section>
      <section id="faq" className="dl-split">
        <h2>{c.faq}</h2>
        <div>
          {c.questions.map(([q, a]) => (
            <details key={q}>
              <summary>
                {q}
                <Icon name="plus" />
              </summary>
              <p>{a}</p>
            </details>
          ))}
          <details id="privacy">
            <summary>
              {c.privacy}
              <Icon name="plus" />
            </summary>
            {c.privacyItems.map(({ title, body }) => (
              <p key={title}>
                {title && <b>{title}. </b>}
                {brand(body)}
              </p>
            ))}
            <a href={localePath(locale, '/privacy')}>{c.policy}</a>
          </details>
        </div>
      </section>
      <section id="beta" className="dl-beta">
        <Photo id="stride" alt={c.runner} sizes="100vw" />
        <div>
          <h2>{c.invitation}</h2>
          <p>{beta.label}</p>
          <p>{beta.lead}</p>
          <Button href={beta.href} arrow>
            {beta.card}
          </Button>
        </div>
      </section>
    </>
  );
}
