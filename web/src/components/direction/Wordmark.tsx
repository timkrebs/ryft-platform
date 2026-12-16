import { WORDMARK_PATHS, WORDMARK_VIEWBOX } from './wordmark-paths';

/** The RYFT wordmark as an inline vector in the surrounding text colour. Its accessible name is "RYFT". */
export function Wordmark({ className }: { className?: string }) {
  const { width, height } = WORDMARK_VIEWBOX;
  return (
    <svg
      className={className}
      role="img"
      aria-label="RYFT"
      viewBox={`0 0 ${width} ${height}`}
      width={width}
      height={height}
      fill="currentColor"
      xmlns="http://www.w3.org/2000/svg"
    >
      {WORDMARK_PATHS.map((d) => (
        <path key={d} d={d} />
      ))}
    </svg>
  );
}
