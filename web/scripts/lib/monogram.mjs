// The tab icon: the "R" monogram of the app's onboarding tile (the owner's choice, 2026-12-21), a Volt R on a Carbon
// tile with the tile's corner radius. Everything it is drawn from is read from the app at web/.app-ref, never typed here:
//   the R        the first glyph of Ryft/Direction/Design/Generated/DirectionWordmark.swift (the Figma export's
//                vector wordmark, a SwiftUI Shape), so it stays a vector at every size
//   the tile     DirectionOnboardingMetrics.deviceTile and .deviceRadius (60 pt, radius 19)
//   the colours  DirectionColor.swift's carbon (tile) and volt (R), through scripts/lib/direction-colors.mjs
// The only number chosen here is MONOGRAM_INK, the R's height in the tile. scripts/icons.mjs writes favicon.svg,
// favicon-{16,32,48}.png (each rendered from the vector at its size) and favicon.ico from it;
// tests/app-icon.test.ts redraws them from the app and compares.
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { appDir, sha256 } from './app-icon.mjs';

/** The Swift Shape the R is cut from, relative to the app. */
export const MONOGRAM_SOURCE = 'Ryft/Direction/Design/Generated/DirectionWordmark.swift';

/** The onboarding metrics with the tile's side and corner radius, relative to the app. */
export const MONOGRAM_TILE_SOURCE = 'Ryft/Direction/Design/DirectionOnboardingMetrics.swift';

/** The tile's colour and the R's, as Direction token names. */
export const MONOGRAM_TILE_COLOR = 'carbon';
export const MONOGRAM_INK_COLOR = 'volt';

/**
 * The R's height as a share of the tile's side. The app's tile sets the R in a title style (about a third of
 * the tile); at 16 px that is a 5 px letter, so the tab icon draws it larger: 10 px at 16, 20 at 32, 30 at 48.
 */
export const MONOGRAM_INK = 0.625;

const NUMBER = String.raw`(-?\d+(?:\.\d+)?)`;
const POINT = String.raw`CGPoint\(x: ${NUMBER}, y: ${NUMBER}\)`;

/**
 * The subpaths of a generated Shape's `path(in:)`, in its own units: `{ start, segments }`, each segment
 * `{ op: 'L' | 'Q' | 'C', to, controls }`. Throws on a `path.` call it doesn't know, so nothing is skipped silently.
 * @param {string} swift
 */
export function parseShapePath(swift) {
  const calls = [...swift.matchAll(/^\s*path\.(\w+)\((.*)\)\s*$/gm)];
  if (!calls.length) throw new Error('monogram: no path. calls in the Shape');
  // A call wrapped over several lines doesn't match the one-line pattern: fail rather than drop it.
  const lines = swift.split('\n').filter((line) => /^\s*path\.(?!applying\b)/.test(line));
  if (lines.length !== calls.length) {
    throw new Error(`monogram: ${lines.length - calls.length} path. call(s) not on one line`);
  }
  const point = (text, label) => {
    const match = new RegExp(`${label}: ${POINT}`).exec(text);
    if (!match) throw new Error(`monogram: no ${label} point in "${text}"`);
    return [Number(match[1]), Number(match[2])];
  };
  const subpaths = [];
  let current = null;
  for (const [, call, args] of calls) {
    if (call === 'move') {
      current = { start: point(args, 'to'), segments: [] };
      subpaths.push(current);
      continue;
    }
    if (!current) throw new Error(`monogram: path.${call} before path.move`);
    if (call === 'addLine') current.segments.push({ op: 'L', to: point(args, 'to'), controls: [] });
    else if (call === 'addQuadCurve') {
      current.segments.push({ op: 'Q', to: point(args, 'to'), controls: [point(args, 'control')] });
    } else if (call === 'addCurve') {
      const controls = [point(args, 'control1'), point(args, 'control2')];
      current.segments.push({ op: 'C', to: point(args, 'to'), controls });
    } else if (call === 'closeSubpath') current = null;
    else throw new Error(`monogram: path.${call} is not supported`);
  }
  return subpaths;
}

/** The box of every point and control point: `[x0, y0, x1, y1]`. */
export function bounds(subpaths) {
  const points = subpaths.flatMap((s) => [s.start, ...s.segments.flatMap((g) => [...g.controls, g.to])]);
  const xs = points.map(([x]) => x);
  const ys = points.map(([, y]) => y);
  return [Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)];
}

/**
 * The first glyph: the first subpath and every following one that starts inside its box (the R's leg). The next
 * glyph's first subpath starts outside it (the Y's stem), and ends the glyph.
 */
export function firstGlyph(subpaths) {
  if (!subpaths.length) throw new Error('monogram: the Shape has no subpath');
  const [x0, y0, x1, y1] = bounds([subpaths[0]]);
  const glyph = [subpaths[0]];
  for (const subpath of subpaths.slice(1)) {
    const [x, y] = subpath.start;
    if (x < x0 || x > x1 || y < y0 || y > y1) break;
    glyph.push(subpath);
  }
  return glyph;
}

/** The tile's side and corner radius from DirectionOnboardingMetrics: `{ side, radius }`. */
export function parseTile(swift) {
  const value = (name) => {
    const match = new RegExp(`static let ${name}: CGFloat = ${NUMBER}`).exec(swift);
    if (!match) throw new Error(`monogram: DirectionOnboardingMetrics.${name} not found`);
    return Number(match[1]);
  };
  const side = value('deviceTile');
  const radius = value('deviceRadius');
  if (!(side > 0) || !(radius >= 0) || radius > side / 2) {
    throw new Error(`monogram: the tile ${side} with radius ${radius} is not a rounded square`);
  }
  return { side, radius };
}

