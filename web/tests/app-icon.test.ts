import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import sharp from 'sharp';
import { describe, expect, it } from 'vitest';
import {
  APP_ICON_SET,
  appDir,
  appIcon,
  hasAppIconSet,
  readRecord,
  sha256,
  TILE_COLOR,
  tileProblem,
} from '../scripts/lib/app-icon.mjs';
import { directionColors, parseDirectionColors } from '../scripts/lib/direction-colors.mjs';

// Browser, touch, install and OG artwork share the app source recorded in config/app-icon.json.

type Entry = { filename?: string; size?: string; scale?: string; appearances?: object[] };

/** An app with an AppIcon set of these entries; `files` are written, the rest stay missing. */
function app(images: Entry[], files = images.map((i) => i.filename).filter(Boolean) as string[]) {
  const dir = mkdtempSync(join(tmpdir(), 'ryft-app-'));
  mkdirSync(join(dir, APP_ICON_SET), { recursive: true });
  writeFileSync(join(dir, APP_ICON_SET, 'Contents.json'), JSON.stringify({ images }));
  for (const f of files) writeFileSync(join(dir, APP_ICON_SET, f), `png ${f}`);
  return dir;
}
const dark = [{ appearance: 'luminosity', value: 'dark' }];

describe('appDir() finds the app', () => {
  const web = resolve(import.meta.dirname, '..');

  it('takes --app <dir> or --app=<dir> over RYFT_APP_DIR, and ../../app without either', () => {
    expect(appDir({ RYFT_APP_DIR: '/env' }, ['--app', '/flag'])).toBe('/flag');
    expect(appDir({ RYFT_APP_DIR: '/env' }, ['--app=/flag'])).toBe('/flag');
    expect(appDir({ RYFT_APP_DIR: '/env' }, [])).toBe('/env');
    expect(appDir({}, ['--app', 'rel'])).toBe(join(web, 'rel'));
    expect(appDir({}, [])).toBe(resolve(web, '../../app'));
  });

  it('fails on --app without a directory', () => {
    expect(() => appDir({}, ['--app'])).toThrow(/--app needs a directory/);
    expect(() => appDir({}, ['--app', '--other'])).toThrow(/--app needs a directory/);
    expect(() => appDir({}, ['--app='])).toThrow(/--app needs a directory/);
  });
});

describe('appIcon() picks the source', () => {
  it('takes the largest image, in pixels (points × scale)', () => {
    const dir = app([
      { filename: 'small.png', size: '60x60', scale: '3x' },
      { filename: 'store.png', size: '1024x1024' },
      { filename: 'mid.png', size: '512x512', scale: '1x' },
    ]);
    const icon = appIcon(dir);
    expect(icon.path).toBe(`${APP_ICON_SET}/store.png`);
    expect(icon.pixels).toBe(1024);
    expect(icon.sha256).toBe(sha256(Buffer.from('png store.png')));
  });

  it('prefers the entry without appearances when the sizes tie, wherever it is listed', () => {
    const dir = app([
      { filename: 'dark.png', size: '1024x1024', appearances: dark },
      { filename: 'any.png', size: '1024x1024' },
    ]);
    expect(appIcon(dir).path).toBe(`${APP_ICON_SET}/any.png`);
  });

  it('fails when the set or the file is missing, or a size is unreadable', () => {
    const empty = mkdtempSync(join(tmpdir(), 'ryft-app-'));
    expect(hasAppIconSet(empty)).toBe(false);
    expect(() => appIcon(empty)).toThrow(/Contents\.json not found/);
    expect(() => appIcon(app([{ filename: 'gone.png', size: '1024x1024' }], []))).toThrow(
      /gone\.png not found/,
    );
    expect(() => appIcon(app([]))).toThrow(/lists no image/);
    expect(() => appIcon(app([{ filename: 'odd.png', size: 'large' }]))).toThrow(/no size/);
  });
});

// The shape of the app's Ryft/Direction/Design/DirectionColor.swift, cut to three tokens.
const swift = (hexes = ['0xF2F2F4', '0x151515', '0xD1FA38']) => `import SwiftUI

enum DirectionColorToken: String, CaseIterable {
    case cloud, carbon, volt

    var hex: UInt32 {
        switch self {
        case .cloud: ${hexes[0]} // screen ground
        case .carbon: ${hexes[1]} // text
        case .volt: ${hexes[2]} // primary button
        }
    }

    var color: Color { DirectionColor.color(hex: hex) }
}

enum DirectionColor {
    static let volt = DirectionColorToken.volt.color
}
`;

describe('parseDirectionColors() reads the app’s Direction colours (web D34)', () => {
  it('returns every declared token as lower-case hex, in order', () => {
    expect(parseDirectionColors(swift())).toEqual({
      cloud: '#f2f2f4',
      carbon: '#151515',
      volt: '#d1fa38',
    });
  });

  it('fails when a token has no six-digit value, or the enum is missing', () => {
    for (const volt of ['Color.green', '0xD1FA3']) {
      const text = swift(['0xF2F2F4', '0x151515', volt]);
      expect(() => parseDirectionColors(text)).toThrow(/volt is not declared/);
    }
    expect(() => parseDirectionColors('enum Other {}\n')).toThrow(/DirectionColorToken not found/);
  });
});

