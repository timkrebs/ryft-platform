import { Fragment } from 'react';
import { previewDocument } from './Shell';
import type { Locale } from '@/lib/i18n';
import { BETA_OPEN } from '@/lib/site';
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
      {id === 'stride' &&
        (['avif', 'webp'] as const).map((ext) => (
          <source
            key={ext}
            media="(max-width: 759px)"
            sizes="100vw"
            width={1200}
            height={1500}
            type={'image/' + ext}
            srcSet={photos['stride-portrait'].widths
              .map((w) => `/studio/stride-portrait-${w}.${ext} ${w}w`)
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
        {...(id === 'stride' || id === 'today-pro'
          ? {
              loading: 'eager' as const,
              fetchPriority: id === 'stride' ? ('high' as const) : ('low' as const),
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
      )}
    </div>
  );
}

function Scores({ copy: c }: Content) {
  const scores = Object.keys(c.scores) as (keyof typeof c.scores)[];
  return (
    <section id="how" className="dl-how">
      <div>
        <h2>{c.how}</h2>
        <p>{c.howBody}</p>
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
                <a href={'/preview/science#' + id}>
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
      <section className="dl-split dl-lift">
        <div className="dl-training">
          <div className="dl-photo">
            <Photo
              id="strength"
              alt={c.hands}
              sizes="(max-width: 759px) 100vw, (max-width: 1280px) 52vw, 624px"
            />
          </div>{' '}
          <Picture
            id="train-card"
            sizes="(max-width: 759px) 76vw, 420px"
            className="dl-bench"
            alt={c.bench}
          />
        </div>
        <div>
          <h2>{c.strength}</h2>
          <p>{c.lift}</p>
        </div>
      </section>
      <section className="dl-night">
        <Photo id="sleep" alt={c.room} sizes="(max-width: 1280px) 100vw, 1200px" />
        <div>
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
      <section className="dl-split dl-journal">
        <div>
          <h2>{c.journal}</h2>
          <p>{c.patterns}</p>
        </div>
        <div className="dl-photo">
          <div className="dl-log">
            <div>
              <b>{c.log[0]}</b>
              {c.log[1]}
            </div>
            <div>
              {c.log[2]}
              <b>
                <Icon name="check" />
                {c.log[3]}
              </b>
            </div>
          </div>
          <Photo id="walk" alt={c.walk} sizes="(max-width: 759px) 100vw, (max-width: 1280px) 44vw, 528px" />
        </div>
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
            {c.headline[0]} <span>{c.headline[1]}</span>
          </h1>
          <p>{c.intro}</p>
          <Button href="#scores">
            {c.action}
            <Icon name="down" />
          </Button>
        </div>
        <div className="dl-stage">
          <Photo id="stride" alt={c.runner} sizes="min(58vw, 835px)" />
          <figure className="dl-device">
            <Photo
              id="today-pro"
              alt={c.todayAlt}
              sizes="(max-width: 759px) clamp(244px, 71vw, 300px), clamp(184px, min(22.5vw, 36svh), 330px)"
            />
            <figcaption>{c.previewCaption}</figcaption>
          </figure>
          <div className="dl-detail" aria-hidden="true">
            <div className="dl-snapshot">
              <b>{c.scores.recovery[0]}</b>
              <strong>
                82<span>%</span>
              </strong>
              <PulseBars />
              <div>HRV 68 ms · +9%</div>
            </div>
          </div>
        </div>
      </section>
      <Scores copy={c} />
      <Day copy={c} />
      <section className="dl-split dl-science">
        <div>
          <h2>{c.science}</h2>
          <p>{c.missing}</p>
          <a href="/preview/science#recovery">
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
            <a href={previewDocument(locale, '/privacy')}>{c.policy}</a>
          </details>
        </div>
      </section>
      <section id="beta" className="dl-split dl-beta">
        <h2>{beta.label}</h2>
        <div>
          <p>{beta.lead}</p>
          <Button variant="dark" href={locale === 'en' ? '/preview/beta' : '/preview/de/beta'} arrow>
            {beta.card}
          </Button>
        </div>
      </section>
    </>
  );
}
