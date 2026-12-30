import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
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
import { iconColors, parseDirectionColors } from '../scripts/lib/direction-colors.mjs';
import {
  bounds,
  firstGlyph,
  icoFile,
  iconFilesVersion,
  MONOGRAM_INK,
  MONOGRAM_INK_COLOR,
  MONOGRAM_SOURCE,
  MONOGRAM_TILE_COLOR,
  MONOGRAM_TILE_SOURCE,
  monogramSource,
  monogramSvg,
  parseIco,
  parseShapePath,
  parseTile,
} from '../scripts/lib/monogram.mjs';
import { favicons, versionedIcons } from '../src/lib/icon-links.mjs';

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

describe('tileProblem() holds the icon’s tile to the app’s warmWhite (web D34)', () => {
  const colors = { warmWhite: '#fafaf7' };

  it('passes the app’s warmWhite, in either case', () => {
    expect(TILE_COLOR).toBe('warmWhite');
    expect(tileProblem('#fafaf7', colors)).toBeNull();
    expect(tileProblem('#FAFAF7', colors)).toBeNull();
  });

  it('fails on any other tile: the old Nocturne background, white, a near miss', () => {
    for (const tile of ['#0a0c0b', '#ffffff', '#fafaf8']) {
      expect(tileProblem(tile, colors)).toMatch(/the tile is .*, the app's warmWhite #fafaf7/);
    }
  });

  it('fails when the app has no warmWhite to check against', () => {
    expect(tileProblem('#fafaf7', { cloud: '#f2f2f4' })).toMatch(/have no warmWhite/);
  });
});

describe('the icons in public/', () => {
  // The tab icons are the R monogram (below); these stay the app's icon.
  const fullBleed = [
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

  it('lists the versioned install icons generated from the same app icon', () => {
    const manifest = JSON.parse(readFileSync('public/site.webmanifest', 'utf8'));
    const version = '?v=' + readRecord().version;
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

// The generated Shape's form (app Ryft/Direction/Design/Generated/DirectionWordmark.swift), cut to an R-like glyph
// of two subpaths and the next glyph's first subpath.
const shape = `struct DirectionWordmark: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: 1, y: 4))
        path.addLine(to: CGPoint(x: 9, y: 4))
        path.addQuadCurve(to: CGPoint(x: 13, y: 8), control: CGPoint(x: 13, y: 4))
        path.addLine(to: CGPoint(x: 1, y: 17))
        path.closeSubpath()
        path.move(to: CGPoint(x: 5.5, y: 11))
        path.addLine(to: CGPoint(x: 14, y: 17))
        path.closeSubpath()
        path.move(to: CGPoint(x: 19.5, y: 17))
        path.addCurve(to: CGPoint(x: 23, y: 10), control1: CGPoint(x: 20, y: 12), control2: CGPoint(x: 22, y: 11))
        path.closeSubpath()
        let transform = CGAffineTransform(a: rect.width / 56.08, b: 0, c: 0, d: rect.height / 21.08,
                                          tx: rect.minX, ty: rect.minY)
        return path.applying(transform)
    }
}
`;

describe('the R monogram (scripts/lib/monogram.mjs)', () => {
  it('reads the Shape’s subpaths, lines and curves with their control points', () => {
    const subpaths = parseShapePath(shape);
    expect(subpaths).toHaveLength(3);
    expect(subpaths[0].start).toEqual([1, 4]);
    expect(subpaths[0].segments[1]).toEqual({ op: 'Q', to: [13, 8], controls: [[13, 4]] });
    expect(subpaths[2].segments[0]).toEqual({
      op: 'C',
      to: [23, 10],
      controls: [
        [20, 12],
        [22, 11],
      ],
    });
  });

  it('fails on a path call it doesn’t know, never skipping it', () => {
    expect(() => parseShapePath(shape.replace('path.closeSubpath()', 'path.addArc(center: .zero)'))).toThrow(
      /path\.addArc is not supported/,
    );
    expect(() => parseShapePath('struct S {}')).toThrow(/no path\. calls/);
    const wrapped = shape.replace(
      'path.addLine(to: CGPoint(x: 14, y: 17))',
      'path.addLine(\n            to: CGPoint(x: 14, y: 17))',
    );
    expect(() => parseShapePath(wrapped)).toThrow(/1 path\. call\(s\) not on one line/);
  });

  it('includes the separate leg after the other letters and rejects missing parts', () => {
    const source = `Path { path in
        path.move(to: CGPoint(x: 0, y: 1))
        path.closeSubpath()
    }
    Path { path in
        path.move(to: CGPoint(x: 92, y: 2))
        path.closeSubpath()
    }
    Path { path in
        path.move(to: CGPoint(x: 31, y: 25))
        path.closeSubpath()
    }
    var r = paths[0]
    r.addPath(paths[2])`;
    expect(firstGlyph(source).map((part) => part.start)).toEqual([
      [0, 1],
      [31, 25],
    ]);
    expect(() => firstGlyph(source.replace('paths[2]', 'paths[4]'))).toThrow(/leg/);
  });

  it('reads the tile’s side and radius, and fails without them', () => {
    const metrics = 'static let deviceTile: CGFloat = 60\n    static let deviceRadius: CGFloat = 19\n';
    expect(parseTile(metrics)).toEqual({ side: 60, radius: 19 });
    expect(() => parseTile('static let deviceTile: CGFloat = 60')).toThrow(/deviceRadius not found/);
    expect(() => parseTile(metrics.replace('= 19', '= 31'))).toThrow(/not a rounded square/);
  });

  it('keeps the glyph and optical alignment proportional at small sizes', () => {
    const glyph = parseShapePath(shape).slice(0, 2);
    const svg = monogramSvg({ glyph, side: 16, radius: 19 / 60, tile: '#d1fa38', ink: '#151515' });
    expect(svg).toContain('viewBox="0 0 16 16"');
    expect(svg).toContain('<rect width="16" height="16" rx="5.067" fill="#d1fa38"/>');
    expect(MONOGRAM_INK * 16).toBe(9.6);
    expect(svg).toContain(
      '<path fill="#151515" d="M3.36 3.2L9.268 3.2Q12.222 3.2 12.222 6.154L3.36 12.8ZM6.683 8.369L12.96 12.8Z"/>',
    );
  });

  it('writes an ICO of PNG entries that reads back byte for byte', () => {
    const images = [16, 32, 256].map((size) => ({ size, bytes: Buffer.from(`png ${size}`) }));
    const entries = parseIco(icoFile(images));
    expect(entries.map(({ size, bits }) => [size, bits])).toEqual([
      [16, 32],
      [32, 32],
      [256, 32],
    ]);
    entries.forEach(({ bytes }, i) => expect(bytes.equals(images[i].bytes)).toBe(true));
    expect(() => icoFile([{ size: 512, bytes: Buffer.from('x') }])).toThrow(/can't be 512 px/);
  });

  it('versions the icon URLs by every file: one changed byte gives another ?v=', () => {
    const files = [Buffer.from('a'), Buffer.from('b')];
    expect(iconFilesVersion(files)).toMatch(/^[0-9a-f]{12}$/);
    expect(iconFilesVersion([Buffer.from('a'), Buffer.from('c')])).not.toBe(iconFilesVersion(files));
  });
});

/** The RGBA pixels of a PNG. */
const rgba = async (input: Buffer | string) =>
  sharp(input).ensureAlpha().raw().toBuffer({ resolveWithObject: true });
const hexAt = (data: Buffer, i: number) =>
  `#${[...data.subarray(i, i + 3)].map((v) => v.toString(16).padStart(2, '0')).join('')}`;

describe('the tab icons: the R monogram', () => {
  const record = readRecord();

  it('uses the D3 ink on the app’s warm white tile', () => {
    expect(MONOGRAM_TILE_COLOR).toBe('warmWhite');
    expect(MONOGRAM_INK_COLOR).toBe('d3Ink');
    expect(record.monogram).toMatchObject({ tile: '#fafaf7', ink: '#101114' });
  });

  it.each([16, 32, 48])(
    'favicon-%i.png is square, transparent outside the rounded tile, the R on the tile',
    async (size) => {
      const { data, info } = await rgba(`public/favicon-${size}.png`);
      expect([info.width, info.height]).toEqual([size, size]);
      expect(data[3], 'the top-left corner').toBe(0);
      // Above the R, in the middle of the top edge: the tile, opaque.
      const top = (1 * size + size / 2) * 4;
      expect(hexAt(data, top)).toBe(record.monogram.tile);
      expect(data[top + 3]).toBe(255);
      let ink = 0;
      for (let i = 0; i < data.length; i += 4)
        if (hexAt(data, i) === record.monogram.ink && data[i + 3] === 255) ink++;
      expect(ink / (size * size), 'the share of R pixels').toBeGreaterThan(0.1);
    },
  );

  it('favicon.svg is a vector: a path, no embedded raster', () => {
    const svg = readFileSync('public/favicon.svg', 'utf8');
    expect(svg).toMatch(
      /^<svg xmlns="http:\/\/www\.w3\.org\/2000\/svg"[^>]*><rect [^>]*\/><path [^>]*\/><\/svg>\n$/,
    );
    expect(svg).not.toMatch(/<image|data:/);
    expect(svg).toMatch(/<rect [^>]*fill="#fafaf7"/);
    expect(svg).toMatch(/<path [^>]*fill="#101114"/);
  });

  it.skipIf(!hasAppIconSet(appDir(process.env, [])))(
    'keeps the outline, counter and leg of the iOS icon',
    async () => {
      const { bytes } = appIcon(appDir(process.env, []));
      const app = await sharp(bytes).resize(180).removeAlpha().raw().toBuffer();
      const tab = await sharp('public/favicon.svg', { density: 216 })
        .resize(180)
        .removeAlpha()
        .raw()
        .toBuffer();
      // Compare the central square, excluding the transparent rounded corners.
      let mismatches = 0;
      for (let y = 27; y < 153; y++)
        for (let x = 22; x < 158; x++) {
          const i = 3 * (y * 180 + x);
          if (app[i] < 128 !== tab[i] < 128) mismatches++;
        }
      expect(mismatches).toBeLessThan(100);
    },
  );

  it('favicon.ico holds favicon-16, -32 and -48.png byte for byte', () => {
    const entries = parseIco(readFileSync('public/favicon.ico'));
    expect(entries.map(({ size }) => size)).toEqual(favicons.map(({ size }) => size));
    for (const [i, { name }] of favicons.entries()) {
      expect(entries[i].bytes.equals(readFileSync(join('public', name))), name).toBe(true);
    }
  });

  it('every icon URL’s ?v= is the hash of the icon files as committed', () => {
    const files = versionedIcons.map((name) => readFileSync(join('public', name)));
    expect(record.version, 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref').toBe(
      iconFilesVersion(files),
    );
  });

  // The drift check for the R: the app's glyph, tile and colours redraw the committed files.
  const dir = appDir(process.env, []);
  const present = existsSync(join(dir, MONOGRAM_SOURCE));
  if (!present && process.env.CI) {
    it('finds the app’s R', () => {
      throw new Error(`${join(dir, MONOGRAM_SOURCE)} not found (set RYFT_APP_DIR).`);
    });
    return;
  }
  const fix = 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref';
  it.skipIf(!present)('records the app’s R, its tile and its colours', () => {
    const source = monogramSource(iconColors(dir), dir);
    expect(record.monogram, fix).toEqual({
      path: MONOGRAM_SOURCE,
      sha256: source.sha256,
      tilePath: MONOGRAM_TILE_SOURCE,
      tile: source.tile,
      ink: source.ink,
    });
    expect(
      source.glyph.map((part) => part.start),
      fix,
    ).toEqual([
      [0, 60],
      [24, 34],
      [31, 25],
    ]);
    expect(bounds(source.glyph), fix).toEqual([0, 0, 76, 60]);
  });

  it.skipIf(!present)('favicon.svg and the PNGs are the app’s R, drawn at each size', async () => {
    const source = monogramSource(iconColors(dir), dir);
    expect(readFileSync('public/favicon.svg', 'utf8'), fix).toBe(
      monogramSvg({ ...source, side: source.tileSide }),
    );
    for (const { name, size } of favicons) {
      const expected = await rgba(Buffer.from(monogramSvg({ ...source, side: size })));
      const actual = await rgba(join('public', name));
      // librsvg's anti-aliasing may differ by a step between machines; the shape may not. Compared premultiplied:
      // at a low alpha the straight colour of an edge pixel means little and may differ a lot.
      const premultiplied = (data: Buffer, i: number) =>
        i % 4 === 3 ? data[i] : (data[i] * data[i - (i % 4) + 3]) / 255;
      let worst = 0;
      for (let i = 0; i < actual.data.length; i++) {
        worst = Math.max(worst, Math.abs(premultiplied(actual.data, i) - premultiplied(expected.data, i)));
      }
      expect(worst, `${name}: ${fix}`).toBeLessThanOrEqual(8);
    }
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
  it.skipIf(!present)('records the app’s warm white as the tile', () => {
    const fix = 'run `npm run icons` with RYFT_APP_DIR at web/.app-ref';
    expect(tileProblem(record.tile ?? '(none)', iconColors(dir)), fix).toBeNull();
  });
});
