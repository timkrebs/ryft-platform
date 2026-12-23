import { createHash } from 'node:crypto';
import { existsSync, readFileSync } from 'node:fs';
import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import sharp from 'sharp';
import { describe, expect, it } from 'vitest';
import { directionPageMetadata } from '@/components/direction/Pages';
import { directionDocumentMetadata } from '@/components/direction/Documents';
import { DirectionNav } from '@/components/direction/Shell';
import { homes } from '@/lib/direction-home';
import { ownPath, publishedGermanPaths } from '@/lib/i18n';
import { SITE_URL, BETA_OPEN, WAITLIST_OPEN } from '@/lib/site';
import tokens from '@/styles/tokens.json';

export function directionDiscoveryTests() {
  it('does not advertise a fixed set of daily scores in fallback descriptions', async () => {
    for (const metadata of [
      directionPageMetadata,
      await directionDocumentMetadata('en', 'support'),
      await directionDocumentMetadata('de', 'support'),
    ]) {
      expect(metadata.description).toContain('RYFT');
      expect(metadata.description).not.toMatch(
        /Readiness|Bereitschaft|four (daily )?scores|vier (tägliche )?Werte/i,
      );
    }
  });

  const built = existsSync('out/index.html') && existsSync('out/de.html');
  /** The exported file of a path: the home is index.html, every other page `<path>.html`. */
  const fileOf = (pathname: string) => (pathname === '/' ? 'out/index.html' : 'out' + pathname + '.html');
  for (const locale of ['en', 'de'] as const) {
    const path = homes[locale];
    const other = locale === 'en' ? 'de' : 'en';
    it(`keeps the ${locale} share card legible on the dark side of the photograph`, async () => {
      const file = 'public/og/direction-' + locale + '.png';
      // Compare the unshaded side with the dawn source. Leave room for the
      // small resampling differences between Chromium and sharp.
      const region = { left: 668, width: 440, height: 630 };
      const [photo, rendered] = await Promise.all([
        sharp('public/studio/dawn-1440.webp')
          .resize(1200, 800)
          .extract({ ...region, top: 124 })
          .raw()
          .toBuffer(),
        sharp(file)
          .extract({ ...region, top: 0 })
          .removeAlpha()
          .raw()
          .toBuffer(),
      ]);
      const error = photo.reduce((sum, value, i) => sum + Math.abs(value - rendered[i]), 0);
      expect(error / photo.length).toBeLessThan(4);
      const card = sharp(file);
      const { data, info } = await card
        .extract({ left: 0, top: 0, width: 520, height: 630 })
        .removeAlpha()
        .raw()
        .toBuffer({ resolveWithObject: true });
      const { pure, volt } = tokens.direction.colors;
      const count = (hex: string, from: number, to: number) => {
        const rgb = Number.parseInt(hex.slice(1), 16);
        let matches = 0;
        for (let i = from * info.width * 3; i < to * info.width * 3; i += 3) {
          if (data.readUIntBE(i, 3) === rgb) matches++;
        }
        return matches;
      };
      expect(count(pure, 0, 150)).toBeGreaterThan(500);
      expect(count(pure, 150, 480)).toBeGreaterThan(8000);
      expect(count(volt, 480, 630)).toBeGreaterThan(300);
      const mean = data.reduce((sum, value) => sum + value, 0) / data.length;
      expect(mean).toBeLessThan(90);
    });
    it(`keeps the ${locale} home menu and the section links on the same fragment channel`, () => {
      const doc = parseDocument(
        renderToStaticMarkup(
          createElement(DirectionNav, {
            locale,
            home: path,
            alternate: homes[other],
            how: '#how',
            faq: '#faq',
          }),
        ),
      );
      const panel = DomUtils.getElementById('menu', doc.children)!;
      const trigger = DomUtils.getElementById('navigation', doc.children)!;
      expect(trigger.attribs['aria-label']).toBe(locale === 'en' ? 'Menu' : 'Menü');
      expect(trigger.attribs.href).toBe('#menu');
      expect(panel.attribs.popover).toBeUndefined();
      expect(
        DomUtils.getElementsByTagName('a', doc.children).some((a) => a.attribs.href === '#navigation'),
      ).toBe(true);
      expect(DomUtils.getElementsByTagName('a', panel.children).map((a) => a.attribs.href)).toEqual([
        '#how',
        '/science',
        '#faq',
        ownPath(locale, '/about'),
        homes[other],
      ]);
    });
    it(`provides a native ${locale} menu for cross-page links`, () => {
      const doc = parseDocument(renderToStaticMarkup(createElement(DirectionNav, { locale, home: path })));
      const buttons = DomUtils.getElementsByTagName('button', doc.children);
      expect(buttons).toHaveLength(1);
      const trigger = buttons[0].attribs;
      expect(trigger['aria-label']).toBe(locale === 'en' ? 'Menu' : 'Menü');
      expect(DomUtils.getElementById(trigger.popovertarget, doc.children)?.attribs.popover).toBe('auto');
    });
    it(`links to the ${locale} beta once, with a language switch`, () => {
      const doc = parseDocument(
        renderToStaticMarkup(createElement(DirectionNav, { locale, home: path, alternate: homes[other] })),
      );
      const links = DomUtils.getElementsByTagName('a', doc.children);
      const beta = links.filter(
        (a) => a.attribs.href === ownPath(locale, WAITLIST_OPEN ? '/beta#waitlist' : '/beta'),
      );
      expect(beta).toHaveLength(1);
      expect(DomUtils.textContent(beta[0])).toBe(
        WAITLIST_OPEN
          ? locale === 'en'
            ? 'Join waitlist'
            : 'Zur Warteliste'
          : locale === 'en'
            ? BETA_OPEN
              ? 'Join the beta'
              : 'Beta details'
            : BETA_OPEN
              ? 'Beta beitreten'
              : 'Beta-Infos',
      );
      expect(links.find((a) => a.attribs.hreflang === other)?.attribs.href).toBe(homes[other]);
    });
    describe.skipIf(!built)(path, () => {
      const read = () => parseDocument(readFileSync(fileOf(path), 'utf8'));
      it('shares one content-hashed base sheet', () => {
        const doc = read();
        const styles = DomUtils.getElementsByTagName('link', doc.children).filter(
          (el) => el.attribs.rel === 'stylesheet',
        );
        // Base, shell, landing, motion, then the home-only device overrides.
        expect(styles).toHaveLength(5);
        const device = styles.filter((el) =>
          readFileSync('out' + el.attribs.href, 'utf8').includes('.dl-rail'),
        );
        expect(device).toHaveLength(1);
        expect(device[0]).toBe(styles.at(-1));
        const partsHtml = readFileSync('out/parts.html', 'utf8');
        expect(partsHtml).not.toContain(device[0].attribs.href);
        // The parts page imports the same three files and retains the original links.
        const parts = parseDocument(partsHtml);
        const original = DomUtils.getElementsByTagName('link', parts.children)
          .filter((el) => el.attribs.rel === 'stylesheet')
          .slice(0, 3)
          .map((el) => readFileSync('out' + el.attribs.href, 'utf8'));
        const css = original.join('\n');
        expect(css).not.toMatch(/@import/i);
        // Every url() is relative to the chunk directory, where the joined sheet also lives (web D38).
        for (const [, url] of css.matchAll(/url\(\s*["']?([^"')]+)/gi)) expect(url).toMatch(/^\.\.\/media\//);
        const hash = createHash('sha256').update(css).digest('hex').slice(0, 16);
        const href = '/_next/static/chunks/direction-base-' + hash + '.css';
        expect(styles[0].attribs.href).toBe(href);
        expect(readFileSync('out' + href, 'utf8')).toBe(css);
        expect(partsHtml).not.toContain(href);
      });
      it('prioritizes the full-bleed runner while loading Today eagerly', () => {
        const doc = read();
        const hero = DomUtils.findOne(
          (el) => el.attribs.class?.split(/\s+/).includes('dl-hero') ?? false,
          doc.children,
        );
        expect(hero).toBeDefined();
        const title = DomUtils.getElementsByTagName('h1', hero!.children)[0];
        expect(DomUtils.textContent(title).trim()).toBe(
          locale === 'en' ? 'How hard today?' : 'Wie viel geht heute?',
        );
        const images = DomUtils.getElementsByTagName('img', hero!.children);
        expect(images).toHaveLength(2);
        const runner = images.find((img) => img.attribs.src.startsWith('/studio/dawn-'));
        const portraits = DomUtils.getElementsByTagName('source', hero!.children).filter(
          (source) => source.attribs.media === '(max-width: 759px)',
        );
        expect(portraits.map((source) => source.attribs.type)).toEqual(['image/avif', 'image/webp']);
        for (const source of portraits) {
          expect(source.attribs.sizes).toBe('100vw');
          expect(source.attribs.srcset).toMatch(/dawn-portrait-800\.(avif|webp) 800w/);
        }
        // Lighthouse selects this file at mobile density. Keep the high-effort encode.
        expect(readFileSync('out/studio/dawn-portrait-800.avif').length).toBeLessThanOrEqual(14000);
        const closing = DomUtils.findOne((el) => el.attribs.id === 'beta', doc.children);
        const stride = DomUtils.getElementsByTagName('img', closing!.children)[0];
        expect(stride.attribs.src).toMatch(/^\/studio\/stride-\d+\.webp$/);
        expect(stride.attribs.loading).toBe('lazy');
        const phone = images.find((img) => img.attribs.src.startsWith('/studio/today-pro-'));
        expect(runner?.attribs.fetchpriority).toBe('high');
        expect(phone?.attribs.fetchpriority).toBe('low');
        for (const img of images) {
          expect(img.attribs.loading).toBe('eager');
          expect(img.attribs.src).toMatch(/^\/(?!\/)/);
          expect(existsSync('out' + img.attribs.src)).toBe(true);
        }
      });
      it('publishes indexable, localized metadata with the pair as hreflang', async () => {
        const doc = read();
        const tags = (name: string) => DomUtils.getElementsByTagName(name, doc.children);
        const meta = (key: string) =>
          tags('meta').find((m) => (m.attribs.property ?? m.attribs.name) === key)?.attribs.content;
        expect(tags('html')[0].attribs.lang).toBe(locale);
        expect(meta('robots')).toBeUndefined();
        // Next writes the root's URL without the trailing slash (https://legal.ryftlab.de).
        const abs = (p: string) => (p === '/' ? SITE_URL : SITE_URL + p);
        expect(tags('link').find((l) => l.attribs.rel === 'canonical')?.attribs.href).toBe(abs(path));
        expect(
          Object.fromEntries(
            tags('link')
              .filter((l) => l.attribs.hreflang)
              .map((l) => [l.attribs.hreflang, l.attribs.href]),
          ),
        ).toEqual({ en: abs(homes.en), de: abs(homes.de), 'x-default': abs(homes.en) });
        const title = DomUtils.textContent(tags('title')[0]);
        expect(title).toContain('RYFT');
        expect(title).toContain(locale === 'en' ? 'recovery' : 'Erholung');
        expect(meta('description')).toContain('Apple Health');
        // Illustrative UI in the Today artwork is not a product claim.
        const claim = /\bFuel\b|(?:Strain|Belastung)\s*[:·]?\s*\d+(?:[.,]\d+)?\s*%/i;
        for (const text of [title, meta('description'), meta('og:image:alt'), meta('twitter:image:alt')]) {
          expect(text).not.toMatch(claim);
        }
        expect(meta('og:url')).toBe(abs(path));
        expect(meta('og:locale')).toBe(locale === 'en' ? 'en_GB' : 'de_DE');
        expect(meta('twitter:card')).toBe('summary_large_image');
        const image = '/og/direction-' + locale + '.png';
        for (const prefix of ['og', 'twitter']) {
          expect(meta(prefix + ':image')).toBe(SITE_URL + image);
          expect(meta(prefix + ':title')).toBe(title);
          expect(meta(prefix + ':description')).toBe(meta('description'));
          expect(meta(prefix + ':image:alt')).toContain(
            locale === 'en' ? 'RYFT — How hard today?' : 'RYFT — Wie viel geht heute?',
          );
        }
        expect(await sharp('out' + image).metadata()).toMatchObject({
          width: 1200,
          height: 630,
          format: 'png',
        });
      });
      it('keeps every landing destination on the site and resolves its fragment', () => {
        const doc = read();
        for (const link of DomUtils.getElementsByTagName('a', doc.children)) {
          const href = link.attribs.href;
          expect(href).not.toMatch(/^(?:https?:)?\/\//i);
          const target = new URL(href, SITE_URL + path);
          expect(target.origin, href).toBe(SITE_URL);
          expect(target.pathname, href).not.toMatch(/^\/preview(?:\/|$)/);
          if (target.pathname.startsWith('/de/')) {
            expect(publishedGermanPaths.has(target.pathname.slice('/de'.length)), href).toBe(true);
          }
          const file = fileOf(target.pathname);
          expect(existsSync(file), href).toBe(true);
          if (target.hash) {
            const dest = parseDocument(readFileSync(file, 'utf8'));
            expect(
              DomUtils.findAll(
                (e) => e.attribs.id === decodeURIComponent(target.hash.slice(1)),
                dest.children,
              ),
              href,
            ).toHaveLength(1);
          }
        }
      });
      it('describes the app with visible text and no commercial claims', () => {
        const doc = read();
        const apps = DomUtils.findAll(
          (e) => 'itemscope' in e.attribs && e.attribs.itemtype === 'https://schema.org/MobileApplication',
          doc.children,
        );
        expect(apps).toHaveLength(1);
        const fields = DomUtils.findAll((e) => 'itemprop' in e.attribs, apps[0].children);
        const data = Object.fromEntries(
          fields.map((e) => [e.attribs.itemprop, DomUtils.textContent(e).trim()]),
        );
        expect(data).toMatchObject({
          name: 'RYFT',
          operatingSystem: 'iOS',
          applicationCategory: expect.stringMatching(/fitness/i),
          description: expect.stringContaining('Apple Health'),
        });
        expect(Object.keys(data).sort()).toEqual([
          'applicationCategory',
          'description',
          'inLanguage',
          'name',
          'operatingSystem',
          'publisher',
          'url',
        ]);
        expect(DomUtils.getElementsByTagName('script', doc.children)).toHaveLength(0);
      });
    });
  }
}
