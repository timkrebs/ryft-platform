// The app pictures of the landing page (web D33 step 4): AVIF and WebP in three widths from
// `scripts/direction-images.mjs`, which `prebuild` runs into the git-ignored public/direction/. The widths
// below are that script's; tests/direction-landing.test.ts holds the two together and checks the files.

export const PICTURES = {
  today: { width: 1205, height: 2556, widths: [330, 660, 990], device: true },
  sleep: { width: 1205, height: 2556, widths: [330, 660, 990], device: true },
  health: { width: 1205, height: 2556, widths: [330, 660, 990], device: true },
  'train-card': { width: 1095, height: 990, widths: [280, 365, 730], device: false },
} as const;

export type PictureId = keyof typeof PICTURES;

const file = (id: PictureId, width: number, ext: 'avif' | 'webp') => `/direction/${id}-${width}.${ext}`;

type PictureProps = {
  id: PictureId;
  /** The real alt text: what the picture shows. */
  alt: string;
  /** The width the picture is drawn at, per layout, as the `sizes` attribute. */
  sizes: string;
  /** Only the hero's Today screen: eager and high priority. Every other picture is lazy. */
  priority?: boolean;
  className?: string;
};

/**
 * AVIF, then WebP, then a WebP `img` with its size (the browser reserves the space: no layout shift).
 * `width` and `height` are those of the largest file; CSS draws the picture at its own size.
 */
export function Picture({ id, alt, sizes, priority, className }: PictureProps) {
  const { width: sourceWidth, height: sourceHeight, widths } = PICTURES[id];
  const largest = widths[widths.length - 1]!;
  const middle = widths[1]!;
  const srcSet = (ext: 'avif' | 'webp') => widths.map((w) => `${file(id, w, ext)} ${w}w`).join(', ');
  return (
    <picture>
      <source type="image/avif" srcSet={srcSet('avif')} sizes={sizes} />
      <source type="image/webp" srcSet={srcSet('webp')} sizes={sizes} />
      <img
        className={className}
        src={file(id, middle, 'webp')}
        width={largest}
        height={Math.round((largest * sourceHeight) / sourceWidth)}
        alt={alt}
        sizes={sizes}
        {...(priority
          ? { loading: 'eager' as const, fetchPriority: 'high' as const }
          : { loading: 'lazy' as const, decoding: 'async' as const })}
      />
    </picture>
  );
}
