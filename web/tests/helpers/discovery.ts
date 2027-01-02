import { marketingPaths } from '../../scripts/lib/hosting.mjs';
import { readFileSync } from 'node:fs';
import { DomUtils, parseDocument } from 'htmlparser2';
import { describe, expect, it } from 'vitest';
import { SITE_URL } from '@/lib/site';

const read = (file: string) => readFileSync('out/' + file, 'utf8');
function page(path: string) {
  const doc = parseDocument(read((path === '/' ? 'index' : path.slice(1)) + '.html'));
  const tags = (name: string) => DomUtils.getElementsByTagName(name, doc.children);
  const meta = (key: string) =>
    tags('meta').find(({ attribs: a }) => (a.property ?? a.name) === key)?.attribs.content;
  const canonical = tags('link').find((e) => e.attribs.rel === 'canonical')?.attribs.href;
  return { doc, tags, meta, canonical };
}

const snippets = [
  ['/', /sleep.*recovery.*workout.*iPhone/i, /Apple Health.*sleep need.*strength/i],
  ['/de', /Schlaf.*Erholung.*Training.*iPhone/, /Apple Health.*Schlafbedarf.*Krafttraining/],
  ['/about', /About RYFT Lab/, /strength and endurance/],
  ['/de/about', /Über RYFT Lab/, /Kraft- und Ausdauer/],
  ['/beta', /iPhone.*TestFlight/, /Apple Health/],
  ['/de/beta', /iPhone.*TestFlight/, /Apple Health/],
  ['/science', /recovery.*strain.*sleep/i, /HRV.*sleep need/i],
  ['/faq', /FAQ.*Apple Health/, /watch.*ring.*recovery/i],
  ['/support', /Support.*Apple Health/, /sign in.*report a problem/i],
] as const;

export function discoveryTests() {
  describe('Search and social snippets', () => {
    it.each(snippets)('%s describes the page consistently', (path, titlePattern, descriptionPattern) => {
      const { tags, meta } = page(path);
      const title = DomUtils.textContent(tags('title')[0]);
      const description = meta('description')!;
      expect(title.match(/\bRYFT\b/g)).toHaveLength(1);
      expect(title).toMatch(titlePattern);
      expect(description).toMatch(descriptionPattern);
      expect(description.length).toBeLessThanOrEqual(165);
      expect(meta('keywords')).toBeUndefined();
      const german = path.startsWith('/de');
      const about = path.endsWith('/about');
      const art = about ? 'about' : 'direction';
      const alt = about
        ? german
          ? 'Über RYFT – Zwei Laufende werfen lange Schatten.'
          : 'About RYFT – Two runners cast long shadows.'
        : german
          ? 'RYFT — Wie viel geht heute? Ein Läufer im Morgenlicht.'
          : 'RYFT — How hard today? A runner on a sunlit road at dawn.';
      for (const prefix of ['og', 'twitter']) {
        expect(meta(prefix + ':image')).toBe(SITE_URL + '/og/' + art + (german ? '-de.png' : '-en.png'));
        expect(meta(prefix + ':image:alt')).toBe(alt);
        expect(meta(prefix + ':title')).toBe(title);
        expect(meta(prefix + ':description')).toBe(description);
      }
    });
    it('uses a distinct title and description per destination', () => {
      const pages = snippets.map(([path]) => page(path));
      expect(new Set(pages.map((p) => DomUtils.textContent(p.tags('title')[0]))).size).toBe(pages.length);
      expect(new Set(pages.map((p) => p.meta('description'))).size).toBe(pages.length);
    });
  });
  it.each(['/', '/de'])('connects %s to the bilingual guide and a single publisher', (path) => {
    const { tags, doc } = page(path);
    const links = DomUtils.getElementsByTagName('link', tags('head')[0].children).filter(
      (e) => e.attribs.rel === 'describedby',
    );
    expect(links.map((e) => e.attribs)).toEqual([
      { rel: 'describedby', href: '/llms.txt', type: 'text/plain' },
    ]);
    const app = DomUtils.findOne(
      (e) => e.attribs.itemtype === 'https://schema.org/MobileApplication',
      doc.children,
    )!;
    expect(app.attribs.itemid).toBe(SITE_URL + '/#app');
    const prop = (key: string) => DomUtils.findOne((e) => e.attribs.itemprop === key, app.children)!.attribs;
    expect(prop('url').href).toBe(SITE_URL + path);
    expect(prop('inLanguage').content).toBe(tags('html')[0].attribs.lang);
    const publisher = prop('publisher').href;
    expect(publisher).toBe(SITE_URL + '/about#company');
    const about = page(path === '/' ? '/about' : '/de/about');
    const orgs = DomUtils.findAll(
      (e) => e.attribs.itemtype === 'https://schema.org/Organization',
      about.doc.children,
    );
    expect(orgs).toHaveLength(1);
    expect(orgs[0].attribs.itemid).toBe(publisher);
    expect(DomUtils.getElementById('company', orgs[0].children)).toBeTruthy();
    expect(DomUtils.textContent(orgs[0])).toContain('RYFT Lab UG (haftungsbeschränkt)');
    expect(DomUtils.findOne((e) => e.attribs.itemprop === 'url', orgs[0].children)?.attribs.href).toBe(
      about.canonical,
    );
  });
  it('points only to canonical, published pages and real anchors', () => {
    const guide = read('llms.txt');
    expect(guide).toContain('RYFT Lab UG (haftungsbeschränkt)');
    expect(guide).toMatch(/Apple Health.*HRV/);
    expect(guide).toContain('Schlafbedarf');
    expect(guide).not.toMatch(/admin|preview|20\d\d|TODO|\uFFFD/i);
    const links = Array.from(guide.matchAll(/\]\(([^)]+)\)/g), (m) => m[1]);
    expect(links.sort()).toEqual(
      [
        ...snippets.map(([path]) => path),
        '/privacy',
        '/science#recovery',
        '/science#sleep',
        '/science#strain',
        '/beta#sources',
        '/de/beta#sources',
        '/faq#scores-and-signals',
      ]
        .map((p) => SITE_URL + p)
        .sort(),
    );
    for (const href of links) {
      const { pathname, hash } = new URL(href);
      const { canonical, meta, doc } = page(pathname);
      expect(new URL(canonical!).href).toBe(SITE_URL + pathname);
      expect(read('sitemap.xml').includes('<loc>' + SITE_URL + pathname + '</loc>')).toBe(
        !marketingPaths.includes(pathname),
      );
      expect(meta('robots')).toBeUndefined();
      if (hash)
        expect(
          DomUtils.findAll((e) => e.attribs.id === hash.slice(1), doc.children),
          href,
        ).toHaveLength(1);
    }
    expect(read('robots.txt')).toMatch(/User-Agent: \*\s+Allow: \/\s/);
    for (const doc of ['support', 'impressum', 'privacy', 'terms', 'website-privacy']) {
      const path = '/de/' + doc;
      expect(page(path).meta('robots')).toBeUndefined();
      expect(page(path).canonical).toBe(SITE_URL + path);
      expect(read('sitemap.xml')).toContain('<loc>' + SITE_URL + path + '</loc>');
    }
  });
}
