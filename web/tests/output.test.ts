import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import matter from 'gray-matter';
import { DomUtils, parseDocument } from 'htmlparser2';
import { describe, expect, it } from 'vitest';
import { discoveryTests } from './helpers/discovery';
import adminConfig from '../config/admin.json';
import appIcon from '../config/app-icon.json';
import fonts from '../config/fonts.json';
import { adminPolicy, builtHashes, policy } from '../scripts/lib/csp.mjs';
import { frontOf } from '../scripts/lib/german-paths.mjs';
import { sitePolicyVersion } from '../scripts/lib/policy.mjs';
import {
  WAITLIST_RULE,
  marketingRule,
  marketingPaths,
  firebaseJson,
  germanPublished,
} from '../scripts/lib/hosting.mjs';
import { brand } from '../src/components/direction/copy';
import { isBetaOpen, WAITLIST_OPEN } from '../src/lib/site';
import en from '../messages/en.json';
import tokens from '../src/styles/tokens.json';

// Checks on the built site (out/). Skipped before a build unless REQUIRE_OUT=1 (CI).
const OUT = 'out';
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

function* files(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* files(p);
    else yield p;
  }
}

const isAdminPage = (f: string) => relative(OUT, f) === 'admin.html';

type HeaderRule = { regex: string; headers: { key: string; value: string }[] };

/** The built firebase.json's header rules (what Hosting serves by, web D19). */
const builtRules = (): HeaderRule[] => JSON.parse(readFileSync('firebase.json', 'utf8')).hosting.headers;

/** The CSP the built firebase.json sets on the rule with this pattern ('' when it sets none). */
function builtCsp(regex: string): string {
  const rule = builtRules().find((r) => r.regex === regex);
  return rule?.headers.find((h) => h.key === 'Content-Security-Policy')?.value ?? '';
}
const MARKETING_RULE = marketingRule(WAITLIST_OPEN);
const ADMIN_RULE = '^/admin$';