describe('tileProblem() holds the icon’s tile to the app’s volt (web D34)', () => {
  const colors = parseDirectionColors(swift());

  it('passes the app’s volt, in either case', () => {
    expect(TILE_COLOR).toBe('volt');
    expect(tileProblem('#d1fa38', colors)).toBeNull();
    expect(tileProblem('#D1FA38', colors)).toBeNull();
  });

  it('fails on any other tile: the old Nocturne background, white, a near miss', () => {
    for (const tile of ['#0a0c0b', '#ffffff', '#d1fa39']) {
      expect(tileProblem(tile, colors)).toMatch(/the tile is .*, the app's volt #d1fa38/);
    }
  });

  it('fails when the app has no volt to check against', () => {
    expect(tileProblem('#d1fa38', { cloud: '#f2f2f4' })).toMatch(/have no volt/);
  });
});

describe('the icons in public/', () => {
  const fullBleed = [
    ['favicon-16.png', 16],
    ['favicon-32.png', 32],
    ['favicon-48.png', 48],
    ['apple-touch-icon.png', 180],
    ['icon-192.png', 192],
    ['icon-512.png', 512],
  ] as const;
  const icons = [...fullBleed, ['icon-maskable-512.png', 512] as const];
  it.each(icons)('%s is %i px square and opaque, like the app’s icon', async (name, size) => {
    const { width, height, hasAlpha } = await sharp(join('public', name)).metadata();
    expect([width, height]).toEqual([size, size]);
    expect(hasAlpha).toBe(false);
  });

  const dir = appDir(process.env, []);
  it.skipIf(!hasAppIconSet(dir))('matches the app pixels at every full-bleed size', async () => {
    const { bytes } = appIcon(dir);
    for (const [name, size] of fullBleed) {
      const expected = await sharp(bytes).resize(size, size).removeAlpha().raw().toBuffer();
      const actual = await sharp(join('public', name)).raw().toBuffer();
      expect(sha256(actual), name).toBe(sha256(expected));
    }
  });

  it('keeps the legacy SVG URL on the same artwork', () => {
    const svg = readFileSync('public/favicon.svg', 'utf8');
    expect(svg).toContain(readFileSync('public/favicon-48.png').toString('base64'));
  });

  it('lists the versioned install icons generated from the same app icon', () => {
    const manifest = JSON.parse(readFileSync('public/site.webmanifest', 'utf8'));
    const version = '?v=' + readRecord().sha256.slice(0, 12);
    expect(manifest.icons).toEqual([
      { src: '/icon-192.png' + version, sizes: '192x192', type: 'image/png' },
      { src: '/icon-512.png' + version, sizes: '512x512', type: 'image/png' },
      { src: '/icon-maskable-512.png' + version, sizes: '512x512', type: 'image/png', purpose: 'maskable' },
    ]);
  });

  // The tile the record names is the committed icons' corner: the full-bleed icons and the maskable
  // one (full bleed, or padded with the same colour) all start with it (web D34).
  it('all icons have the recorded tile colour in their corner', async () => {
    const tile = readRecord().tile;
    expect(tile, 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref').toMatch(/^#[0-9a-f]{6}$/);
    for (const [name] of icons) {
      const { data } = await sharp(join('public', name))
        .extract({ left: 0, top: 0, width: 1, height: 1 })
        .removeAlpha()
        .raw()
        .toBuffer({ resolveWithObject: true });
      const corner = `#${[...data.subarray(0, 3)].map((v) => v.toString(16).padStart(2, '0')).join('')}`;
      expect(corner, name).toBe(tile);
    }
  });

  // The manifest keeps the tokens' background, not the tile (web D34). A pin bump that moves the
  // background reaches the tokens (make web-tokens), but the manifest only through `npm run icons`.
  it('site.webmanifest carries the tokens’ background', () => {
    const tokens = JSON.parse(readFileSync('src/styles/tokens.json', 'utf8'));
    const manifest = JSON.parse(readFileSync('public/site.webmanifest', 'utf8'));
    const fix = 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref';
    expect(manifest.background_color, fix).toBe(tokens.colors.background.dark);
    expect(manifest.theme_color, fix).toBe(tokens.colors.background.dark);
  });
});

describe('config/app-icon.json', () => {
  const record = readRecord();

  it('names a PNG of the set, and the icons and the OG card come from the same file', () => {
    expect(record.path).toMatch(/^Ryft\/Assets\.xcassets\/AppIcon\.appiconset\/[^/]+\.png$/);
    expect(record.sha256).toMatch(/^[0-9a-f]{64}$/);
    expect(record.ogSha256, 'run `npm run og`').toBe(record.sha256);
  });

  // The drift check. Like tokens:check and the mark's drift test it needs the app (RYFT_APP_DIR,
  // ../../app by default): skipped without it, an error in CI, which checks the app out at the
  // commit in web/.app-ref. A pin bump that brings another icon fails here until `npm run icons`
  // and `npm run og` ran against that commit.
  // The environment only: never the test runner's own argv.
  const dir = appDir(process.env, []);
  const present = hasAppIconSet(dir);
  if (!present && process.env.CI) {
    it('finds the app’s icon', () => {
      throw new Error(`${join(dir, APP_ICON_SET)} not found (set RYFT_APP_DIR).`);
    });
    return;
  }
  it.skipIf(!present)('matches the app’s largest icon', () => {
    const icon = appIcon(dir);
    const fix = 'run `npm run icons` and `npm run og` with RYFT_APP_DIR at web/.app-ref';
    expect(record.path, `the app's largest icon is another file: ${fix}`).toBe(icon.path);
    expect(record.sha256, `the app's icon changed: ${fix}`).toBe(icon.sha256);
    expect(record.ogSha256, `the OG card has another icon: ${fix}`).toBe(icon.sha256);
  });

  // The tile colour comes from the app's source, never from this file (web D34).
  it.skipIf(!present)('records the app’s volt as the tile', () => {
    const fix = 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref';
    expect(tileProblem(record.tile ?? '(none)', directionColors(dir)), fix).toBeNull();
  });
});
