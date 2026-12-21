// Rebuild offline from web/ with the Apple package mounted:
// node scripts/direction-today.mjs "/Volumes/Bezel-iPhone-18/PNG/iPhone 18 Pro/iPhone 18 Pro - Black - Portrait.png"
// Apple Design Resources — iPhone 18 Pro, Black, Portrait
// https://developer.apple.com/design/resources/#product-bezels
// The original stays on the external volume. Only the six completed composites ship.
import { createHash } from 'node:crypto';
import { mkdir, readFile } from 'node:fs/promises';
import { join } from 'node:path';
import sharp from 'sharp';
import { SOURCE_DIR } from './lib/direction-images.mjs';

const root = join(import.meta.dirname, '..');
const output = join(root, 'public/studio');
const input = process.argv[2];
if (!input) throw new Error('Supply the external Apple iPhone 18 Pro Black portrait PNG path.');
const bezel = await readFile(input);
if (
  createHash('sha256').update(bezel).digest('hex') !==
  'cb7b20a551c4fd63e794e1dd08ab0096816a12e72d38503f36a242550f07264c'
) {
  throw new Error('Expected the 1350 × 2760 Apple iPhone 18 Pro Black portrait bezel.');
}

// Preserve the native Apple canvas. The Today export sits just under the display
// aperture (72, 69)–(1278, 2691), hiding the simulated rim. Interpolate the
// status background vertically across the Figma island. Its soft gradient
// varies across columns, so a single swatch would leave visible edges.
const { data: screen, info } = await sharp(join(root, SOURCE_DIR, 'app-today@3x.png'))
  .resize(1262)
  .ensureAlpha()
  .raw()
  .toBuffer({ resolveWithObject: true });
const stride = info.width * info.channels;
const above = 55,
  below = 176;
for (let y = above + 1; y < below; y++) {
  const fraction = (y - above) / (below - above);
  for (let offset = 438 * info.channels; offset < 824 * info.channels; offset++) {
    const start = screen[above * stride + offset];
    const end = screen[below * stride + offset];
    screen[y * stride + offset] = Math.round(start + (end - start) * fraction);
  }
}
const master = await sharp({
  create: { width: 1350, height: 2760, channels: 4, background: { r: 0, g: 0, b: 0, alpha: 0 } },
})
  .composite([
    {
      input: screen,
      raw: { width: info.width, height: info.height, channels: info.channels },
      left: 44,
      top: 41,
    },
    { input: bezel, left: 0, top: 0 },
  ])
  .png()
  .toBuffer();

await mkdir(output, { recursive: true });
for (const width of [320, 640, 960]) {
  const name = join(output, 'today-pro-' + width);
  const composite = sharp(master).resize(width);
  await composite
    .clone()
    .avif({ quality: 58, effort: 6 })
    .toFile(name + '.avif');
  await composite.webp({ quality: 84, effort: 6 }).toFile(name + '.webp');
}
