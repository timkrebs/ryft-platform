#!/usr/bin/env node
// The app pictures of the Direction landing page (web D33, step 4), in the widths the page draws them at:
//   public/direction/<id>-<width>.{avif,webp}
// from the owner's exports in docs/work/2026-12-15-direction-web/images/ (the Today, Sleep and Health screens at
// 1205 × 2556, the Train card at 1095 × 990). The list of pictures and their widths is
// scripts/lib/direction-images.mjs.
//
// Unlike public/screenshots/, the output is not committed: `prebuild` runs this script with `--if-missing`, and
// it writes the files only when its stamp (node_modules/.cache/direction-images.stamp) does not match the sources, the list and the encoder
// settings. The sources are committed, sharp is pinned, so every build produces the same files. (Step 4 chose
// this because the headless session could not run a separate image script; the build can, locally and in CI.)
//
// The device pictures have transparent corners and no shadow; the page puts the shadow on in CSS with a
// matching border-radius (src/styles/direction-landing.css). The radius is measured on each file below and
// printed, and tests/direction-landing.test.ts measures it again (scripts/lib/corner-radius.mjs) and holds the
// CSS to it.
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import sharp from 'sharp';
import { cornerRadius } from './lib/corner-radius.mjs';
import { IMAGES, OUT_DIR, SOURCE_DIR } from './lib/direction-images.mjs';

const ROOT = resolve(import.meta.dirname, '..');
const SOURCE = join(ROOT, SOURCE_DIR);
const OUT = join(ROOT, OUT_DIR);
// Outside public/, so the export does not ship it.
const STAMP = join(ROOT, 'node_modules/.cache/direction-images.stamp');
const ENCODE = { avif: { quality: 58, effort: 6 }, webp: { quality: 80, effort: 6 } };

const kb = (file) => `${(statSync(file).size / 1024).toFixed(1)} KB`;

const hash = createHash('sha256');
hash.update(JSON.stringify({ IMAGES, ENCODE, sharp: sharp.versions }));
for (const image of IMAGES) hash.update(readFileSync(join(SOURCE, image.source)));
const stamp = hash.digest('hex');

const complete = () =>
  IMAGES.every((image) =>
    image.widths.every((w) =>
      ['avif', 'webp'].every((ext) => existsSync(join(OUT, `${image.id}-${w}.${ext}`))),
    ),
  );

if (
  process.argv.includes('--if-missing') &&
  existsSync(STAMP) &&
  readFileSync(STAMP, 'utf8').trim() === stamp &&
  complete()
) {
  console.log('direction-images: public/direction/ is up to date.');
  process.exit(0);
}

rmSync(OUT, { recursive: true, force: true });
mkdirSync(OUT, { recursive: true });

for (const image of IMAGES) {
  const file = join(SOURCE, image.source);
  const base = await sharp(file).png().toBuffer();
  const { width, height } = await sharp(base).metadata();
  const r = await cornerRadius(file);
  console.log(
    `direction-images: ${image.id} ${width} × ${height}, corner radius ${r} px (${((100 * r) / width).toFixed(2)} % of the width, ${((100 * r) / height).toFixed(2)} % of the height)`,
  );
  for (const w of image.widths) {
    const resized = sharp(base).resize({ width: w });
    const avif = join(OUT, `${image.id}-${w}.avif`);
    const webp = join(OUT, `${image.id}-${w}.webp`);
    await resized.clone().avif(ENCODE.avif).toFile(avif);
    await resized.clone().webp(ENCODE.webp).toFile(webp);
    console.log(`  ${w} wide: avif ${kb(avif)}, webp ${kb(webp)}`);
  }
}
mkdirSync(join(ROOT, 'node_modules/.cache'), { recursive: true });
writeFileSync(STAMP, `${stamp}\n`);
console.log(
  `direction-images: ${IMAGES.length} pictures → ${readdirSync(OUT).length} files in public/direction/.`,
);
