const covers = {
  method: { caption: 'Method notes', background: 'var(--atlas-floor-sage)' },
  privacy: { caption: 'Data & privacy', background: 'var(--atlas-editorial-lilac)' },
  setup: { caption: 'Field guide', background: 'var(--atlas-editorial-sand)' },
};

export function ReadingCover({ kind }: { kind: keyof typeof covers }) {
  const { caption, background } = covers[kind];
  return (
    <div className="reading-cover" aria-hidden="true">
      <svg viewBox="0 0 264 140" preserveAspectRatio="xMidYMid slice">
        <rect width="264" height="140" fill={background} />
        <rect width="264" height="140" fill="url(#grid)" />
        <g className="cover-object" stroke="currentColor" strokeLinejoin="round" fill={background}>
          {kind === 'method' && (
            <g transform="translate(82 47) skewY(-15)">
              {[16, 8, 0].map((dy) => (
                <rect key={dy} y={dy} width="106" height="48" />
              ))}
              <use href="#chart-recovery" transform="translate(7 9) scale(.93 .84)" stroke="none" />
            </g>
          )}
          {kind === 'privacy' && (
            <g transform="translate(97 32) skewY(-15)">
              {[20, 10, 0].map((dx) => (
                <rect key={dx} x={dx} y={dx / 2} width="66" height="72" />
              ))}
              <path d="M22 35v-8a11 11 0 0 1 22 0v8" fill="none" strokeWidth="3" />
              <rect x="17" y="34" width="32" height="23" fill="currentColor" />
              <path d="M33 42v7" stroke={background} strokeWidth="3" />
            </g>
          )}
          {kind === 'setup' && (
            <g transform="translate(68 59)">
              <path d="m0 0 42-24 34 10 43-25v60L76 46 42 36 0 60Z" />
              <path d="M42-24v60m34-50v60" fill="none" />
              <path d="m10 30 24-15 26 5 31-20 20-11" fill="none" strokeDasharray="3 3" />
              <circle cx="10" cy="30" r="3" fill="currentColor" />
              <circle cx="111" cy="-11" r="3" fill="currentColor" />
            </g>
          )}
        </g>
      </svg>
      <span className="caption">{caption}</span>
    </div>
  );
}
