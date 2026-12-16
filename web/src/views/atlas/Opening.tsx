import { BETA_OPEN } from '@/lib/site';

export function Opening() {
  return (
    <section className="opening sheet" aria-labelledby="hero-title">
      <div className="cover">
        <div className="track">
          <div className="cover-photos">
            <picture>
              <source type="image/avif" media="(max-width: 700px)" srcSet="/art/run-portrait.avif" />
              <source media="(max-width: 700px)" srcSet="/art/run-portrait.webp" />
              <source
                type="image/avif"
                srcSet="/art/run-medium.avif 960w, /art/run-wide.avif 1680w"
                sizes="100vw"
              />
              <img
                src="/art/run-wide.webp"
                srcSet="/art/run-medium.webp 960w, /art/run-wide.webp 1680w"
                sizes="100vw"
                width={1680}
                height={840}
                fetchPriority="high"
                alt="Runner on a curved green track in the morning sun."
              />
            </picture>
            <span className="cover-slide swim" aria-hidden="true" />
            <span className="cover-slide ride" aria-hidden="true" />
          </div>
        </div>
        <label className="cover-pause" title="Pause or resume cover slideshow">
          <input type="checkbox" aria-label="Pause cover slideshow" />
          <svg width="18" height="18" viewBox="0 0 18 18" fill="currentColor" aria-hidden="true">
            <path className="pause-symbol" d="M4 3h3v12H4zm7 0h3v12h-3z" />
            <path className="play-symbol" d="M5 2.5 15 9 5 15.5z" />
          </svg>
        </label>
        <div className="cover-copy">
          <p className="tag">
            <i className="dot" /> iPhone · TestFlight beta
          </p>
          <h1 id="hero-title">
            <span>Read the shape</span> <span>of your day.</span>
          </h1>
          <p className="cover-deck">
            ryft brings sleep, recovery and training into one view, using the signals your watch or ring
            already shares with Apple Health.
          </p>
          <div className="actions">
            <a className="btn" href="/beta">
              {BETA_OPEN ? 'Join the beta' : 'Beta details'} <span aria-hidden="true">↗</span>
            </a>
            <a className="btn light" href="#scores">
              Explore scores <span aria-hidden="true">↓</span>
            </a>
          </div>
        </div>
        <svg className="cover-edge" aria-hidden="true" viewBox="0 0 1440 64" preserveAspectRatio="none">
          <path d="M0 64h540c294 0 315-44 596-44h304v45H0Z" fill="var(--atlas-paper)" />
          <path d="M540 60c294 0 315-47 596-47h304" fill="none" stroke="var(--atlas-paper)" opacity=".55" />
        </svg>
      </div>
    </section>
  );
}

export function TrackSeam() {
  return (
    <div className="track-seam" aria-hidden="true">
      <svg viewBox="0 0 1200 80" preserveAspectRatio="none" fill="none">
        {[0, 7, 14].map((offset) => (
          <path
            key={offset}
            d="M-20 62h350C530 62 566 13 748 13h472"
            transform={`translate(0 ${offset})`}
            vectorEffect="non-scaling-stroke"
          />
        ))}
      </svg>
    </div>
  );
}