const format = (n) => {
  const text = n.toFixed(3).replace(/\.?0+$/, '');
  return text === '-0' ? '0' : text;
};

/**
 * The tile as SVG, `side` units square: the rounded tile in `tile`, the glyph in `ink`, `MONOGRAM_INK` of the side
 * high and centred, its box's left and top edges on whole units (whole pixels when `side` is a raster's size).
 * @param {{ glyph: ReturnType<typeof parseShapePath>, side: number, radius: number, tile: string, ink: string }} o
 *   `radius` is a share of the side (19 / 60 for the app's tile).
 */
export function monogramSvg({ glyph, side, radius, tile, ink }) {
  const [x0, y0, x1, y1] = bounds(glyph);
  const scale = (side * MONOGRAM_INK) / (y1 - y0);
  const left = Math.round((side - (x1 - x0) * scale) / 2);
  const top = Math.round((side - (y1 - y0) * scale) / 2);
  const at = ([x, y]) => `${format(left + (x - x0) * scale)} ${format(top + (y - y0) * scale)}`;
  const d = glyph
    .map(
      (s) =>
        `M${at(s.start)}` +
        s.segments.map((g) => `${g.op}${[...g.controls, g.to].map(at).join(' ')}`).join('') +
        'Z',
    )
    .join('');
  const r = format(side * radius);
  return (
    `<svg xmlns="http://www.w3.org/2000/svg" width="${side}" height="${side}" viewBox="0 0 ${side} ${side}">` +
    `<rect width="${side}" height="${side}" rx="${r}" fill="${tile}"/><path fill="${ink}" d="${d}"/></svg>\n`
  );
}

/**
 * Everything the monogram is drawn from, read from the app: the glyph, the tile (radius as a share of the side), the
 * colours and the R's source hash (the onboarding metrics change often, so the drift test redraws the SVG from them
 * instead of pinning their hash). Throws when a file is missing or unreadable.
 * @param {Record<string, string>} colors the app's Direction colours (scripts/lib/direction-colors.mjs)
 */
export function monogramSource(colors, app = appDir()) {
  const read = (path) => {
    const file = join(app, path);
    if (!existsSync(file)) throw new Error(`monogram: ${file} not found (set RYFT_APP_DIR).`);
    return readFileSync(file);
  };
  const shape = read(MONOGRAM_SOURCE);
  const metrics = read(MONOGRAM_TILE_SOURCE);
  const tile = colors[MONOGRAM_TILE_COLOR];
  const ink = colors[MONOGRAM_INK_COLOR];
  if (!tile || !ink) {
    throw new Error(
      `monogram: the app's Direction colours have no ${MONOGRAM_TILE_COLOR} or ${MONOGRAM_INK_COLOR}`,
    );
  }
  const { side, radius } = parseTile(metrics.toString('utf8'));
  return {
    glyph: firstGlyph(parseShapePath(shape.toString('utf8'))),
    tileSide: side,
    radius: radius / side,
    tile,
    ink,
    sha256: sha256(shape),
  };
}

/**
 * An ICO file holding these PNGs (PNG entries, read by every current browser, Safari's ImageIO included).
 * @param {{ size: number, bytes: Buffer }[]} images sizes 1..256
 */
export function icoFile(images) {
  const header = Buffer.alloc(6 + 16 * images.length);
  header.writeUInt16LE(0, 0); // reserved
  header.writeUInt16LE(1, 2); // 1 = icon
  header.writeUInt16LE(images.length, 4);
  let offset = header.length;
  images.forEach(({ size, bytes }, i) => {
    if (!(size >= 1 && size <= 256)) throw new Error(`monogram: an ICO entry can't be ${size} px`);
    const entry = 6 + 16 * i;
    header.writeUInt8(size % 256, entry); // width, 0 = 256
    header.writeUInt8(size % 256, entry + 1); // height
    header.writeUInt8(0, entry + 2); // no palette
    header.writeUInt8(0, entry + 3); // reserved
    header.writeUInt16LE(1, entry + 4); // colour planes
    header.writeUInt16LE(32, entry + 6); // bits per pixel
    header.writeUInt32LE(bytes.length, entry + 8);
    header.writeUInt32LE(offset, entry + 12);
    offset += bytes.length;
  });
  return Buffer.concat([header, ...images.map(({ bytes }) => bytes)]);
}

/** The entries of an ICO file: `{ size, bits, bytes }` (the tests read favicon.ico with it). */
export function parseIco(buffer) {
  if (buffer.readUInt16LE(0) !== 0 || buffer.readUInt16LE(2) !== 1)
    throw new Error('monogram: not an ICO file');
  const count = buffer.readUInt16LE(4);
  return Array.from({ length: count }, (_, i) => {
    const entry = 6 + 16 * i;
    const size = buffer.readUInt8(entry) || 256;
    const length = buffer.readUInt32LE(entry + 8);
    const offset = buffer.readUInt32LE(entry + 12);
    return { size, bits: buffer.readUInt16LE(entry + 6), bytes: buffer.subarray(offset, offset + length) };
  });
}

/**
 * The `?v=` of every icon URL: the first 12 hex of the SHA-256 over the icon files' hashes, in order. It changes
 * with any of the files, so a browser that cached one fetches the new one (the old version was the app icon's hash
 * alone, which the monogram doesn't move).
 * @param {Buffer[]} files
 */
export function iconFilesVersion(files) {
  return sha256(Buffer.from(files.map((bytes) => sha256(bytes)).join('\n'))).slice(0, 12);
}