describe.skipIf(!built)('built site', () => {
  discoveryTests();
  const html = built ? [...files(OUT)].filter((f) => f.endsWith('.html')) : [];

  it('exports the current app icons on every page, including both 404s', () => {
    const version = '?v=' + appIcon.version;
    const tabs = [...[16, 32, 48].map((size) => `/favicon-${size}.png${version}`), `/favicon.svg${version}`];
    const touch = '/apple-touch-icon.png' + version;
    // Not linked, asked for by browsers on their own: at the root of both exports, so it never 404s.
    for (const dir of [OUT, join(OUT, 'science/docs')]) {
      expect(readFileSync(join(dir, 'favicon.ico')).equals(readFileSync('public/favicon.ico')), dir).toBe(
        true,
      );
    }
    const manifest = '/site.webmanifest' + version;
    expect(html).toEqual(expect.arrayContaining(['out/404.html', 'out/science/docs/404.html']));
    for (const dir of [OUT, join(OUT, 'science/docs')]) {
      for (const url of [...tabs, touch, ...(dir === OUT ? [manifest] : [])]) {
        const name = url.split('?')[0];
        expect(readFileSync(join(dir, name)).equals(readFileSync(join('public', name))), url).toBe(true);
      }
    }
    for (const file of html) {
      const doc = parseDocument(readFileSync(file, 'utf8'));
      const links = DomUtils.getElementsByTagName('link', doc.children);
      const hrefs = (rel: string) =>
        links.filter((link) => link.attribs.rel === rel).map((link) => link.attribs.href);
      expect(hrefs('icon'), file).toEqual(tabs);
      const svg = links.find(
        (link) => link.attribs.rel === 'icon' && link.attribs.href.startsWith('/favicon.svg'),
      );
      expect(svg?.attribs.type, file).toBe('image/svg+xml');
      expect(hrefs('apple-touch-icon'), file).toEqual([touch]);
      if (!file.startsWith('out/science/docs/') && !isAdminPage(file)) {
        expect(hrefs('manifest'), file).toEqual([manifest]);
      }
    }
  });

  it('lists local published documents and never a marketing redirect', () => {
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    const urls = Array.from(sitemap.matchAll(/<loc>([^<]+)<\/loc>/g), (m) => m[1]);
    for (const path of marketingPaths) expect(urls).not.toContain('https://ryftlab.de' + path);
    for (const path of [
      'privacy',
      'terms',
      'support',
      'impressum',
      'website-privacy',
      'de/website-privacy',
      'licenses',
    ])
      expect(urls).toContain('https://ryftlab.de/' + path);
    expect(new Set(urls).size).toBe(urls.length);
    // Inspect every occurrence, including links inside the document text.
    for (const url of urls) {
      const file = new URL(url).pathname.slice(1) + '.html';
      const page = parseDocument(readFileSync(join(OUT, file), 'utf8'));
      for (const anchor of DomUtils.getElementsByTagName('a', page.children)) {
        const href = anchor.attribs.href;
        if (!href) continue;
        const target = new URL(href, url);
        if (target.origin === new URL(url).origin)
          expect(marketingPaths, url + ' → ' + href).not.toContain(target.pathname);
      }
    }
  });

  describe('the Direction Science page', () => {
    const path = '/science';
    const ids = [
      'sources',
      'baselines',
      'recovery',
      'readiness',
      'strain',
      'sleep',
      'journal',
      'versions',
      'limitations',
    ];
    const source = () => matter(readFileSync('content/science/en.mdx', 'utf8'));
    const page = () => parseDocument(readFileSync(join(OUT, `${path.slice(1)}.html`), 'utf8'));

    it('exports English, script-free, indexable HTML with branded metadata, excluded from the apex sitemap', () => {
      const doc = page();
      const tags = (name: string) => DomUtils.getElementsByTagName(name, doc.children);
      const { data } = source();
      expect(tags('html')[0].attribs.lang).toBe('en');
      expect(DomUtils.textContent(tags('title')[0])).toBe(
        'How RYFT calculates recovery, strain and sleep scores',
      );
      expect(tags('meta').find((tag) => tag.attribs.name === 'description')?.attribs.content).toBe(
        brand(data.description) + ' Model ' + data.model + '.',
      );
      expect(tags('meta').find((tag) => tag.attribs.name === 'robots')).toBeUndefined();
      const social = (prefix: string) =>
        tags('meta').filter((tag) => (tag.attribs.property ?? tag.attribs.name ?? '').startsWith(prefix));
      expect(social('og:').length).toBeGreaterThan(0);
      expect(social('twitter:').length).toBeGreaterThan(0);
      const links = tags('link').filter((tag) => /^(alternate|canonical)$/.test(tag.attribs.rel));
      expect(links.map((tag) => [tag.attribs.rel, tag.attribs.href])).toEqual([
        ['canonical', 'https://ryftlab.de/science'],
      ]);
      expect([...tags('script'), ...tags('img'), ...tags('picture')]).toEqual([]);
      const body = tags('body')[0];
      expect(DomUtils.textContent(body)).not.toMatch(/\bryft\b/);
      for (const tag of DomUtils.findAll(
        (tag) => 'href' in tag.attribs || 'src' in tag.attribs,
        doc.children,
      )) {
        const url = tag.attribs.href ?? tag.attribs.src;
        // The site's own absolute URLs (the canonical) aside, the only other origin is the guide.
        if (/^(https?:)?\/\//.test(url) && !url.startsWith('https://ryftlab.de/'))
          expect(url).toBe('https://docs.ryftlab.de/overview');
      }
      expect(tags('a').some((tag) => tag.attribs.href === 'https://docs.ryftlab.de/overview')).toBe(
        process.env.RYFT_SCIENCE_DOCS_LIVE === 'on',
      );
      const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
      expect(sitemap).not.toContain(`<loc>https://ryftlab.de${path}</loc>`);
      expect(readFileSync(join(OUT, 'robots.txt'), 'utf8')).not.toContain(path);
      for (const file of html) {
        // The /preview paths are 301s now (web D38): no page links to one.
        expect(readFileSync(file, 'utf8'), file).not.toMatch(/href="\/preview(?:[/#?"])/);
      }
      for (const file of ['index.html', 'de.html', 'parts.html', 'beta.html', 'de/beta.html']) {
        const doc = parseDocument(readFileSync(join(OUT, file), 'utf8'));
        for (const className of ['dx-nav', 'dx-footer-groups']) {
          const nav = DomUtils.findOne((tag) => tag.attribs.class === className, doc.children)!;
          const science = DomUtils.getElementsByTagName('a', nav.children).filter(
            (a) => a.attribs.href === path,
          );
          expect(science, file).toHaveLength(1);
        }
      }
    });

    it('uses the front matter and MDX in the header, contents and article', () => {
      const doc = page();
      const main = DomUtils.getElementsByTagName('main', doc.children)[0];
      const { data, content } = source();
      const model = readFileSync('../docs/SCORING.md', 'utf8').match(/ModelVersion = "([^"]+)"/)?.[1];
      const article = DomUtils.getElementsByTagName('article', main.children)[0];
      const headers = DomUtils.getElementsByTagName('h2', main.children);
      expect(headers.map((tag) => tag.attribs.id)).toEqual(ids);
      const toc = DomUtils.getElementsByTagName('nav', main.children);
      expect(toc).toHaveLength(2);
      for (const nav of toc) {
        expect(DomUtils.getElementsByTagName('a', nav.children).map((tag) => tag.attribs.href)).toEqual(
          ids.map((id) => `#${id}`),
        );
      }
      const header = DomUtils.getElementsByTagName('header', main.children)[0];
      const checked = new Intl.DateTimeFormat('en-GB', { dateStyle: 'long', timeZone: 'UTC' }).format(
        new Date(`${data.checked}T00:00:00Z`),
      );
      expect(DomUtils.textContent(header)).toContain(`Scoring model ${model} · checked ${checked}`);
      expect(DomUtils.textContent(header)).toContain(`This page describes scoring model ${model}`);
      expect(DomUtils.textContent(article)).not.toContain('This page describes scoring model');
      expect(DomUtils.getElementsByTagName('math', article.children)).toHaveLength(
        content.match(/<Formula\b/g)!.length,
      );
      const usualRange = content.match(/^\*\*(Usual range\.)\*\* ([\s\S]+?)\n\n/m);
      expect(usualRange).not.toBeNull();
      const usualRangeText = usualRange!.slice(1).join(' ').replace(/\s+/g, ' ');
      expect(DomUtils.textContent(article).replace(/\s+/g, ' ')).toContain(brand(usualRangeText));
      // The model is unchanged; the Direction page no longer leads Today with Readiness.
      const position = 'The number at the top of Today. It blends Recovery';
      expect(DomUtils.textContent(article)).not.toContain(position);
      expect(DomUtils.textContent(article)).toContain(
        "Readiness blends Recovery with last night's sleep performance",
      );
      expect(
        DomUtils.findAll((tag) => (tag.attribs.class ?? '').split(' ').includes('ds-page'), doc.children),
      ).toHaveLength(1);
    });

    it('sets each decorative bar to the Recovery weight from MDX relative to the largest one', () => {
      const { content } = source();
      const [, rows] = content.match(/\| Input \| Weight \| Direction \|\n[^\n]+\n((?:\|[^\n]+\|\n)+)/)!;
      const weights = rows
        .trim()
        .split('\n')
        .map((line) => line.split('|')[2].trim());
      expect(weights).toEqual(['0.45', '0.25', '0.25', '0.05']);
      const doc = page();
      const tracks = DomUtils.findAll((tag) => tag.attribs.class === 'ds-weight-track', doc.children);
      expect(tracks).toHaveLength(weights.length);
      const bars = tracks.flatMap((track) => {
        expect(track.attribs['aria-hidden']).toBe('true');
        return DomUtils.getElementsByTagName('progress', track.children);
      });
      expect(bars.map((bar) => bar.attribs.value)).toEqual(weights);
      for (const bar of bars) {
        expect(Number(bar.attribs.max)).toBe(Math.max(...weights.map(Number)));
      }
      const values = DomUtils.findAll((tag) => tag.attribs.class === 'ds-weight-value', doc.children);
      expect(values.map(DomUtils.textContent)).toEqual(weights);
    });
  });

  // No page but /admin runs a script (web D20; the admin page is checked on its own below), so
  // nothing can read an auth callback's URL, and no JavaScript file ships.
  it('ships no script on any page but /admin, and no JavaScript file', () => {
    for (const f of html.filter((f) => !isAdminPage(f))) {
      expect(readFileSync(f, 'utf8'), f).not.toMatch(/<script\b/i);
    }
    expect([...files(OUT)].filter((f) => f.endsWith('.js'))).toEqual([]);
  });

  it('keeps one fixed light theme on all public pages: the Direction ground, Cloud', () => {
    for (const f of ['index.html', 'de.html', 'privacy.html', 'faq.html']) {
      const page = readFileSync(join(OUT, f), 'utf8');
      const metas = [...page.matchAll(/<meta\b[^>]*\bname="theme-color"[^>]*>/g)].map((m) => m[0]);
      expect(metas, f).toHaveLength(1);
      expect(metas[0], f).toContain(`content="${tokens.direction.colors.cloud}"`);
      expect(metas[0], f).not.toContain('media=');
    }
    const css = [...files(OUT)].filter((f) => f.endsWith('.css')).map((f) => readFileSync(f, 'utf8'));
    expect(css.join('\n')).toMatch(/color-scheme:\s*dark/);
    for (const sheet of css) expect(sheet).not.toMatch(/prefers-color-scheme|data-theme/);
  });

  it('serves Satoshi byte-identical to the pinned files, every pinned weight once', () => {
    const pinned = new Set(Object.values(fonts.files).map((f) => f.sha256));
    const weights = Object.values(fonts.files).filter((f) => f.name.endsWith('.woff2'));
    const served = [...files(OUT)].filter((f) => f.endsWith('.woff2'));
    expect(served.length).toBe(weights.length);
    for (const f of served) {
      expect(pinned.has(createHash('sha256').update(readFileSync(f)).digest('hex')), f).toBe(true);
    }
  });

  it('has no inline style attributes or <style> elements', () => {
    for (const f of html) {
      const page = readFileSync(f, 'utf8');
      expect(page, f).not.toMatch(/<style\b/);
      expect(page.replace(/<svg[\s\S]*?<\/svg>/g, ''), f).not.toMatch(/\sstyle="/);
    }
  });

  it('only exports subscription details on the two collecting pages', () => {
    for (const file of html) {
      const expected = WAITLIST_OPEN && ['out/beta.html', 'out/de/beta.html'].includes(file);
      const page = readFileSync(file, 'utf8');
      expect(page.includes('https://api.ryftlab.de/waitlist/subscribe'), file).toBe(expected);
      expect(page.includes('wl-2026-12-21'), file).toBe(expected);
      if (!isAdminPage(file)) expect(/<form\b/i.test(page), file).toBe(expected);
      if (!WAITLIST_OPEN || isAdminPage(file)) expect(page, file).not.toContain('#waitlist');
    }
  });

  it("pins the marketing CSP: script-src 'none' (web D20)", () => {
    // scripts/firebase-json.mjs hashes every inline script it finds, so a new script on any page
    // (or the admin bundle leaking into this policy) would widen it; this fails instead.
    const csp = builtCsp(MARKETING_RULE);
    expect(/script-src ([^;]*);/.exec(csp)![1]).toBe("'none'");
    expect(csp).not.toContain('sha256-');
    expect(csp).toContain("connect-src 'none'");
  });

  describe('the admin page (the /admin exception, web D15)', () => {
    const page = () => readFileSync(join(OUT, 'admin.html'), 'utf8');
    const otherPages = () => html.filter((f) => !isAdminPage(f));

    it('has exactly one script, the bundle, and no other page carries it', () => {
      const scripts = [...page().matchAll(/<script\b([^>]*)>/g)].map((m) => m[1]!);
      expect(scripts).toHaveLength(1);
      expect(scripts[0]).toMatch(/data-ryft="admin"/);
      expect(scripts[0]).not.toMatch(/\bsrc=/);
      for (const f of otherPages()) expect(readFileSync(f, 'utf8'), f).not.toContain('data-ryft="admin"');
    });

    it('is noindex by meta tag and its own document: no alternates', () => {
      const p = page();
      expect(p).toMatch(/<meta name="robots" content="noindex, nofollow"/);
      expect(p).not.toMatch(/<link rel="(alternate|canonical)"/);
      expect(p).toContain('<html lang="en"');
    });

    it('is not in the sitemap or robots.txt (that would list the path), and no page links to it', () => {
      expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).not.toMatch(/\/admin/);
      expect(readFileSync(join(OUT, 'robots.txt'), 'utf8')).not.toMatch(/admin/i);
      for (const f of otherPages()) expect(readFileSync(f, 'utf8'), f).not.toMatch(/href="\/admin/);
    });

    it('names its connections in the footer', () => {
      expect(page()).toContain(
        'Signs in with Supabase Auth; talks to api.ryftlab.de. Nothing else is loaded.',
      );
    });

    it('has its hash in the admin policy only, and the marketing policy keeps connect-src none', () => {
      const csp = builtCsp(MARKETING_RULE);
      const adminCsp = builtCsp(ADMIN_RULE);
      const body = [...page().matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)][0]![1]!;
      const hash = `'sha256-${createHash('sha256').update(body, 'utf8').digest('base64')}'`;
      expect(adminCsp).toContain(`script-src ${hash};`);
      expect(csp).not.toContain(hash);
      expect(adminCsp).toMatch(
        /connect-src https:\/\/[a-z0-9]+\.supabase\.co\/auth\/v1\/ https:\/\/api\.ryftlab\.de\/v1\/admin\/;/,
      );
      expect(csp).toContain("connect-src 'none'");
    });
  });

  // What Firebase Hosting serves by (web D19): written by firebase-json.mjs from this export, with
  // a separate policy for /admin and, while collecting, the two beta pages.
  it('writes firebase.json from the built hashes, with the expected policies', () => {
    const json = JSON.parse(readFileSync('firebase.json', 'utf8'));
    const { hashes, adminHashes } = builtHashes(OUT);
    expect(json).toEqual(firebaseJson({ hashes, adminHashes, config: adminConfig, waitlist: WAITLIST_OPEN }));
    expect(hashes).toEqual([]);
    expect(adminHashes).toHaveLength(1);
    const rules = builtRules().filter((r) => r.headers.some((h) => h.key === 'Content-Security-Policy'));
    expect(rules.map((r) => r.regex)).toEqual([
      MARKETING_RULE,
      ...(WAITLIST_OPEN ? [WAITLIST_RULE] : []),
      ADMIN_RULE,
    ]);
    expect(builtCsp(WAITLIST_RULE)).toBe(WAITLIST_OPEN ? policy([], true) : '');
    expect([builtCsp(MARKETING_RULE), builtCsp(ADMIN_RULE)]).toEqual([
      policy([]),
      adminPolicy(adminHashes, adminConfig),
    ]);
  });

  it('keeps the app-link fallback, drafts, the styleguide and 404 out of search engines', () => {
    const noindex = (f: string) =>
      /<meta name="robots" content="noindex/.test(readFileSync(join(OUT, f), 'utf8'));
    for (const f of ['open.html', 'sticker.html', '404.html', 'styleguide.html'])
      expect(noindex(f), f).toBe(true);
    // A page is a draft by the front matter of the file its alias serves.
    for (const doc of ['privacy', 'terms', 'impressum', 'support', 'website-privacy']) {
      const dir = join('content/legal/en', doc);
      const source =
        doc === 'privacy'
          ? join(dir, `${sitePolicyVersion('.')}.mdx`)
          : existsSync(dir)
            ? join(
                dir,
                `${
                  readdirSync(dir)
                    .filter((n) => n.endsWith('.mdx'))
                    .map((n) => n.slice(0, -4))
                    .sort()
                    .reverse()[0]
                }.mdx`,
              )
            : `${dir}.mdx`;
      if (frontOf(source).status !== 'published') expect(noindex(`${doc}.html`), doc).toBe(true);
    }
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    for (const p of ['/styleguide', '/open', '/sticker', '/404'])
      expect(sitemap).not.toContain(`ryftlab.de${p}<`);
    expect(sitemap).not.toContain('<loc>https://ryftlab.de/science</loc>');
  });

  // Which German pages exist as files, and which of them anything may link to (web D27, #312 r1):
  // the aliases and permalinks come out of the export either way, the links only once published.
  const GERMAN = [
    'about',
    'beta',
    'privacy',
    'privacy/2026-12-08',
    'privacy/2026-12-17',
    'terms',
    'terms/2026-11-26',
    'impressum',
    'impressum/2026-12-20',
    'support',
    'support/2026-11-26',
    'website-privacy',
    'website-privacy/2026-12-23',
  ];
  /** The draft banner of a legal page (Documents.tsx, the Direction layout since #439). */
  const DRAFT_BANNER = 'id="dd-draft-label"';
  /**
   * The English page of a German path: a single document's permalink pairs with its alias, and so does a
   * version that is still a draft in English (nothing links a draft).
   */
  const englishOf = (path: string) =>
    /^(?:privacy|terms)\//.test(path) &&
    !readFileSync(join(OUT, `${path}.html`), 'utf8').includes(DRAFT_BANNER)
      ? path
      : path.split('/')[0];
  const isPublishedGerman = (path: string) => germanPublished.includes(`/${path}`);

  it('exports the German pages, with language links only to published ones and indexable beta alternates', () => {
    // The German home is a page of its own (web D38), excluded from the apex sitemap; `de/` holds the other pages.
    expect(existsSync(join(OUT, 'de.html'))).toBe(true);
    expect([...files(join(OUT, 'de'))].filter((f) => f.endsWith('.html')).sort()).toEqual(
      GERMAN.map((path) => join(OUT, 'de', `${path}.html`)).sort(),
    );
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    for (const path of GERMAN) {
      const de = readFileSync(join(OUT, 'de', `${path}.html`), 'utf8');
      const english = englishOf(path);
      const en = readFileSync(join(OUT, `${english}.html`), 'utf8');
      const published = isPublishedGerman(english);
      // A draft's own address is its permalink (its alias is a 301); a published page's is the alias.
      const own = published ? english.split('/')[0] : path;
      expect(de, path).toContain('<html lang="de"');
      expect(de, path).toContain(`<link rel="canonical" href="https://ryftlab.de/de/${own}"`);
      expect(de, path).toContain('property="og:locale" content="de_DE"');
      expect(de, path).toContain(
        'property="og:image" content="https://ryftlab.de/og/' +
          (path === 'about' ? 'about-de' : path === 'beta' ? 'direction-de' : 'en') +
          '.png"',
      );
      // The language link in the navigation: EN on the German page, DE on the English one once published.
      expect(de, path).toMatch(new RegExp(`<a[^>]*href="/${english}"[^>]*>EN</a>`));
      const back = new RegExp(`<a[^>]*href="/de/${english}"[^>]*>DE</a>`);
      if (published) expect(en, path).toMatch(back);
      else expect(en, path).not.toMatch(/>DE<\/a>/);
      // The published state (the front matter, via germanPublished) decides, not the banner's text.
      const banner = de.includes('Entwurf – noch nicht in Kraft');
      expect(banner, path).toBe(!published);
      if (!published) {
        expect(de, path).toMatch(/<meta name="robots" content="noindex/);
        expect(de, path).toContain('Welche Sprachfassung verbindlich ist, klärt der Anwalt');
        expect(de, path).not.toContain('rel="alternate"');
        expect(en, path).not.toContain('rel="alternate"');
        expect(sitemap, path).not.toContain(`<loc>https://ryftlab.de/de/${path}</loc>`);
        expect(sitemap, path).not.toContain(`<loc>https://ryftlab.de/de/${english}</loc>`);
        // A draft is not what the app asks consent to.
        expect(de, path).not.toContain('die App bittet dich um deine Einwilligung in diese Version');
      }
    }
    expect(isPublishedGerman('about')).toBe(true);
    for (const [path, lang, og] of [
      ['about', 'en', 'en_GB'],
      ['de/about', 'de', 'de_DE'],
    ]) {
      const page = readFileSync(join(OUT, path + '.html'), 'utf8');
      const url = 'https://ryftlab.de/' + path;
      expect(page).toContain('<html lang="' + lang + '"');
      expect(page).toContain('rel="canonical" href="' + url + '"');
      expect(page).toContain('property="og:url" content="' + url + '"');
      expect(page).toContain('property="og:locale" content="' + og + '"');
      const image = 'https://ryftlab.de/og/about-' + lang + '.png';
      expect(page).toContain('property="og:image" content="' + image + '"');
      expect(page).toContain('name="twitter:image" content="' + image + '"');
      const alt =
        lang === 'de'
          ? 'Über RYFT – Zwei Laufende werfen lange Schatten.'
          : 'About RYFT – Two runners cast long shadows.';
      expect(page).toContain('property="og:image:alt" content="' + alt + '"');
      expect(page).toContain('name="twitter:image:alt" content="' + alt + '"');
      expect(existsSync(join(OUT, 'og/about-' + lang + '.png'))).toBe(true);
      expect(page).not.toContain('content="noindex');
      expect(sitemap).not.toContain('<loc>' + url + '</loc>');
      for (const [locale, target] of [
        ['en', 'about'],
        ['de', 'de/about'],
        ['x-default', 'about'],
      ]) {
        expect(page).toMatch(
          new RegExp(
            '<link rel="alternate" hreflang="' + locale + '" href="https://ryftlab.de/' + target + '"',
            'i',
          ),
        );
      }
    }
    expect(isPublishedGerman('beta')).toBe(true);
    // The note itself still shows on a published page: the English privacy text asks for consent.
    expect(readFileSync(join(OUT, 'privacy.html'), 'utf8')).toContain(
      'the app asks for your consent to this version',
    );
    for (const path of ['beta', 'de/beta']) {
      const page = readFileSync(join(OUT, `${path}.html`), 'utf8');
      for (const [locale, url] of [
        ['en', 'beta'],
        ['de', 'de/beta'],
        ['x-default', 'beta'],
      ]) {
        expect(page).toMatch(
          new RegExp(`<link rel="alternate" hreflang="${locale}" href="https://ryftlab.de/${url}"`, 'i'),
        );
      }
      expect(page).not.toMatch(/<meta name="robots" content="noindex/);
    }
    expect(sitemap).not.toContain('<loc>https://ryftlab.de/de/beta</loc>');
    for (const path of ['science', 'privacy/2026-10-20', 'terms/2026-10-20', 'licenses']) {
      const page = readFileSync(join(OUT, `${path}.html`), 'utf8');
      expect(page, path).not.toMatch(/hrefLang=/i);
      expect(page, path).toContain('<html lang="en"');
    }
  });

  it('publishes the website notice at its own URL and links to the app policy in the text', () => {
    const page = parseDocument(readFileSync(join(OUT, 'website-privacy.html'), 'utf8'));
    const tags = DomUtils.getElementsByTagName;
    const article = tags('article', page.children)[0];
    expect(DomUtils.textContent(article)).toContain('www.ryftlab.de');
    expect(tags('a', article.children).map((a) => a.attribs.href)).toContain('/privacy');
    expect(DomUtils.textContent(tags('main', page.children)[0])).toContain('2026-12-23');
    const url = 'https://ryftlab.de/website-privacy';
    expect(tags('link', page.children).find((el) => el.attribs.rel === 'canonical')?.attribs.href).toBe(url);
    const robots = tags('meta', page.children).find((el) => el.attribs.name === 'robots');
    expect(robots?.attribs.content ?? '').not.toContain('noindex');
    expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).toContain(`<loc>${url}</loc>`);
    expect(existsSync(join(OUT, 'privacy/website-privacy.html'))).toBe(false);
    expect(existsSync(join(OUT, 'website-privacy/2026-12-23.html'))).toBe(false);
  });

  // D440: English 2026-12-17 is in force from 16 December 2026; 2026-12-08 stays at its permalink.
  it('publishes the English privacy alias and permalink and preserves the archived version', () => {
    const alias = readFileSync(join(OUT, 'privacy.html'), 'utf8');
    const current = readFileSync(join(OUT, 'privacy/2026-12-17.html'), 'utf8');
    const archived = readFileSync(join(OUT, 'privacy/2026-12-08.html'), 'utf8');
    for (const page of [alias, current]) {
      expect(page).toContain('Version 2026-12-17');
      expect(page).toContain('In force since 16 December 2026');
      expect(page).toContain('the app asks for your consent to this version');
      expect(page).not.toContain(DRAFT_BANNER);
      expect(page).not.toContain('noindex');
      expect(page).toContain('<link rel="canonical" href="https://ryftlab.de/privacy"');
      expect(page).toContain('href="/privacy/2026-12-08"');
    }
    for (const path of ['de/privacy', 'de/privacy/2026-12-17']) {
      const german = readFileSync(join(OUT, path + '.html'), 'utf8');
      expect(german).toContain('Version 2026-12-17');
      expect(german).toContain('16. Dezember 2026');
      expect(german).toContain('<link rel="canonical" href="https://ryftlab.de/de/privacy"');
      expect(german).not.toContain('noindex');
      expect(german).not.toContain(DRAFT_BANNER);
      expect(german).not.toContain('TODO(user)');
    }
    expect(archived).toContain('Version 2026-12-08');
    expect(archived).toContain('<link rel="canonical" href="https://ryftlab.de/privacy/2026-12-08"');
    expect(archived).toContain('href="/privacy/2026-12-17">2026-12-17<');
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    expect(sitemap).toContain('<loc>https://ryftlab.de/privacy</loc>');
    expect(sitemap).not.toContain('/privacy/2026-12-');
    expect(sitemap).toContain('<loc>https://ryftlab.de/de/privacy</loc>');
  });

  it.each(['2026-12-31', '2027-01-02'])('holds %s in review out of the build (D478)', (held) => {
    expect(existsSync(join(OUT, `privacy/${held}.html`))).toBe(false);
    expect(existsSync(join(OUT, `de/privacy/${held}.html`))).toBe(false);
    const text = /\.(?:html|xml|json|txt)$/;
    const mentions = [...files(OUT)]
      .filter((f) => text.test(f) && readFileSync(f, 'utf8').includes(held))
      .map((f) => relative(OUT, f));
    expect(mentions).toEqual([]);
    expect(readFileSync('firebase.json', 'utf8')).not.toContain(held);
  });

  it('links no German page that is a draft, from any exported page (web D27, #312 r1)', () => {
    const wrong: string[] = [];
    for (const f of html) {
      const page = readFileSync(f, 'utf8');
      for (const m of page.matchAll(/\bhref="(\/de(?:\/[^"#?]*)?)[#?"]/g)) {
        const path = m[1].slice('/de'.length);
        // These two published marketing routes are redirects, without local HTML or sitemap entries.
        if (path === '/faq' || path === '/science') {
          const config = JSON.parse(readFileSync('firebase.json', 'utf8'));
          expect(config.hosting.redirects).toContainEqual(
            expect.objectContaining({ source: m[1], destination: 'https://www.ryftlab.de' + m[1] }),
          );
          continue;
        }
        if (!germanPublished.includes(path)) wrong.push(`${relative(OUT, f)} → ${m[1]}`);
      }
    }
    expect(wrong).toEqual([]);
    // The draft pages themselves exist, are noindex, and the sitemap lists published pages only.
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    const listed = [...sitemap.matchAll(/<loc>https:\/\/ryftlab\.de\/de([^<]*)<\/loc>/g)].map((m) => m[1]);
    const aliases = germanPublished.filter(
      (p) => !marketingPaths.includes('/de' + p) && !/^\/[^/]+\/[^/]+$/.test(p),
    );
    expect(listed.sort()).toEqual(aliases.sort());
  });

  // The launch content of /beta and /de/beta (the TestFlight link, the join steps, the dates) follows the
  // environment the build ran with: tests/direction-beta.test.ts checks both states on the built pages.

  it('shows the TestFlight button on /open under the same condition as the beta pages', () => {
    const url = process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim();
    const open = isBetaOpen(process.env.NEXT_PUBLIC_BETA_OPEN, url);
    const page = readFileSync(join(OUT, 'open.html'), 'utf8');
    expect(page).toContain(brand(en.open.about));
    if (open) {
      expect(page).toContain(url!.replaceAll('&', '&amp;'));
      expect(page).toContain(en.open.testflight);
    } else {
      expect(page).not.toContain('testflight.apple.com');
      expect(page).not.toContain(en.open.testflight);
    }
  });

  it('renders the bilingual sticker fallback without scripts or referrers', () => {
    const page = readFileSync(join(OUT, 'sticker.html'), 'utf8');
    expect(page).toContain('Hydration stickers are not part of this beta');
    expect(page).toContain('Trink-Sticker sind nicht Teil dieser Beta');
    expect(page).toContain('lang="de"');
    expect(page).toContain('name="referrer" content="no-referrer"');
    expect(page).toContain('href="/"');
    expect(page).not.toContain('<script');
    expect(page).not.toContain('testflight.apple.com');
  });

  it('discloses the photograph provenance in English and German on /licenses', () => {
    const page = readFileSync(join(OUT, 'licenses.html'), 'utf8');
    expect(readFileSync(join(OUT, 'impressum.html'), 'utf8')).toContain(
      'We use photographs from Pexels, among other sources.',
    );
    expect(readFileSync(join(OUT, 'de/impressum.html'), 'utf8')).toContain(
      'Wir verwenden unter anderem Fotos von Pexels.',
    );
    expect(page).toContain('>We use photographs from Pexels, among other sources.</p>');
    expect(page).toContain('lang="de">Wir verwenden unter anderem Fotos von Pexels.</p>');
  });

  it('labels the home’s beta link for the enrollment state', () => {
    const page = readFileSync(join(OUT, 'index.html'), 'utf8');
    const open = isBetaOpen(
      process.env.NEXT_PUBLIC_BETA_OPEN,
      process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim(),
    );
    if (WAITLIST_OPEN) expect(page).toContain('href="/beta#waitlist">Join waitlist');
    else expect(page).toContain('href="/beta">' + (open ? 'Join the beta' : 'Beta details'));
  });

  it('lists the app’s and the site’s components with their licences on /licenses', () => {
    const page = readFileSync(join(OUT, 'licenses.html'), 'utf8');
    for (const name of [
      'supabase-swift',
      'swift-crypto',
      '>next<',
      '>react<',
      'Satoshi',
      'ITF Free Font License',
    ]) {
      expect(page).toContain(name);
    }
    expect(page).toContain('Permission is hereby granted');
  });
});
