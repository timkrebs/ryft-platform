#!/usr/bin/env node
// The touch and manifest icons from the app's icon (web D22, D34): the largest PNG of the app's
// AppIcon set (scripts/lib/app-icon.mjs; 1024 × 1024 at the pin), scaled down with Lanczos. Since
// app #234 that raster is the Figma export of the RYFT wordmark in Carbon on a Volt tile; the site
// doesn't redraw it. The tile must be one colour, the app's Direction `volt`, read from the app's
// DirectionColor.swift (scripts/lib/direction-colors.mjs, D34): never a hex typed here.
// The tab icons are the "R" monogram instead (the owner, 2026-12-21: four letters blur at 16 px), drawn
// from the app's vector R (scripts/lib/monogram.mjs), never from the raster:
//   public/favicon.svg            the vector, the app's 60 pt tile
//   public/favicon-{16,32,48}.png the vector rendered at each size, transparent outside the rounded tile
//   public/favicon.ico            the three PNGs in one file (browsers ask for /favicon.ico on their own)
//   public/apple-touch-icon.png   180 × 180, full bleed (iOS rounds the corners)
//   public/icon-{192,512}.png     full bleed
//   public/icon-maskable-512.png  the word's ink inside the 80 % safe circle: the full-bleed icon
//                                 when it already is (measured and printed), padded with the tile
//                                 colour when it isn't
//   public/site.webmanifest       background and theme colour: the tokens' background (D34 keeps it)
//   config/app-icon.json          the sources' paths and SHA-256, the tiles, and the icon URLs' version
//                                 (a hash of the icon files) (tests/app-icon.test.ts, the drift check)
// Regenerate with RYFT_APP_DIR at web/.app-ref when the icon, the R or the tokens change, then run npm run og.
import { readFileSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import sharp from 'sharp';
import {
  favicons,
  icoIcon,
  iconVersion,
  installIcons,
  svgIcon,
  touchIcon,
  versionedIcons,
} from '../src/lib/icon-links.mjs';
import { appIconOrExit, TILE_COLOR, tileProblem, writeRecord } from './lib/app-icon.mjs';
import { directionColors } from './lib/direction-colors.mjs';
import {
  icoFile,
  iconFilesVersion,
  MONOGRAM_INK,
  MONOGRAM_SOURCE,
  MONOGRAM_TILE_SOURCE,
  monogramSource,
  monogramSvg,
} from './lib/monogram.mjs';

const ROOT = resolve(import.meta.dirname, '..');
const PUBLIC = join(ROOT, 'public');
const tokens = JSON.parse(readFileSync(join(ROOT, 'src/styles/tokens.json'), 'utf8'));
const background = tokens.colors.background.dark;

// The maskable safe zone: a circle of 80 % of the icon's side, centred (radius 0.4 of the side).
const SAFE_RADIUS = 0.4;

const icon = appIconOrExit('icons');
let colors;
try {
  colors = directionColors();
} catch (error) {
  fail(error.message.replace(/^direction-colors: /, ''));
}
const meta = await sharp(icon.bytes).metadata();
const { isOpaque } = await sharp(icon.bytes).stats();
const side = meta.width;
if (meta.width !== meta.height || side !== icon.pixels || !isOpaque) {
  fail(
    `${icon.path} is ${meta.width} × ${meta.height}${isOpaque ? '' : ', not opaque'}; Contents.json says ${icon.pixels} × ${icon.pixels}, opaque.`,
  );
}
console.log(`icons: source ${icon.path} (${side} × ${side}, sha256 ${icon.sha256.slice(0, 12)}…).`);

// The word's ink: every pixel that differs from the tile (the top-left pixel), as a box in pixel
// edges (x0..x1 wide), so its corners are where the ink's outermost pixels end.
const { data, info } = await sharp(icon.bytes).removeAlpha().raw().toBuffer({ resolveWithObject: true });
const tile = [data[0], data[1], data[2]];
let [x0, y0, x1, y1] = [side, side, 0, 0];
for (let y = 0; y < side; y++) {
  for (let x = 0; x < side; x++) {
    const i = (y * side + x) * info.channels;
    if (data[i] !== tile[0] || data[i + 1] !== tile[1] || data[i + 2] !== tile[2]) {
      x0 = Math.min(x0, x);
      y0 = Math.min(y0, y);
      x1 = Math.max(x1, x + 1);
      y1 = Math.max(y1, y + 1);
    }
  }
}
if (x1 <= x0 || x0 === 0 || y0 === 0 || x1 === side || y1 === side) {
  fail(`no ink, or ink at the tile's edge (${x0}..${x1} × ${y0}..${y1}): the tile isn't one colour.`);
}
const hex = `#${tile.map((v) => v.toString(16).padStart(2, '0')).join('')}`;
// The tile is the app's Direction volt (D34; D22 had it equal the tokens' background). Another
// colour means the icon or the app's colours moved without the other: the owner's call.
const problem = tileProblem(hex, colors);
if (problem) fail(problem);
const centre = side / 2;
const corners = [x0, x1].flatMap((x) => [y0, y1].map((y) => Math.hypot(x - centre, y - centre)));
const farthest = Math.max(...corners);
const safe = SAFE_RADIUS * side;
console.log(
  `icons: tile ${hex} (the app's ${TILE_COLOR}); ink x ${x0}..${x1}, y ${y0}..${y1} (${x1 - x0} × ${y1 - y0} px).`,
);
console.log(
  `icons: maskable: the ink's farthest corner is ${farthest.toFixed(1)} px from the centre (${((farthest / side) * 100).toFixed(1)} % of the side); the safe circle's radius is ${safe.toFixed(1)} px (40 %).`,
);

// Inside: the maskable icon is the full-bleed one. Outside: a bigger tile of the same colour, the
// same padding on every side (so the centre doesn't move), until the farthest corner is inside.
let maskable = icon.bytes;
if (farthest > safe) {
  const pad = Math.ceil((farthest / SAFE_RADIUS - side) / 2);
  maskable = await sharp(icon.bytes)
    .extend({ top: pad, bottom: pad, left: pad, right: pad, background: hex })
    .png()
    .toBuffer();
  const padded = side + 2 * pad;
  console.log(`icons: maskable: outside, padded to ${padded} × ${padded} with ${hex} before scaling.`);
} else {
  console.log(
    `icons: maskable: inside by ${(safe - farthest).toFixed(1)} px: the full-bleed icon, no padding.`,
  );
}

const png = (input, size) =>
  sharp(input)
    .resize(size, size, { kernel: sharp.kernel.lanczos3 })
    .removeAlpha()
    .png({ compressionLevel: 9 })
    .toBuffer();

const [icon192, icon512, maskable512] = installIcons;
const outputs = [
  [touchIcon.name, icon.bytes, touchIcon.size],
  [icon192, icon.bytes, 192],
  [icon512, icon.bytes, 512],
  [maskable512, maskable, 512],
];
for (const [name, input, size] of outputs) writeFileSync(join(PUBLIC, name), await png(input, size));

// The tab icons: the R monogram (scripts/lib/monogram.mjs), a vector, each PNG drawn from it at its own size
// (the R's box on whole pixels there), and favicon.ico holding the three PNGs.
let monogram;
try {
  monogram = monogramSource(colors);
} catch (error) {
  fail(error.message.replace(/^monogram: /, ''));
}
const tab = (side) => monogramSvg({ ...monogram, side });
writeFileSync(join(PUBLIC, svgIcon.name), tab(monogram.tileSide));
const tabPngs = [];
for (const { name, size } of favicons) {
  const bytes = await sharp(Buffer.from(tab(size)))
    .png({ compressionLevel: 9 })
    .toBuffer();
  const { width, height } = await sharp(bytes).metadata();
  if (width !== size || height !== size)
    fail(`${name} rendered at ${width} × ${height}, not ${size} × ${size}.`);
  writeFileSync(join(PUBLIC, name), bytes);
  tabPngs.push({ size, bytes });
}
writeFileSync(join(PUBLIC, icoIcon.name), icoFile(tabPngs));
console.log(
  `icons: tab icon: the first glyph of ${MONOGRAM_SOURCE} (sha256 ${monogram.sha256.slice(0, 12)}…, ${monogram.glyph.length} subpaths) in ${monogram.ink} on a ${monogram.tile} tile, radius ${(monogram.radius * monogram.tileSide).toFixed(0)}/${monogram.tileSide}, ${MONOGRAM_INK * 100} % high.`,
);

const iconFiles = iconFilesVersion(versionedIcons.map((name) => readFileSync(join(PUBLIC, name))));
const version = iconVersion(iconFiles);
const manifest = {
  name: 'ryft',
  short_name: 'ryft',
  description: 'Your whole health.',
  start_url: '/',
  scope: '/',
  display: 'browser',
  background_color: background,
  theme_color: background,
  icons: [
    { src: '/icon-192.png' + version, sizes: '192x192', type: 'image/png' },
    { src: '/icon-512.png' + version, sizes: '512x512', type: 'image/png' },
    { src: '/icon-maskable-512.png' + version, sizes: '512x512', type: 'image/png', purpose: 'maskable' },
  ],
};
writeFileSync(join(PUBLIC, 'site.webmanifest'), `${JSON.stringify(manifest, null, 2)}\n`);
writeRecord({
  path: icon.path,
  sha256: icon.sha256,
  tile: hex,
  monogram: {
    path: MONOGRAM_SOURCE,
    sha256: monogram.sha256,
    tilePath: MONOGRAM_TILE_SOURCE,
    tile: monogram.tile,
    ink: monogram.ink,
  },
  version: iconFiles,
});
console.log(
  `icons: ${versionedIcons.join(', ')}, site.webmanifest in public/ (?v=${iconFiles}); config/app-icon.json.`,
);

function fail(message) {
  console.error(`icons: ${message}`);
  process.exit(1);
}
