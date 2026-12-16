import { getImageProps } from 'next/image';
import shots from '@/data/screenshots.json';
import styles from './Screenshot.module.css';

export type ShotId = keyof typeof shots;

export function screenshotPath(id: ShotId) {
  return `/screenshots/${id}-dark.png`;
}

type Props = {
  id: ShotId;
  /** What the screenshot shows, for screen readers. */
  alt: string;
  /** The `sizes` attribute: how wide the image is drawn. */
  sizes: string;
  priority?: boolean;
  className?: string;
};

/**
 * A real capture from the app (scripts/screenshots.mjs), the dark one: the site is dark-only,
 * like the app (web D20). AVIF, then WebP, then PNG.
 */
export function Screenshot({ id, alt, sizes, priority = false, className }: Props) {
  const shot = shots[id];
  const srcSet = (ext: string) =>
    shot.widths.map((w) => `/screenshots/${id}-dark-${w}.${ext} ${w}w`).join(', ');
  // next/image for the <img> attributes (dimensions, loading, decoding, priority); the
  // sizes are pre-generated, so it runs unoptimized. Its inline style is dropped (CSP).
  const { props } = getImageProps({
    src: screenshotPath(id),
    width: shot.width,
    height: shot.height,
    alt,
    sizes,
    priority,
    unoptimized: true,
  });
  const { style: _style, ...img } = props;
  void _style;
  return (
    <picture className={className}>
      {(['avif', 'webp'] as const).map((ext) => (
        <source key={ext} type={`image/${ext}`} srcSet={srcSet(ext)} sizes={sizes} />
      ))}
      {/* eslint-disable-next-line jsx-a11y/alt-text -- alt comes from getImageProps */}
      <img {...img} className={styles.img} />
    </picture>
  );
}

/** A phone outline drawn in CSS around a full-screen capture (no device artwork). */
export function DeviceFrame({ children, className }: { children: React.ReactNode; className?: string }) {
  return (
    <div className={`${styles.device} ${className ?? ''}`}>
      <div className={styles.body}>
        <div className={styles.screen}>{children}</div>
      </div>
    </div>
  );
}
