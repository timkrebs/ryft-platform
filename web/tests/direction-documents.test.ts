import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import matter from 'gray-matter';
import { DomUtils, parseDocument } from 'htmlparser2';
import { describe, expect, it } from 'vitest';
import { brand } from '../src/components/direction/copy';
import { format, intlLocale, localePath, messages, type Locale } from '../src/lib/i18n';
import {
  SINGLE,
  VERSIONED,
  currentVersionOf,
  isVersioned,
  publishedVersionsOf,
  versionParams,
  versionsOf,
  type LegalDoc,
} from '../src/lib/legal';
import { SITE_URL, SUPPORT_EMAIL } from '../src/lib/site';

const OUT = 'out';
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

const normalize = (text: string) => text.replace(/\s+/gu, ' ').trim();
const textOf = (element: Element) => normalize(DomUtils.textContent(element));
const tags = DomUtils.getElementsByTagName;
type Element = ReturnType<typeof tags>[number];
const hasClass = (node: Element, name: string) => node.attribs.class?.split(' ').includes(name) ?? false;
const read = (path: string) => parseDocument(readFileSync(join(OUT, `${path}.html`), 'utf8'));
const main = (doc: ReturnType<typeof read>) => tags('main', doc.children)[0];

// Every legal page of the export (web D38): the English and German aliases, every English privacy and terms
// version and every German version. The German aliases are exported whether or not their file is published;
// Hosting serves one only once it is (tests/hosting.test.ts).
type LegalPage = { path: string; locale: Locale; doc: LegalDoc; version?: string };
const legalPages: LegalPage[] = [];
for (const locale of ['en', 'de'] as const) {
  const prefix = locale === 'de' ? 'de/' : '';
  for (const doc of [...VERSIONED, ...SINGLE]) {
    legalPages.push({ path: `${prefix}${doc}`, locale, doc });
    // An English single document has no permalink page; a German one has its version's.
    if (locale === 'en' && !isVersioned(doc)) continue;
    for (const { version } of await versionParams(doc, locale)) {
      legalPages.push({ path: `${prefix}${doc}/${version}`, locale, doc, version });
    }
  }
}
// The published support page has its own search title and runner card.
const supportTitle = 'RYFT Support — Sign in, sync Apple Health and get help';
const pages = [...legalPages, { path: 'licenses', locale: 'en' as const }];

async function source({ locale, doc, version }: LegalPage) {
  const file = isVersioned(doc)
    ? `content/legal/${locale}/${doc}/${version ?? (await currentVersionOf(locale, doc))}.mdx`
    : `content/legal/${locale}/${doc}.mdx`;
  return matter(readFileSync(file, 'utf8'));
}

