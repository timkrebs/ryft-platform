import { WORDMARK_PATHS, WORDMARK_VIEWBOX } from './wordmark-paths';

/** The RYFT wordmark as an inline vector in the surrounding text colour. Its accessible name is "RYFT". */
export function Wordmark({ className, publicPage }: { className?: string; publicPage?: boolean }) {
  if (publicPage)
    return (
      <svg
        className={className}
        role="img"
        aria-label="RYFT"
        viewBox="13 20 263 60"
        width="263"
        height="60"
        fill="currentColor"
        xmlns="http://www.w3.org/2000/svg"
      >
        <path
          fillRule="evenodd"
          d="M13 80L26 20H65C81 20 89 30 85 44C82 57 71 62 57 62H45L33 80ZM37 54L44 45H60C69 45 71 35 62 35H41Z"
        />
        <path fillRule="evenodd" d="M88 20H109L116 41L133 20H156L123 59L118.45 80H99L103.55 59Z" />
        <path fillRule="evenodd" d="M159 20H214L210.75 35H175L173.05 44H203L199.8 59H169.8L165.25 80H146Z" />
        <path fillRule="evenodd" d="M218 20H276L272.75 35H253.5L243.75 80H224.25L234 35H214.75Z" />
        <path fillRule="evenodd" d="M44 45H62L84 80H62L48 57Q42 49 37 54Z" />
      </svg>
    );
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
