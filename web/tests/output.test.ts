import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import matter from 'gray-matter';
import { DomUtils, parseDocument } from 'htmlparser2';
import { describe, expect, it } from 'vitest';
import adminConfig from '../config/admin.json';
import fonts from '../config/fonts.json';
import { adminPolicy, builtHashes, policy } from '../scripts/lib/csp.mjs';
import { frontOf } from '../scripts/lib/german-paths.mjs';
import { sitePolicyVersion } from '../scripts/lib/policy.mjs';
import { allExcept, firebaseJson, germanPublished } from '../scripts/lib/hosting.mjs';
import { brand } from '../src/components/direction/copy';
import { isBetaOpen } from '../src/lib/site';
import de from '../messages/de.json';
import en from '../messages/en.json';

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
const MARKETING_RULE = `^/${allExcept('admin')}$`;
const ADMIN_RULE = '^/admin$';

describe.skipIf(!built)('built site', () => {
  const html = built ? [...files(OUT)].filter((f) => f.endsWith('.html')) : [];

  describe('the Direction Science preview', () => {
    const path = '/preview/science';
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

    it('exports English, script-free HTML with branded metadata and stays out of discovery files', () => {
      const doc = page();
      const tags = (name: string) => DomUtils.getElementsByTagName(name, doc.children);
      const { data } = source();
      expect(tags('html')[0].attribs.lang).toBe('en');
      expect(DomUtils.textContent(tags('title')[0])).toBe(brand(data.title));
      expect(tags('meta').find((tag) => tag.attribs.name === 'description')?.attribs.content).toBe(
        brand(data.description),
      );
      expect(tags('meta').find((tag) => tag.attribs.name === 'robots')?.attribs.content).toContain('noindex');
      expect(
        tags('meta').some((tag) => /^(og:|twitter:)/.test(tag.attribs.property ?? tag.attribs.name ?? '')),
      ).toBe(false);
      expect(tags('link').some((tag) => /^(alternate|canonical)$/.test(tag.attribs.rel))).toBe(false);
      expect([...tags('script'), ...tags('img'), ...tags('picture')]).toEqual([]);
      const body = tags('body')[0];
      expect(DomUtils.textContent(body)).not.toMatch(/\bryft\b/);
      for (const tag of DomUtils.findAll(
        (tag) => 'href' in tag.attribs || 'src' in tag.attribs,
        doc.children,
      )) {
        const url = tag.attribs.href ?? tag.attribs.src;
        if (/^(https?:)?\/\//.test(url)) expect(url).toBe('https://docs.ryftlab.de/overview');
      }
      expect(tags('a').some((tag) => tag.attribs.href === 'https://docs.ryftlab.de/overview')).toBe(
        process.env.RYFT_SCIENCE_DOCS_LIVE === 'on',
      );
      for (const file of ['sitemap.xml', 'robots.txt']) {
        expect(readFileSync(join(OUT, file), 'utf8')).not.toContain(path);
      }
      for (const file of html.filter((file) => !relative(OUT, file).startsWith('preview'))) {
        // Any link into the preview, with or without a fragment or query, would publish it.
        expect(readFileSync(file, 'utf8'), file).not.toMatch(/href="\/preview(?:[/#?"])/);
      }
      for (const file of [
        'preview.html',
        'preview/parts.html',
        'preview/beta.html',
        'preview/de/beta.html',
      ]) {
        expect(readFileSync(join(OUT, file), 'utf8').match(/href="\/preview\/science"/g), file).toHaveLength(
          file === 'preview.html' ? 3 : 2,
        );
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
      const live = parseDocument(readFileSync(join(OUT, 'science.html'), 'utf8'));
      expect(DomUtils.textContent(live).replace(/\s+/g, ' ')).toContain(usualRangeText);
      expect(
        DomUtils.findAll((tag) => /\b(direction|ds-page)\b/.test(tag.attribs.class ?? ''), live.children),
      ).toEqual([]);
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

  it('keeps a fixed paper theme on all public pages', () => {
    for (const f of ['index.html', 'privacy.html', 'faq.html', '404.html']) {
      const page = readFileSync(join(OUT, f), 'utf8');
      const metas = [...page.matchAll(/<meta\b[^>]*\bname="theme-color"[^>]*>/g)].map((m) => m[0]);
      expect(metas, f).toHaveLength(1);
      expect(metas[0], f).toContain('content="white"');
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
  // exactly two policies, the marketing one (no script, web D20) and the admin page's (one hash).
  it('writes firebase.json from the built hashes, with exactly the two policies', () => {
    const json = JSON.parse(readFileSync('firebase.json', 'utf8'));
    const { hashes, adminHashes } = builtHashes(OUT);
    expect(json).toEqual(firebaseJson({ hashes, adminHashes, config: adminConfig }));
    expect(hashes).toEqual([]);
    expect(adminHashes).toHaveLength(1);
    const rules = builtRules().filter((r) => r.headers.some((h) => h.key === 'Content-Security-Policy'));
    expect(rules.map((r) => r.regex)).toEqual([MARKETING_RULE, ADMIN_RULE]);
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
    for (const doc of ['privacy', 'terms', 'impressum', 'support']) {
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
    expect(sitemap).toContain('<loc>https://ryftlab.de/science</loc>');
  });

  // Which German pages exist as files, and which of them anything may link to (web D27, #312 r1):
  // the aliases and permalinks come out of the export either way, the links only once published.
  const GERMAN = [
    'beta',
    'privacy',
    'privacy/2026-12-08',
    'privacy/2026-12-17',
    'privacy/2026-12-22',
    'terms',
    'terms/2026-11-26',
    'impressum',
    'impressum/2026-12-11',
    'support',
    'support/2026-11-26',
  ];
  /**
   * The English page of a German path: a single document's permalink pairs with its alias, and so does a
   * version that is still a draft in English (nothing links a draft).
   */
  const englishOf = (path: string) =>
    /^(?:privacy|terms)\//.test(path) &&
    !readFileSync(join(OUT, `${path}.html`), 'utf8').includes('id="draft-title"')
      ? path
      : path.split('/')[0];
  const isPublishedGerman = (path: string) => germanPublished.includes(`/${path}`);

  it('exports the German pages, with language links only to published ones and indexable beta alternates', () => {
    expect(existsSync(join(OUT, 'de.html'))).toBe(false);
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
      const own = published ? english : path;
      expect(de, path).toContain('<html lang="de"');
      expect(de, path).toContain(`<link rel="canonical" href="https://ryftlab.de/de/${own}"`);
      expect(de, path).toContain('property="og:locale" content="de_DE"');
      expect(de, path).toContain('property="og:image" content="https://ryftlab.de/og/en.png"');
      expect(de, path).toMatch(new RegExp(`<a[^>]*href="/${english}"[^>]*>English</a>`));
      const back = new RegExp(`<a[^>]*href="/de/${english}"[^>]*>Deutsch</a>`);
      if (published) expect(en, path).toMatch(back);
      else expect(en, path).not.toMatch(/>Deutsch<\/a>/);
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
    expect(sitemap).toContain('<loc>https://ryftlab.de/de/beta</loc>');
    for (const path of ['index', 'science', 'privacy/2026-10-20', 'terms/2026-10-20', 'licenses']) {
      const page = readFileSync(join(OUT, `${path}.html`), 'utf8');
      expect(page, path).not.toMatch(/hrefLang=/i);
      expect(page, path).toContain('<html lang="en"');
    }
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
      expect(page).not.toContain('id="draft-title"');
      expect(page).not.toContain('noindex');
      expect(page).toContain('<link rel="canonical" href="https://ryftlab.de/privacy"');
      expect(page).toContain('href="/privacy/2026-12-08"');
    }
    // The German translation stays a draft (RFT-156): banner, noindex, its alias a 301.
    const german = readFileSync(join(OUT, 'de/privacy/2026-12-17.html'), 'utf8');
    expect(german).toMatch(/<meta name="robots" content="noindex/);
    expect(german).toContain('Entwurf – noch nicht in Kraft');
    expect(archived).toContain('Version 2026-12-08');
    expect(archived).toContain('<link rel="canonical" href="https://ryftlab.de/privacy/2026-12-08"');
    expect(archived).toContain('href="/privacy/2026-12-17">2026-12-17</a>');
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    expect(sitemap).toContain('<loc>https://ryftlab.de/privacy</loc>');
    expect(sitemap).not.toContain('/privacy/2026-12-');
    expect(sitemap).not.toContain('/de/privacy');
  });

  it('serves the next English privacy draft at its permalink only, and nothing links it', () => {
    const draft = '/privacy/2026-12-22';
    const own = [join(OUT, `${draft}.html`), join(OUT, `de${draft}.html`)];
    const page = readFileSync(own[0], 'utf8');
    expect(page).toMatch(/<meta name="robots" content="noindex/);
    expect(page).toContain('id="draft-title"');
    expect(page).not.toContain('In force since');
    expect(html.filter((f) => !own.includes(f) && readFileSync(f, 'utf8').includes(draft))).toEqual([]);
    expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).not.toContain(draft);
  });

  it('links no German page that is a draft, from any exported page (web D27, #312 r1)', () => {
    const wrong: string[] = [];
    for (const f of html) {
      const page = readFileSync(f, 'utf8');
      for (const m of page.matchAll(/\bhref="(\/de(?:\/[^"#?]*)?)[#?"]/g)) {
        const path = m[1].slice('/de'.length);
        if (!germanPublished.includes(path)) wrong.push(`${relative(OUT, f)} → ${m[1]}`);
      }
    }
    expect(wrong).toEqual([]);
    // The draft pages themselves exist, are noindex, and the sitemap lists published pages only.
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    const listed = [...sitemap.matchAll(/<loc>https:\/\/ryftlab\.de\/de([^<]*)<\/loc>/g)].map((m) => m[1]);
    const aliases = germanPublished.filter((p) => !/^\/[^/]+\/[^/]+$/.test(p));
    expect(listed.sort()).toEqual(aliases.sort());
  });

  // The export follows the environment the build ran with (the test must run with the same one):
  // launch content only with NEXT_PUBLIC_BETA_OPEN=1 and NEXT_PUBLIC_TESTFLIGHT_URL (web D27, #312 r1).
  it('exports the launch content only when the switch and the join link are both set', () => {
    const url = process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim();
    const open = isBetaOpen(process.env.NEXT_PUBLIC_BETA_OPEN, url);
    for (const [path, date, button, signIn, privacy, description] of [
      [
        'beta',
        'January 2027',
        'Open in TestFlight',
        'Apple or Google',
        '/privacy',
        [en.beta.description, en.beta.preLaunch.description],
      ],
      // The German privacy text is linked once published; until then the English page is.
      [
        'de/beta',
        'Januar 2027',
        'In TestFlight öffnen',
        'Apple oder Google',
        germanPublished.includes('/privacy') ? '/de/privacy' : '/privacy',
        [de.beta.description, de.beta.preLaunch.description],
      ],
    ] as const) {
      const page = readFileSync(join(OUT, `${path}.html`), 'utf8');
      // The sources section names Google Health as a data source; the rest of the page must not
      // mention Google before the launch.
      const rest = page.replace(/<section id="sources"[\s\S]*?<\/section>/, '');
      expect(page).toContain(`href="${privacy}"`);
      expect(page).toContain('href="mailto:');
      expect(page).not.toContain('subject=');
      expect(page).toContain(`<meta name="description" content="${description[open ? 0 : 1]}"/>`);
      if (open) {
        expect(page).toContain(url!.replaceAll('&', '&amp;'));
        expect(page).toContain(button);
        expect(page).toContain(signIn);
        expect(page).not.toContain(date);
      } else {
        expect(page).toContain(date);
        expect(page).not.toContain(button);
        expect(page).not.toContain('testflight.apple.com');
        expect(page).not.toContain(signIn);
        expect(rest).not.toContain('Google');
      }
    }
  });

  it('shows the TestFlight button on /open under the same condition as the beta pages', () => {
    const url = process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim();
    const open = isBetaOpen(process.env.NEXT_PUBLIC_BETA_OPEN, url);
    const page = readFileSync(join(OUT, 'open.html'), 'utf8');
    expect(page).toContain(en.open.about);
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
    expect(page).toContain(
      '>The photographs on this website are generated with AI and show no real people.</p>',
    );
    expect(page).toContain(
      'lang="de">Die Fotos auf dieser Website sind mit KI erzeugt und zeigen keine realen Personen.</p>',
    );
  });

  it('labels the hero beta link for the enrollment state', () => {
    const page = readFileSync(join(OUT, 'index.html'), 'utf8');
    const hero = page.match(/<section[^>]*aria-labelledby="hero-title"[\s\S]*?<\/section>/)?.[0];
    const open = isBetaOpen(
      process.env.NEXT_PUBLIC_BETA_OPEN,
      process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim(),
    );
    expect(hero).toContain('href="/beta">' + (open ? 'Join the beta' : 'Beta details'));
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