describe.skipIf(!built)('built Direction documents', () => {
  it.each(legalPages)('keeps the legal text and facts of /$path', async (legal) => {
    const { path, locale, doc, version } = legal;
    const { data, content } = await source(legal);
    const t = messages(locale).legal;
    const page = read(path);
    const body = main(page);
    const draft = data.status !== 'published';
    // Only the browser title gains a date for archived versions. The legal heading stays verbatim.
    const dated = !draft && version && isVersioned(doc) && version !== (await currentVersionOf(locale, doc));
    const suffix = dated ? ' · ' + version : '';
    expect(textOf(tags('h1', body.children)[0])).toBe(normalize(data.title));
    expect(textOf(tags('title', page.children)[0])).toBe(
      path === 'support' ? supportTitle : `${normalize(data.title)}${suffix} · RYFT`,
    );
    // The Markdown is rendered whole (tests/legal-output.test.ts compares its text): here its structure.
    const bodies = DomUtils.findAll((el) => 'data-legal-text' in el.attribs, body.children);
    expect(bodies.flatMap((el) => tags('h2', el.children)).length).toBe(content.match(/^## /gm)?.length ?? 0);
    expect(bodies.flatMap((el) => tags('mark', el.children)).length).toBe(
      content.match(/<Todo\b/g)?.length ?? 0,
    );
    for (const a of bodies.flatMap((el) => tags('a', el.children))) {
      expect(a.attribs.href, 'a link in the text').not.toMatch(/^\/preview(?:[/#?]|$)/);
    }

    // The metadata card: the version (with its note once in force), the date, the other versions.
    const meta = DomUtils.findOne((el) => hasClass(el, 'dd-meta'), body.children);
    expect(Boolean(meta)).toBe(isVersioned(doc) || doc === 'website-privacy');
    if (meta) {
      const date = data.effective
        ? new Intl.DateTimeFormat(intlLocale(locale), { dateStyle: 'long', timeZone: 'UTC' }).format(
            new Date(`${data.effective}T00:00:00Z`),
          )
        : null;
      expect(tags('p', meta.children).slice(0, 2).map(textOf)).toEqual([
        normalize(
          brand(format(t.version, { version: data.version })) +
            (!draft && data.versionNote ? ` (${data.versionNote})` : ''),
        ),
        brand(date ? format(t.inForce, { date }) : t.notInForce),
      ]);
    }
    if (meta && !isVersioned(doc)) {
      expect(DomUtils.findOne((el) => hasClass(el, 'dd-previous'), meta.children)).toBeNull();
    }
    if (meta && isVersioned(doc)) {
      const listed = doc === 'privacy' ? publishedVersionsOf : versionsOf;
      const versions = await listed('en', doc);
      const previous = versions.filter((v) => v !== data.version);
      const list = DomUtils.findOne((el) => hasClass(el, 'dd-previous'), meta.children)!;
      expect(textOf(tags('p', list.children)[0])).toBe(brand(t.previous) + ':');
      if (previous.length) {
        expect(tags('a', list.children).map((a) => [textOf(a), a.attribs.href])).toEqual(
          previous.map((v) => [v, localePath(locale, `/${doc}/${v}`)]),
        );
      } else {
        expect(textOf(tags('p', list.children)[1])).toBe(brand(t.none));
      }
    }

    // The draft banner and the note on an archived version, with their links to the current text.
    const banner = DomUtils.findOne((el) => hasClass(el, 'dd-draft'), body.children);
    expect(Boolean(banner)).toBe(draft);
    if (banner && doc === 'privacy' && locale === 'en') {
      expect(tags('a', banner.children).map((a) => a.attribs.href)).toEqual(['/privacy']);
    }
    const current = isVersioned(doc) ? await currentVersionOf(locale, doc) : data.version;
    const archived = DomUtils.findOne((el) => hasClass(el, 'dd-archived'), body.children);
    expect(Boolean(archived)).toBe(
      locale === 'en' && Boolean(version) && !(doc === 'privacy' && draft) && version !== current,
    );
    if (archived) expect(tags('a', archived.children).map((a) => a.attribs.href)).toEqual([`/${doc}`]);
  });

  it('summarises each current legal notice in search and social previews', () => {
    const paths = ['privacy', 'terms', 'impressum', 'website-privacy', 'de/website-privacy'];
    const summaries = paths.map((path) => {
      const page = read(path);
      const content = (name: string) =>
        tags('meta', page.children).find(({ attribs: a }) => (a.name ?? a.property) === name)?.attribs
          .content;
      const description = content('description');
      expect(description, path).toContain('RYFT');
      expect(description, path).not.toBe(textOf(tags('title', page.children)[0]));
      expect(content('og:description')).toBe(description);
      expect(content('twitter:description')).toBe(description);
      return description;
    });
    expect(new Set(summaries).size).toBe(paths.length);
  });

  it.each(legalPages)(
    'indexes /$path unless it is a draft or superseded, with canonical and Open Graph',
    async (legal) => {
      const { data } = await source(legal);
      const meta = tags('meta', read(legal.path).children);
      const robots = meta.find((tag) => tag.attribs.name === 'robots')?.attribs.content ?? '';
      const archived =
        legal.version !== undefined &&
        isVersioned(legal.doc) &&
        legal.version !== (await currentVersionOf(legal.locale, legal.doc));
      expect(robots.includes('noindex')).toBe(data.status !== 'published' || archived);
      if (archived) expect(robots).toBe('noindex, follow');
      const links = tags('link', read(legal.path).children);
      const canonical = links.find((link) => link.attribs.rel === 'canonical')!;
      const alias = `/${legal.path
        .split('/')
        .slice(0, legal.version ? -1 : undefined)
        .join('/')}`;
      if (archived) expect(canonical.attribs.href).toBe(SITE_URL + '/' + legal.path);
      // The alias is the canonical of the newest version it shows; a permalink is its own otherwise.
      expect([`${SITE_URL}/${legal.path}`, `${SITE_URL}${alias}`]).toContain(canonical.attribs.href);
      expect(meta.find((tag) => tag.attribs.property === 'og:image')?.attribs.content, 'og:image').toBe(
        legal.path === 'support' ? `${SITE_URL}/og/direction-en.png` : `${SITE_URL}/og/en.png`,
      );
      // hreflang only between two published texts, and always with its x-default.
      const alternates = links.filter((link) => link.attribs.rel === 'alternate');
      if (data.status !== 'published' || archived) expect(alternates).toEqual([]);
      if (alternates.length) {
        expect(alternates.map((link) => link.attribs.hreflang).sort()).toEqual(['de', 'en', 'x-default']);
        for (const link of alternates) expect(link.attribs.href.startsWith(`${SITE_URL}/`)).toBe(true);
      }
    },
  );

  it.each(pages)('exports /$path as isolated HTML in $locale', ({ path, locale }) => {
    const page = read(path);
    const body = main(page);
    expect(tags('html', page.children)[0].attribs.lang).toBe(locale);
    const titles = tags('h1', page.children);
    expect(titles).toHaveLength(1);
    // The tab: the heading, then the site's name unless the heading already says it (web D38).
    const archived = DomUtils.findOne((el) => hasClass(el, 'dd-archived'), body.children);
    const heading = textOf(titles[0]) + (archived ? ' · ' + path.split('/').at(-1) : '');
    expect(textOf(tags('title', page.children)[0])).toBe(
      path === 'support' ? supportTitle : /\bRYFT\b/.test(heading) ? heading : `${heading} · RYFT`,
    );
    expect(body.attribs).toMatchObject({ id: 'main', tabindex: '-1' });
    const skip = DomUtils.findOne((el) => hasClass(el, 'dx-skip'), page.children)!;
    expect(skip.attribs.href).toBe('#main');
    expect(textOf(skip)).toBe(messages(locale).a11y.skip);
    for (const name of ['script', 'form', 'style']) expect(tags(name, page.children)).toEqual([]);
    const svgNodes = new Set(
      tags('svg', page.children).flatMap((svg) => [svg, ...DomUtils.findAll(() => true, svg.children)]),
    );
    const outsideSvg = DomUtils.findAll((el) => !svgNodes.has(el), page.children);
    expect(outsideSvg.filter((el) => 'style' in el.attribs)).toEqual([]);
    // Published source citations can be navigated to (links in the text and the licence sources); the page
    // itself loads only same-origin resources.
    const cited = new Set(
      path === 'licenses'
        ? tags('a', body.children)
        : DomUtils.findAll((el) => 'data-legal-text' in el.attribs, body.children).flatMap((el) =>
            tags('a', el.children),
          ),
    );
    // Only the localized marketing destinations may leave the apex in the shared navigation.
    const prefix = locale === 'de' ? '/de' : '';
    const home = prefix || '/';
    const destinations = [
      home,
      home + '#how',
      ...['/about', '/science', '/beta', '/faq'].map((p) => prefix + p),
    ];
    for (const path of destinations) {
      const anchors = tags('a', page.children).filter((a) => !cited.has(a));
      const direct = anchors.filter((a) => a.attribs.href === 'https://www.ryftlab.de' + path);
      expect(direct.length, path).toBeGreaterThan(0);
      expect(
        anchors.some((a) => a.attribs.href === path),
        path,
      ).toBe(false);
      for (const a of direct) cited.add(a);
    }
    const guide = locale === 'de' ? 'https://www.ryftlab.de/de/docs' : 'https://www.ryftlab.de/docs';
    const guideLinks = tags('footer', page.children).flatMap((f) =>
      tags('a', f.children).filter((a) => a.attribs.href === guide),
    );
    expect(guideLinks).toHaveLength(1);
    cited.add(guideLinks[0]);
    for (const el of outsideSvg) {
      for (const url of [el.attribs.href, el.attribs.src, el.attribs.poster, el.attribs.srcset]) {
        if (!url || !/^(?:https?:)?\/\//i.test(url)) continue;
        if (el.name === 'a' && url === el.attribs.href && cited.has(el)) continue;
        expect(new URL(url, SITE_URL).origin, url).toBe(SITE_URL);
      }
    }
    const headings = tags('h2', body.children).map((h) => h.attribs.id);
    expect(headings.every(Boolean)).toBe(true);
    expect(new Set(headings).size).toBe(headings.length);
    for (const mode of ['dx-toc', 'dx-toc-row']) {
      const toc = DomUtils.findOne((el) => hasClass(el, mode), body.children)!;
      expect(toc).toBeDefined();
      expect(tags('a', toc.children).map((a) => a.attribs.href)).toEqual(headings.map((id) => `#${id}`));
    }
  });

  it.each(legalPages.filter(({ path }) => /(?:^|\/)support(?:\/|$)/.test(path)))(
    'keeps the full Support instructions and configured contact on /$path',
    ({ path, locale }) => {
      const t = messages(locale).legal;
      const body = main(read(path));
      const cards = DomUtils.findAll((el) => hasClass(el, 'dd-step'), body.children);
      expect(cards).toHaveLength(2);
      [t.steps.export, t.steps.delete].forEach((step, index) => {
        const card = cards[index];
        expect(textOf(tags('h3', card.children)[0])).toBe(brand(step.title));
        const items = tags('li', tags('ol', card.children)[0].children);
        expect(items).toHaveLength(step.items.length);
        items.forEach((item, index) => {
          const badge = tags('span', item.children)[0];
          expect(badge.attribs['aria-hidden']).toBe('true');
          expect(textOf(badge)).toBe(String(index + 1));
          expect(normalize(DomUtils.textContent(item.children.filter((node) => node !== badge)))).toBe(
            brand(step.items[index]),
          );
        });
      });
      const contact = DomUtils.findOne((el) => hasClass(el, 'dd-contact'), body.children)!;
      expect(textOf(tags('h2', contact.children)[0])).toBe(brand(t.contact.title));
      // The contact button exists only with a configured address (NEXT_PUBLIC_SUPPORT_EMAIL).
      const original = SUPPORT_EMAIL ? [[brand(t.contact.button), `mailto:${SUPPORT_EMAIL}`]] : [];
      for (const section of [
        contact,
        DomUtils.findOne((el) => hasClass(el, 'dx-page-header'), body.children)!,
      ]) {
        const controls = tags('a', section.children).filter((a) => hasClass(a, 'dx-button'));
        expect(controls.map((a) => [textOf(a), a.attribs.href])).toEqual(original);
      }
    },
  );

  it('shows every app and web component with its version, licence and source', () => {
    type Component = { name: string; version: string; license: string; url: string; text: string | null };
    const licences = JSON.parse(readFileSync('src/generated/licenses.json', 'utf8')) as Record<
      'app' | 'web',
      Component[]
    >;
    const page = main(read('licenses'));
    for (const group of ['app', 'web'] as const) {
      const section = DomUtils.findOne(
        (el) => el.attribs['aria-labelledby'] === `${group}-title`,
        page.children,
      )!;
      const rows = tags('details', section.children);
      expect(rows).toHaveLength(licences[group].length);
      rows.forEach((row, i) => {
        const { name, version, license, url, text } = licences[group][i];
        const summary = tags('summary', row.children)[0];
        expect(tags('span', summary.children).map(textOf)).toEqual([name, version, license]);
        expect(tags('a', row.children)[0].attribs.href).toBe(url);
        if (text) expect(textOf(tags('pre', row.children)[0])).toBe(normalize(text));
      });
    }
  });

  it('exports the German aliases too, and lists the published English documents in the sitemap', () => {
    for (const doc of [...VERSIONED, ...SINGLE]) {
      expect(existsSync(join(OUT, 'de', `${doc}.html`)), doc).toBe(true);
    }
    expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).toContain(`<loc>${SITE_URL}/privacy</loc>`);
    expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).toContain(`<loc>${SITE_URL}/licenses</loc>`);
  });
});

describe.skipIf(!built)('published document explanations', () => {
  it.each(legalPages)(
    'keeps new guidance outside accepted text and archives on /$path',
    ({ path, doc, version, locale }) => {
      const body = main(read(path));
      const note = DomUtils.findOne((el) => hasClass(el, 'dd-guidance'), body.children);
      expect(Boolean(note)).toBe(!version && ['privacy', 'terms', 'support'].includes(doc));
      if (!note) return;
      const de = locale === 'de';
      expect(DomUtils.findOne((el) => 'data-legal-text' in el.attribs, note.children)).toBeNull();
      if (doc === 'privacy') {
        expect(textOf(note)).toContain('www.ryftlab.de');
        expect(textOf(note)).toContain(de ? 'Direktwerbung' : 'direct marketing');
        expect(tags('a', note.children).map((a) => a.attribs.href)).toContain(
          localePath(locale, '/website-privacy'),
        );
      } else {
        expect(textOf(note)).toContain(de ? 'bis zum Ende der Beta' : 'until the beta ends');
        expect(tags('a', note.children).map((a) => a.attribs.href)).toContain(localePath(locale, '/privacy'));
      }
    },
  );
});
