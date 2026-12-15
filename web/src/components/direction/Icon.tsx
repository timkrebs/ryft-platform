import set from './icons.json';

/** The app design's line icons (web D36): 20 × 20, stroke 1.6, round caps and joins, in `currentColor`. */
export type IconName = keyof typeof set.icons;
export const ICON_NAMES = Object.keys(set.icons) as IconName[];

/**
 * Decorative unless `label` is given. The markup is the inner SVG of `icons.json` (committed, only
 * `path`, `circle` and `rect`: `tests/direction-shell.test.ts` pins both), never anything from a visitor.
 */
export function Icon({ name, label, className }: { name: IconName; label?: string; className?: string }) {
  return (
    <svg
      className={className}
      width={20}
      height={20}
      viewBox={set.viewBox}
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
      {...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true, focusable: false })}
    >
      <g
        stroke="currentColor"
        strokeWidth={set.stroke_width}
        strokeLinecap="round"
        strokeLinejoin="round"
        dangerouslySetInnerHTML={{ __html: set.icons[name] }}
      />
    </svg>
  );
}
