import { readFileSync } from 'node:fs';
import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import sharp from 'sharp';
import { describe, expect, it } from 'vitest';
import { DirectionAbout } from '../src/components/direction/About';
import { homes, howHref } from '../src/lib/direction-home';
import { localePath, ownPath } from '../src/lib/i18n';

const { getElementsByTagName: tags, getElementById, textContent } = DomUtils;

describe.each(['en', 'de'] as const)('About in %s', (locale) => {
  const de = locale === 'de';
  const doc = parseDocument(renderToStaticMarkup(createElement(DirectionAbout, { locale })));
  const main = getElementById('main', doc.children)!;
  const copy = textContent(main);
  const links = tags('a', main.children).map((a) => a.attribs.href);

  it('uses the localized shell and static, keyboard-accessible content', () => {
    expect(tags('script', doc.children)).toHaveLength(0);
    expect(tags('h1', main.children)).toHaveLength(1);
    expect(copy).toContain(de ? 'Über RYFT' : 'About RYFT');
    expect(main.attribs.tabindex).toBe('-1');
    const menu = getElementById('menu', doc.children)!;
    expect(menu.attribs.popover).toBe('auto');
    expect(tags('a', menu.children).map((a) => a.attribs.href)).toEqual(
      expect.arrayContaining([howHref(locale), homes[locale] + '#faq', ownPath(de ? 'en' : 'de', '/about')]),
    );
    expect(tags('footer', doc.children)).toHaveLength(1);
  });

  it('explains limitations and links to the current product and published documents', () => {
    expect(copy).toContain(de ? 'Nacht' : 'overnight');
    expect(copy).toContain(de ? 'Medizinprodukt' : 'medical device');
    expect(copy).not.toMatch(/TestFlight|2027/);
    expect(copy).toMatch(/check-in/i);
    expect(copy).toMatch(/export/i);
    expect(copy).toContain(de ? 'Konto löschen' : 'delete your account');
    expect(links).toEqual(
      expect.arrayContaining([
        '/science',
        ownPath(locale, '/beta') + '#sources',
        localePath(locale, '/privacy'),
        localePath(locale, '/impressum'),
      ]),
    );
  });

  it('marks up only visible company details and gives technology enquiries a localized subject', () => {
    const orgs = DomUtils.findAll(
      (node) => node.attribs.itemtype === 'https://schema.org/Organization',
      main.children,
    );
    expect(orgs).toHaveLength(1);
    const org = orgs[0];
    const prop = (name: string) => DomUtils.findOne((node) => node.attribs.itemprop === name, org.children);
    expect(textContent(prop('name')!)).toBe('RYFT Lab UG (haftungsbeschränkt)');
    expect(textContent(prop('addressLocality')!)).toBe('Übersee');
    expect(textContent(prop('addressRegion')!)).toBe(de ? 'Bayern' : 'Bavaria');
    expect(textContent(prop('addressCountry')!)).toBe(de ? 'Deutschland' : 'Germany');
    expect(textContent(org)).toContain('Tim Krebs');
    expect(textContent(org)).toContain(de ? 'Geschäftsführer' : 'Managing director');
    expect(prop('founder')).toBeNull();
    expect(prop('alternateName')).toBeNull();
    const partners = getElementById('partnerships', main.children)!;
    const detail = textContent(partners);
    for (const source of ['Apple Health', 'Garmin', 'Suunto', 'HRV']) expect(detail).toContain(source);
    expect(detail).toContain(de ? 'noch nicht verfügbar' : 'neither is available');
    expect(detail).toMatch(de ? /Zustimmung/ : /permission/);
    expect(textContent(partners)).toMatch(de ? /geplant/ : /planned/);
    const contact = tags('a', partners.children).find((a) => a.attribs.href.startsWith('mailto:'))!;
    expect(textContent(contact)).toBe('support@ryftlab.de');
    expect(decodeURIComponent(contact.attribs.href)).toBe(
      'mailto:support@ryftlab.de?subject=' +
        (de ? 'Technologiepartnerschaft mit RYFT' : 'Technology partnership with RYFT'),
    );
  });
});

it('ships sized, responsive local photographs and prioritizes only the runners', async () => {
  const doc = parseDocument(renderToStaticMarkup(createElement(DirectionAbout, { locale: 'en' })));
  const images = tags('img', doc.children);
  expect(images.map((img) => img.attribs.loading)).toEqual(['eager', 'lazy']);
  expect(images[0].attribs.fetchpriority).toBe('high');
  const pictures = tags('picture', doc.children);
  expect(pictures).toHaveLength(2);
  for (const picture of pictures) {
    const sources = tags('source', picture.children);
    expect(sources.map((source) => source.attribs.type)).toContain('image/avif');
    expect(sources.map((source) => source.attribs.type)).toContain('image/webp');
    for (const { attribs } of sources) {
      expect(attribs.sizes).toBeTruthy();
      for (const candidate of attribs.srcset.split(', ')) {
        const [path, width] = candidate.split(' ');
        expect(path).toMatch(/^\/studio\/about-[a-z-]+-\d+\.(avif|webp)$/);
        const file = readFileSync('public' + path);
        const metadata = await sharp(file).metadata();
        expect(metadata.width + 'w').toBe(width);
        expect(metadata.exif).toBeUndefined();
        if (attribs.media && width === '800w' && attribs.type === 'image/avif') {
          expect(file.byteLength).toBeLessThanOrEqual(14000);
        }
      }
    }
  }
});
