import { SCIENCE_LINK } from '@/lib/science-docs';
import { FaqItems } from '@/components/FaqItems';
import { messages } from '@/lib/i18n';
import { ArtDefinitions, Scene, Mark, Lettering, Ribbon } from './atlas/Art';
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
        <a className="brand" href="#top" aria-label="RYFT, home">
          <Mark />
          <Lettering />
        </a>
        <nav className="nav" aria-label="Primary">
          <a href="#scores">The scores</a>
          <a href="#features">Inside the app</a>
          <a href="#start">How it works</a>
          <a href={SCIENCE_LINK}>Science</a>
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
            <a href="/beta">Join the beta ↗</a>
          </nav>
        </details>
      </header>
      <main id="main">
        <section className="sheet hero" aria-labelledby="hero-title">
          <div className="hero-heading">
            <div>
              <p className="tag">
                <i className="dot"></i> iPhone · TestFlight beta
              </p>
              <h1 id="hero-title">
                <span>Read the shape</span>
                <span>of your day.</span>
              </h1>
            </div>
            <p className="plate mono">
              Ryft / Signal atlas
              <br />
              Five health topics
            </p>
          </div>
          <div className="hero-field">
            <div className="hero-intro">
              <p>
                Ryft brings sleep, recovery and training into one view, using the signals your watch or ring
                already shares with Apple Health.
              </p>
              <div className="actions">
                <a className="btn" href="/beta">
                  Join the beta <span aria-hidden="true">↗</span>
                </a>
                <a className="btn light" href="#scores">
                  Explore scores <span aria-hidden="true">↓</span>
                </a>
              </div>
            </div>
            <Scene />
            <Scene mobile />
            <AtlasControls />
          </div>
          <div className="signal-wall" aria-label="Signals used by Ryft">
            <div className="tile step step-source">
              <small>Source</small>
              <strong>Apple Health</strong>
            </div>
            <div className="tile step step-journal">
              <small>Source</small>
              <strong>Ryft journal</strong>
            </div>
            {signals.map(([kind, name, extra]) => (
              <div className={'tile ' + extra} key={name}>
                <small>{kind}</small>
                <strong>{name}</strong>
              </div>
            ))}
          </div>
        </section>
        <div className="break"></div>
        <section className="sheet statement" aria-label="About Ryft">
          <p>
            A late night, a long run, a quiet morning. Each leaves a trace. Ryft puts those traces beside your
            usual patterns, so you can see what changed and decide how to spend the day ahead.
          </p>
        </section>
        <div className="break"></div>
        <section className="sheet module" id="scores" aria-labelledby="scores-title">
          <p className="section-name">The scores</p>
          <h2 id="scores-title">Four views of one body.</h2>
          <ScoreExplorer />
          <p className="score-note">{home.scores.disclaimer}</p>
        </section>
        <div className="break"></div>
        <section id="features" className="sheet module layout" aria-labelledby="app-title">
          <div className="aside">
            <p className="section-name">In the app</p>
            <AppChoices />
          </div>
          <div className="app-heading" id="app">
            <h2 id="app-title">
              <span>Put the numbers</span>
              <span>in context.</span>
            </h2>
            <p>Look back at a session, a habit or a change in routine alongside your daily scores.</p>
          </div>
          <AppPanels />
          <div className="readings" id="science">
            <h3 className="mono">Further reading</h3>
            <div className="reading-grid">
              <a href={SCIENCE_LINK}>
                <div className="placeholder" aria-hidden="true">
                  <span className="caption">Method notes</span>
                </div>
                How Ryft calculates the scores ↗
              </a>
              <a href="/privacy">
                <div className="placeholder" aria-hidden="true">
                  <span className="caption">Data &amp; privacy</span>
                </div>
                Where your health data goes ↗
              </a>
              <a href="#how">
                <div className="placeholder" aria-hidden="true">
                  <span className="caption">Field guide</span>
                </div>
                Connecting a watch or ring ↗
              </a>
            </div>
          </div>
        </section>
        <div className="break"></div>
        <section id="start" className="sheet close" aria-labelledby="start-title">
          <p className="section-name">Getting started</p>
          <h2 id="start-title">
            Your next morning
            <br />
            starts here.
          </h2>
          <div className="actions">
            <a className="btn" href="/beta">
              Join the beta <span aria-hidden="true">↗</span>
            </a>
            <a className="btn light" href="#how">
              Setup guide <span aria-hidden="true">↗</span>
            </a>
          </div>
          <Ribbon />
          <ol className="steps" id="how">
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
        <div className="break"></div>
        <section id="privacy" className="sheet module" aria-labelledby="privacy-title">
          <h2 id="privacy-title">{home.privacy.title}</h2>
          <div className="privacy-items">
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
        <div className="break"></div>
      </main>
      <footer>
        <div className="footer-grid">
          <div>
            <h3>Explore</h3>
            <a href="#scores">Daily scores</a>
            <a href="#features">Inside the app</a>
            <a href="#start">How it works</a>
          </div>
          <div>
            <h3>Resources</h3>
            <a href={SCIENCE_LINK}>Science</a>
            <a href="/support">Support</a>
            <a href="/faq">FAQ</a>
          </div>
          <div>
            <h3>Legal</h3>
            <a href="/privacy">Privacy</a>
            <a href="/terms">Terms</a>
            <a href="/impressum">Impressum</a>
            <a href="/licenses">Licences</a>
          </div>
          <div>
            <h3>Ryft</h3>
            <a href="#top">Ryft website</a>
            <a href="/beta">TestFlight beta</a>
          </div>
        </div>
        <section id="faq" aria-label="Frequently asked questions">
          <details className="faq-disclosure">
            <summary>Frequently asked questions</summary>
            <FaqItems />
          </details>
        </section>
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
            aria-label="Replay Ryft logo animation"
            title="Replay logo animation"
          >
            <Mark />
          </button>
          <strong aria-hidden="true">
            <Lettering />
          </strong>
        </div>
        <p className="fine">Ryft · Personal health signals</p>
      </footer>
    </>
  );
}
