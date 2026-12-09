import { topics, ScoreArt } from './Art';

function TopicKeys({ name, checked }: { name: string; checked?: string }) {
  return topics.map((topic) => (
    <label key={topic.id} className={'topic-key theme-' + topic.id} title={topic.name}>
      <input
        type="radio"
        name={name}
        value={topic.id}
        defaultChecked={topic.id === checked}
        aria-label={topic.name}
      />
      <svg viewBox="-1 -1 7 7" aria-hidden="true">
        <use href={'#motif-' + topic.id} />
      </svg>
    </label>
  ));
}

// Two groups share the topic keys. CSS shows the one that matches prefers-reduced-motion and hides the
// other with display:none, so a keyboard or a screen reader meets one set: with motion the rotation
// radio, the five topics and the pause box, with reduced motion only the five topics, Sleep checked.
export function AtlasControls() {
  return (
    <div className="atlas-console">
      <div className="atlas-controls">
        <div className="topic-options motion-topics" role="radiogroup" aria-label="Choose a health topic">
          <label className="cycle-control auto-choice" title="Rotate through all topics">
            <input
              type="radio"
              name="atlas-topic"
              value="auto"
              defaultChecked
              aria-label="Rotate through all topics"
            />
            <span aria-hidden="true">↻</span>
          </label>
          <TopicKeys name="atlas-topic" />
        </div>
        <label className="cycle-control pause-choice" title="Pause topic rotation">
          <input type="checkbox" aria-label="Pause topic rotation" />
          <span aria-hidden="true">Ⅱ</span>
        </label>
        <div className="topic-options still-topics" role="radiogroup" aria-label="Choose a health topic">
          <TopicKeys name="atlas-topic-still" checked="sleep" />
        </div>
      </div>
      <div className="captions">
        {topics.map((topic) => (
          <div key={topic.id} className="topic-layer atlas-caption" data-topic={topic.id}>
            <strong>{topic.name}</strong>
            <p>{topic.text}</p>
          </div>
        ))}
      </div>
    </div>
  );
}

const scores = [
  [
    'Readiness',
    1,
    'Recovery and sleep performance',
    'Start the morning with a view of how last night’s sleep and recovery fit together.',
  ],
  [
    'Recovery',
    1,
    'HRV, resting pulse, respiration and sleep',
    'Compare overnight signals with your own baseline to see how this morning differs from a typical one.',
  ],
  [
    'Strain',
    2,
    'Heart-rate reserve and logged strength sessions',
    'See how activity adds up through the day, from time spent walking to the sets you log in training.',
  ],
  [
    'Sleep',
    0,
    'Time asleep, sleep need, efficiency and sleep stages',
    'Look at the sleep you got alongside your estimated need, including how much time you spent in restorative stages.',
  ],
] as const;
export function ScoreExplorer() {
  return (
    <div className="explorer">
      <div className="choice-list score-switch" role="group" aria-label="Choose a daily score">
        {scores.map(([name], i) => (
          <label key={name} htmlFor={'score-choice-' + name.toLowerCase()}>
            <input
              id={'score-choice-' + name.toLowerCase()}
              type="radio"
              name="score"
              value={i}
              defaultChecked={i === 0}
              aria-label={name}
            />
            {name}
          </label>
        ))}
      </div>
      {scores.map(([name, index, inputs, description], i) => (
        <div className={'score-panel theme-' + topics[index].id} data-score-panel={i} key={name}>
          <ScoreArt title={name} index={index} />
          <article className="score-card">
            <h3>{name}</h3>
            <p>{description}</p>
            <div className="inputs">
              <span className="mono">Inputs</span>
              <span>{inputs}</span>
            </div>
            <a
              className="btn"
              aria-label={'See the formula for ' + name}
              href={'/science#' + name.toLowerCase()}
            >
              See the formula <span aria-hidden="true">↗</span>
            </a>
          </article>
        </div>
      ))}
    </div>
  );
}
const views = [
  [
    'Journal',
    'What happened yesterday?',
    'Log a late coffee or a stressful afternoon. Compare recovery on mornings after days with and without that habit.',
  ],
  [
    'Training',
    'Pick up where you left off.',
    'Look up your last session, log the weight and reps for each set, and see how strength work contributes to daily strain.',
  ],
  [
    'Insights',
    'Notice a shift in your routine.',
    'Follow changes in your resting patterns, from a later bedtime to a shift in overnight heart rate variability.',
  ],
] as const;
export function AppChoices() {
  return (
    <div className="choice-list" role="group" aria-label="Explore app views">
      {views.map(([name], i) => (
        <label key={name}>
          <input type="radio" name="view" value={i} defaultChecked={i === 0} />
          {name}
        </label>
      ))}
    </div>
  );
}
export function AppPanels() {
  return (
    <div className="view-panels">
      {views.map(([name, title, copy], i) => (
        <div className="app-cards" data-view-panel={i} key={name}>
          <div className="placeholder">
            <span className="caption">{name} preview</span>
          </div>
          <article className="app-copy">
            <span className="mono">{name}</span>
            <h3>{title}</h3>
            <p>{copy}</p>
            <a href="/beta" className="text-link">
              Explore the beta ↗
            </a>
          </article>
        </div>
      ))}
    </div>
  );
}
