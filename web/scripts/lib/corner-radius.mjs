// The corner radius of a picture with transparent corners, measured on the file (web D33 step 4): shared by
// scripts/direction-images.mjs (which prints it) and tests/direction-landing.test.ts (which holds the CSS to it).
import sharp from 'sharp';

/**
 * The radius in source pixels: where the diagonal from the top-left corner first meets the picture (alpha above
 * 50 %). A picture with opaque corners gives 0.
 */
export async function cornerRadius(file) {
  const { data, info } = await sharp(file).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
  const alpha = (x, y) => data[(y * info.width + x) * 4 + 3];
  let diagonal = 0;
  while (diagonal < info.width / 2 && alpha(diagonal, diagonal) <= 128) diagonal++;
  // The diagonal meets a quarter circle of radius r at r × (1 − 1/√2) from each edge.
  return Math.round(diagonal / (1 - Math.SQRT1_2));
}
