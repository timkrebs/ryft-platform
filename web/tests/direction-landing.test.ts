import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import matter from 'gray-matter';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import sharp from 'sharp';
import { Landing, betaCopy } from '../src/components/direction/Landing';
import { parse } from 'postcss';
import { describe, expect, it } from 'vitest';
import adminConfig from '../config/admin.json';
import en from '../messages/en.json';
import { builtHashes } from '../scripts/lib/csp.mjs';
import { IMAGES, SOURCE_DIR } from '../scripts/lib/direction-images.mjs';
import { allExcept, firebaseJson, jsRegExp } from '../scripts/lib/hosting.mjs';
import { brand } from '../src/components/direction/copy';
import { PICTURES } from '../src/components/direction/Picture';
import { localePath, ownPath } from '../src/lib/i18n';
import { BETA_OPEN, WAITLIST_OPEN } from '../src/lib/site';
const ROOT = resolve(import.meta.dirname, '..');
const read = (path: string) => readFileSync(join(ROOT, path), 'utf8');
describe('the app pictures', () => {
  const root = (path: string) => join(ROOT, path);

  it('are the script’s: PICTURES has the same ids and widths as scripts/lib/direction-images.mjs', () => {
    expect(Object.keys(PICTURES).sort()).toEqual(IMAGES.map((i) => i.id).sort());
    for (const image of IMAGES) {
      expect([...PICTURES[image.id as keyof typeof PICTURES].widths], image.id).toEqual(image.widths);
    }
  });

  // The files are built, not committed: prebuild runs the script (the built suite below checks them in out/).
  it('are made by the build from committed sources, git-ignored, and not upscaled', () => {
    expect(JSON.parse(read('package.json')).scripts.prebuild).toContain(
      'node scripts/direction-images.mjs --if-missing',
    );
    expect(read('.gitignore')).toMatch(/^\/public\/direction\/$/m);
    for (const image of IMAGES) {
      expect(existsSync(root(`${SOURCE_DIR}/${image.source}`)), image.source).toBe(true);
      expect(Math.max(...image.widths)).toBeLessThanOrEqual(
        PICTURES[image.id as keyof typeof PICTURES].width,
      );
    }
  });

  it('ships Today in the complete Apple iPhone 18 Pro Black portrait bezel', async () => {
    for (const width of [320, 640, 960])
      for (const ext of ['avif', 'webp']) {
        const image = sharp('public/studio/today-pro-' + width + '.' + ext);
        const height = Math.round((width * 2760) / 1350);
        expect(await image.metadata()).toMatchObject({ width, height, hasAlpha: true });
        const pixels = await image.ensureAlpha().raw().toBuffer();
        const pixel = (x: number, y: number) => [
          ...pixels.subarray(
            4 * (Math.floor(y * height) * width + Math.floor(x * width)),
            4 * (Math.floor(y * height) * width + Math.floor(x * width) + 1),
          ),
        ];
        expect(pixel(0, 0)[3]).toBe(0);
        // Apple island, surrounded by clear status area where the wider Figma island used to be.
        expect(pixel(0.5, 0.06)[0]).toBeLessThan(35);
        for (const x of [0.38, 0.62]) expect(pixel(x, 0.06)[0]).toBeGreaterThan(220);
        // The Recovery tile in the supplied export is green and opaque.
        const [r, g, b, a] = pixel(0.25, 0.39);
        expect(a).toBe(255);
        expect(g).toBeGreaterThan(Math.max(r, b));
      }
  });
  it('ships only responsive derivatives with the source IDs and no EXIF', async () => {
    const photos = JSON.parse(read('config/direction-landing.json'));
    expect(photos.stride.widths.at(-1)).toBeGreaterThanOrEqual(1600);
    expect(photos['dawn-portrait'].height).toBeGreaterThan(photos['dawn-portrait'].width);
    expect(photos['dawn-portrait'].widths).toContain(800);
    expect(readFileSync('public/studio/dawn-portrait-800.avif').length).toBeLessThanOrEqual(50000);
    expect(photos.dawn.source).toContain('10168171');
    expect(photos.stride.source).toContain('33995259');
    for (const [id, photo] of Object.entries(photos) as [string, { source: string; widths: number[] }][]) {
      expect(photo.source).toMatch(/pexels-.+-\d+\.jpg$/);
      for (const width of photo.widths)
        for (const ext of ['avif', 'webp']) {
          const { exif, width: w } = await sharp('public/studio/' + id + '-' + width + '.' + ext).metadata();
          expect(w).toBe(width);
          expect(exif).toBeUndefined();
        }
    }
  });
});

