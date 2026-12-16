import { SCIENCE_LINK } from '@/lib/science-docs';
import { FaqGroups } from '@/components/FaqItems';
import { messages } from '@/lib/i18n';
import { ArtDefinitions, Scene, Mark, Lettering, Ribbon } from './atlas/Art';
import { Opening, TrackSeam } from './atlas/Opening';
import { ReadingCover } from './atlas/ReadingCover';
import { AtlasControls, ScoreExplorer, AppChoices, AppPanels } from './atlas/Controls';

const signals = [
  ['Cardiac', 'Heart rate', ''],
  ['Heartbeat', 'HRV', ''],
  ['Sleep', 'Time asleep', ''],
  ['Breathing', 'Respiration', ''],
  ['Movement', 'Workouts', ''],
  ['Rest', 'Resting pulse', ''],
  ['Sleep', 'Sleep stages', 'secondary'],
  ['Timing', 'Bedtime', 'secondary'],
  ['Training', 'Strength sets', 'secondary'],
  ['Sleep', 'Naps', 'secondary'],
  ['Journal', 'Caffeine', 'journal-tile'],
  ['Journal', 'Stress', 'journal-tile'],
];
export function HomePage({ locale }: { locale: 'en' }) {
  const { home } = messages(locale);
  return (
    <>
      <a className="skip" href="#main">
        Skip to content
      </a>
      <ArtDefinitions />
      <header className="sheet">
        <a className="brand" href="#top" aria-label="ryft, home">
          <Mark />
          <Lettering />
        </a>
        <nav className="nav" aria-label="Primary">
          <a href="#scores">The scores</a>
          <a href="#features">Inside the app</a>
          <a href="#start">How it works</a>
          <a href={SCIENCE_LINK}>Science</a>
          <a href="#faq">FAQ</a>
        </nav>
        <a className="btn" href="/beta">
          Join the beta <span aria-hidden="true">↗</span>
        </a>
        <details className="menu">
          <summary aria-label="Navigation menu">
            <span className="burger" aria-hidden="true"></span>
          </summary>
          <nav aria-label="Mobile">
            <a href="#scores">The scores</a>
            <a href="#features">Inside the app</a>
            <a href="#start">How it works</a>
            <a href={SCIENCE_LINK}>Science</a>
            <a href="#faq">FAQ</a>
            <a href="/beta">Join the beta ↗</a>
          </nav>
        </details>
      </header>
      <main id="main" tabIndex={-1} aria-labelledby="hero-title">
        <div className="landing-story">
          <Opening />
          <section id="atlas" className="sheet atlas-chapter" aria-labelledby="atlas-title">
            <div className="chapter-heading scroll-in">
              <h2 id="atlas-title">Signal atlas</h2>
              <p className="mono">Five health topics</p>
            </div>
            <div className="hero-field">
              <Scene />
              <Scene mobile />
              <AtlasControls />
            </div>
            <div className="signal-wall" aria-label="Signals used by ryft">
              <div className="tile step step-source">
                <small>Source</small>
                <strong>Apple Health</strong>
              </div>
              <div className="tile step step-journal">
                <small>Source</small>
                <strong>ryft journal</strong>
              </div>
              {signals.map(([kind, name, extra]) => (
                <div className={'tile ' + extra} key={name}>
                  <small>{kind}</small>
                  <strong>{name}</strong>
                </div>
              ))}
            </div>
          </section>
          <TrackSeam />
          <section className="sheet statement" aria-label="About ryft">
            <p className="scroll-in">
              A late night, a long run, a quiet morning. Each leaves a trace. ryft puts those traces beside
              your usual patterns, so you can see what changed and decide how to spend the day ahead.
            </p>
          </section>
          <TrackSeam />
          <section className="sheet module" id="scores" aria-labelledby="scores-title">
            <p className="section-name scroll-in">The scores</p>
            <h2 className="scroll-in" id="scores-title">
              Four views of one body.
            </h2>
            <ScoreExplorer />
            <p className="score-note scroll-in">{home.scores.disclaimer}</p>
          </section>
        </div>
        <TrackSeam />
        <section id="features" className="sheet module layout" aria-labelledby="app-title">
          <div className="aside">
            <p className="section-name scroll-in">In the app</p>
            <AppChoices />
          </div>
          <div className="app-heading scroll-sequence" id="app">
            <h2 id="app-title">
              <span>Put the numbers</span>
              <span>in context.</span>
            </h2>
            <p>Look back at a session, a habit or a change in routine alongside your daily scores.</p>
          </div>
          <AppPanels />
          <div className="readings" id="science">
            <h3 className="mono scroll-in">Further reading</h3>
            <div className="reading-grid scroll-sequence">
              <a href={SCIENCE_LINK}>
                <ReadingCover kind="method" />
                How ryft calculates the scores ↗
              </a>
              <a href="/privacy">
                <ReadingCover kind="privacy" />
                Where your health data goes ↗
              </a>
              <a href="#how">
                <ReadingCover kind="setup" />
                Connecting a watch or ring ↗
              </a>
            </div>
          </div>
        </section>
        <TrackSeam />
        <section id="start" className="sheet close" aria-labelledby="start-title">
          <p className="section-name scroll-in">Getting started</p>
          <h2 className="scroll-in" id="start-title">
            Your next morning
            <br />
            starts here.
          </h2>
          <div className="actions scroll-in">
            <a className="btn" href="/beta">
              Join the beta <span aria-hidden="true">↗</span>
            </a>
            <a className="btn light" href="#how">
              Setup guide <span aria-hidden="true">↗</span>
            </a>
          </div>
          <Ribbon />
          <ol className="steps scroll-sequence" id="how">
            {home.how.steps.map((step, i) => (
              <li key={step.title}>
                <details name="setup-step">
                  <summary>
                    <span className="mono">{['Wearable', 'Apple Health', 'Morning'][i]}</span>
                    <strong>{['Wear it', 'Connect it', 'Check in'][i]}</strong>
                  </summary>
                  <p>{step.body}</p>
                </details>
              </li>
            ))}
          </ol>
        </section>
        <TrackSeam />
        <section className="sheet module home-faq" id="faq" aria-labelledby="faq-title">
          <h2 className="scroll-in" id="faq-title">
            Frequently asked questions
          </h2>
          <div className="faq-groups">
            <FaqGroups />
          </div>
          <a className="text-link" href="/support">
            Visit support <span aria-hidden="true">↗</span>
          </a>
        </section>
        <TrackSeam />
        <section id="privacy" className="sheet module" aria-labelledby="privacy-title">
          <h2 className="scroll-in" id="privacy-title">
            {home.privacy.title}
          </h2>
          <div className="privacy-items scroll-sequence">
            {home.privacy.items.map(({ title, body }) => (
              <div key={title}>
                <h3>{title}</h3>
                <p>{body}</p>
              </div>
            ))}
          </div>
          <a className="text-link" href="/privacy">
            {home.privacy.link}
          </a>
        </section>
        <TrackSeam />
      </main>
      <footer>
        <div className="footer-grid">
          <div>
            <h3 className="scroll-in">Explore</h3>
            <a href="#scores">Daily scores</a>
            <a href="#features">Inside the app</a>
            <a href="#start">How it works</a>
          </div>
          <div>
            <h3 className="scroll-in">Resources</h3>
            <a href={SCIENCE_LINK}>Science</a>
            <a href="/support">Support</a>
            <a href="/faq">FAQ</a>
          </div>
          <div>
            <h3 className="scroll-in">Legal</h3>
            <a href="/privacy">Privacy</a>
            <a href="/terms">Terms</a>
            <a href="/impressum">Impressum</a>
            <a href="/licenses">Licences</a>
          </div>
          <div>
            <h3 className="scroll-in site-wordmark">ryft</h3>
            <a href="#top">ryft website</a>
            <a href="/beta">TestFlight beta</a>
          </div>
        </div>
        <div className="footer-line">
          <span className="tag">
            <i className="dot"></i> iPhone beta
          </span>
          <a className="mono" href="#top">
            Back to top ↑
          </a>
        </div>
        <div className="signature">
          <button
            className="logo-replay"
            type="button"
            aria-label="Replay ryft logo animation"
            title="Replay logo animation"
          >
            <Mark />
          </button>
          <strong aria-hidden="true">
            <Lettering />
          </strong>
        </div>
        <p className="fine">ryft · Personal health signals</p>
      </footer>
    </>
  );
}