describe('Direction studio', () => {
  it('keeps colour and tracking on Direction tokens, with motion separate', () => {
    const css = parse(read('src/styles/direction-landing.css'));
    css.walkDecls((d) => {
      expect(d.value).not.toMatch(/#[a-f\d]{3,8}\b|\b(?:rgb|hsl|oklch)a?\(/i);
      expect(d.prop).not.toMatch(/^(?:animation|transition|will-change)/);
      if (d.prop === 'letter-spacing') expect(d.value).toContain('var(--direction-type-');
      if (d.prop === 'color') expect(d.value).toMatch(/^var\(--direction-(carbon|pure|muted)\)$/);
    });
  });
  // direction-device.test.ts covers the pin, timeline guards and animated properties.
  it('loads the phone stylesheet once on the shared home and leaves the next stage independent', () => {
    const home = ['Home', 'Landing']
      .map((file) => read('src/components/direction/' + file + '.tsx'))
      .join('\n');
    expect(home.match(/import ['"][^'"]*direction-device\.css['"]/g)).toHaveLength(1);
    const css = parse(read('src/styles/direction-device.css'));
    css.walkRules((rule) => {
      expect(rule.selector).not.toMatch(/\.dl-(?:runner|morning)\b|#how\b/);
    });
    css.walkDecls((decl) => {
      expect(decl.value).not.toMatch(/#[a-f\d]{3,8}\b|\b(?:rgb|hsl|oklch)a?\(/i);
      if (decl.prop === 'letter-spacing') expect(decl.value).toContain('var(--direction-type-');
      expect(decl.prop).not.toMatch(/^(?:-webkit-)?transition(?:-|$)/);
      if (/^(?:-webkit-)?animation(?:-|$)/.test(decl.prop)) expect(decl.value).not.toContain('infinite');
    });
  });

  it('tracks the science model and its neutral target band', () => {
    const scoring = read('../docs/SCORING.md');
    expect(scoring.match(/ModelVersion = "([^"]+)"/)![1]).toBe(
      matter(read('content/science/en.mdx')).data.model,
    );
    expect(scoring.includes('min = 40 + recovery')).toBe(true);
    expect(scoring.includes('max = 80 + recovery')).toBe(true);
  });
  for (const locale of ['en', 'de'] as const) {
    const english = locale === 'en';
    const html = renderToStaticMarkup(createElement<{ locale?: 'en' | 'de' }>(Landing, { locale }));
    const text = html.replace(/<[^>]*>/g, '').replace(/\s+/g, ' ');
    it(locale + ' shows the complete Today export with an external sample caption', () => {
      expect(html).not.toMatch(/dl-(today|brief|target|recovery|sleep)\b/);
      expect(html).not.toContain('dl-detail');
      const chapters = ['how', 'journal', 'workout', 'night'];
      const track = html.match(/<nav class="dl-track"[\s\S]*?<\/nav>/)?.[0] ?? '';
      expect([...track.matchAll(/href="#(.*?)"/g)].map((m) => m[1])).toEqual(chapters);
      expect(chapters.map((id) => html.indexOf('id="' + id + '"'))).toEqual(
        chapters.map((id) => html.indexOf('id="' + id + '"')).sort((a, b) => a - b),
      );
      for (const time of ['07:10', '12:30', '18:00', '23:38']) expect(track).toContain(time);
      expect(html).toContain(english ? '<em>today?</em>' : '<em>heute?</em>');
      expect(html).toContain('/studio/dawn-1920.avif');
      expect(html).toContain('/studio/dawn-portrait-800.avif');
      expect(html).toContain('/studio/stride-1920.avif');
      for (const chart of ['dl-hrv', 'dl-gauge', 'dl-timeline', 'dl-stages', 'dl-log'])
        expect(html).toContain(chart);
      expect(html.match(/fetchpriority="high"/gi)).toHaveLength(1);
      const phone = html.match(/<figure class="dl-device">([\s\S]*?)<\/figure>/)?.[1] ?? '';
      expect(phone).toContain('src="/studio/today-pro-640.webp"');
      expect(phone).toContain('width="960" height="1963"');
      expect(phone).toMatch(/fetchpriority="low"/i);
      expect(phone).toContain('loading="eager"');
      for (const width of [320, 640, 960])
        for (const ext of ['avif', 'webp'])
          expect(phone).toContain('/studio/today-pro-' + width + '.' + ext + ' ' + width + 'w');
      expect(phone).toContain(
        '</picture><figcaption>' +
          (english ? 'Design preview · Sample data' : 'Designvorschau · Beispieldaten') +
          '</figcaption>',
      );
    });
    it(locale + ' makes the product, sample scales and score explanations readable without a script', () => {
      expect(text).toContain(english ? 'How hard today?' : 'Wie viel geht heute?');
      for (const term of [
        'RYFT',
        'iPhone',
        'Apple Health',
        'Workout',
        english ? 'sleep' : 'Schlaf',
        english ? 'recovery' : 'Erholung',
      ])
        expect(text.slice(0, 540).toLowerCase()).toContain(term.toLowerCase());
      for (const anchor of ['scores', 'how', 'beta']) expect(html).toContain('id="' + anchor + '"');
      for (const term of english
        ? [
            '7h 32m',
            '8h 17m',
            '91% of your sleep need',
            '7 nights with HRV',
            '7 days with a measured resting heart rate',
            'Coffee or no coffee?',
            'at least 5 days in each group',
          ]
        : [
            '7 Std. 32 Min.',
            '8 Std. 17 Min.',
            '91 % deines Schlafbedarfs',
            '7 Nächte mit HRV',
            '7 Tage mit gemessenem Ruhepuls',
            'Heute mit Koffein?',
            'mindestens fünf Tage mit und fünf ohne Koffein',
          ])
        expect(text).toContain(term);
      const journal = html.split('id="journal"')[1]!.split('id="workout"')[0]!;
      expect(journal.match(/class="dl-days"/g)).toHaveLength(2);
      for (const row of journal.split('class="dl-days"').slice(1)) {
        expect(row.split('</div>')[0]!.match(/<i /g)).toHaveLength(5);
      }
      expect(journal).toContain(english ? 'next morning' : 'nächsten Morgen');
      expect(journal).toContain(english ? 'averages the Recovery scores' : 'Mittelwert der Erholungswerte');
      expect(journal).toContain(english ? 'can’t tell you the cause' : 'erklärt noch nicht die Ursache');
      const workout = html.split('id="workout"')[1]!.split('id="night"')[0]!;
      expect(workout).toContain(english ? 'after your run and lifts' : 'nach Lauf und Krafttraining');
      expect(workout).toContain(english ? 'rest timer' : 'Pausentimer');
      expect(workout).toContain(english ? '12.4' : '12,4');
      expect(workout).toContain(english ? '12.2–16.2' : '12,2–16,2');
      expect(text).not.toMatch(/Readiness|Fuel|Strain\s*\d+%/);
      for (const term of [
        '82%',
        'HRV',
        '68 ms',
        english ? '0–21' : '0 bis 21',
        english ? '12.2–16.2' : '12,2–16,2',
      ])
        expect(text).toContain(term);
      expect(html.match(/type="radio"/g)).toHaveLength(3);
      expect(html.match(/checked=""/g)).toHaveLength(1);
      expect(html).not.toMatch(/<(?:form|script|style|button)\b|\sstyle=/);
      for (const score of ['recovery', 'strain', 'sleep'])
        expect(html).toContain('href="/science#' + score + '"');
      expect(html).toContain('href="' + ownPath(locale, WAITLIST_OPEN ? '/beta#waitlist' : '/beta') + '"');
      expect(html).toContain('href="' + localePath(locale, '/privacy') + '"');

      expect(text).toContain(english ? 'missing signal' : 'Fehlt ein Signal');
      expect(text.match(/(?:45|25|5) %/g)).toEqual(['45 %', '25 %', '25 %', '5 %']);
      expect(text).toContain(betaCopy(BETA_OPEN, locale).card);
      for (const open of [false, true]) expect(betaCopy(open, locale).hero).not.toMatch(/\bryft\b/);
      if (english) {
        for (const str of [
          en.home.scores.disclaimer,
          en.home.privacy.items[0].body,
          en.landing.privacyExport,
          en.home.privacy.items[2].body,
        ])
          expect(text).toContain(brand(str));
      } else expect(text).toContain('RYFT ist eine Wellness-App, kein Medizinprodukt.');
    });
  }
});
const OUT = join(ROOT, 'out');
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

function* files(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* files(p);
    else yield p;
  }
}

describe.skipIf(!built)('the built homes (/ and /de)', () => {
  // The page without React's `<!-- -->` text separators.
  const page = () => readFileSync(join(OUT, 'index.html'), 'utf8').replace(/<!--[\s\S]*?-->/g, '');
  const html = built ? [...files(OUT)].filter((f) => f.endsWith('.html')) : [];

  it('contains static, local, indexable landing pages', () => {
    for (const html of [page(), read('out/de.html')]) {
      expect(html).not.toMatch(/<meta name="robots" content="noindex/);
      expect(html.match(/<h1[\s>]/g)).toHaveLength(1);
      expect(html).not.toMatch(/<script\b|<style\b|<form\b|<iframe\b|\sstyle\s*=/i);
      for (const [, url] of html.matchAll(/\s(?:src|href|action|srcset)="(https?:\/\/[^"]+)"/gi))
        expect(url).toMatch(/^https:\/\/legal\.ryftlab\.de(?:\/|$)/);
      const imgs = html.match(/<img\b[^>]*>/g) ?? [];
      expect(imgs).toHaveLength(7);
      expect(imgs[6]).toContain('/studio/stride-');
      expect(imgs[0]).toContain('/studio/dawn-');
      expect(imgs[1]).toContain('/studio/today-pro-640.webp');
      for (const [index, img] of imgs.entries()) {
        for (const attr of ['alt', 'width', 'height', 'sizes']) expect(img).toContain(attr + '="');
        expect(img).toContain(index > 1 ? 'loading="lazy"' : 'loading="eager"');
        expect(/fetchpriority="high"/i.test(img)).toBe(index === 0);
      }
    }
  });
  it('are in the sitemap and robots.txt blocks nothing; no page links to /preview any more', () => {
    const sitemap = read('out/sitemap.xml');
    for (const url of ['https://legal.ryftlab.de/', 'https://legal.ryftlab.de/de'])
      expect(sitemap).toContain(`<loc>${url}</loc>`);
    expect(sitemap).not.toContain('preview');
    expect(read('out/robots.txt')).toContain('Sitemap: https://legal.ryftlab.de/sitemap.xml');
    expect(read('out/robots.txt')).not.toMatch(/preview|disallow/i);
    expect(html.length).toBeGreaterThan(10);
    for (const f of html) {
      expect(
        /(?:href|src|action)="[^"]*\/preview(?:[/"?#])/.test(readFileSync(f, 'utf8')),
        `${f} links to /preview`,
      ).toBe(false);
    }
  });

  it('are served by the marketing CSP and no other: one CSP rule matches / and /de', () => {
    const { hashes, adminHashes } = builtHashes(OUT);
    const config = firebaseJson({ hashes, adminHashes, config: adminConfig });
    const headerRules = config.hosting.headers as { regex: string; headers: { key: string }[] }[];
    const hasCsp = (r: (typeof headerRules)[number]) =>
      r.headers.some((h) => h.key === 'Content-Security-Policy');
    for (const path of ['/', '/de']) {
      const matching = headerRules.filter((r) => hasCsp(r) && jsRegExp(r.regex).test(path));
      expect(
        matching.map((r) => r.regex),
        path,
      ).toEqual([`^/${allExcept('admin')}$`]);
    }
    expect(headerRules.some((r) => hasCsp(r) && /preview/.test(r.regex))).toBe(false);
  });

  it('names only files that are in out/: every source and image of every picture', () => {
    const urls = new Set<string>();
    for (const [, set] of page().matchAll(/\ssrcset="([^"]+)"/gi)) {
      for (const candidate of set!.split(',')) urls.add(candidate.trim().split(/\s+/)[0]!);
    }
    for (const [, src] of page().matchAll(/<img\b[^>]*\ssrc="([^"]+)"/g)) urls.add(src!);
    expect(urls.size).toBeGreaterThanOrEqual(16);
    for (const url of urls) {
      expect(url, url).toMatch(/^\/(?:direction|studio)\/[a-z-]+-\d+\.(?:avif|webp)$/);
      expect(existsSync(join(OUT, url)), url).toBe(true);
    }
  });
});
