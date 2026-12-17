import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { DomUtils, parseDocument } from 'htmlparser2';
import { describe, expect, it } from 'vitest';
import { brand } from '../src/components/direction/copy';
import { messages, type Locale } from '../src/lib/i18n';
import { versionParams } from '../src/lib/legal';
import { SITE_URL } from '../src/lib/site';

const OUT = 'out';
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

const normalize = (text: string) => text.replace(/\s+/gu, ' ').trim();
const textOf = (element: Element) => normalize(DomUtils.textContent(element));
const tags = DomUtils.getElementsByTagName;
type Element = ReturnType<typeof tags>[number];
const hasClass = (node: Element, name: string) => node.attribs.class?.split(' ').includes(name) ?? false;
const moduleClass = (node: Element, name: string) =>
  node.attribs.class?.split(' ').some((part) => part.endsWith(`_${name}`)) ?? false;
const read = (path: string) => parseDocument(readFileSync(join(OUT, `${path}.html`), 'utf8'));
const main = (doc: ReturnType<typeof read>) => tags('main', doc.children)[0];

const legalPages: { path: string; locale: Locale }[] = [
  ...['privacy', 'terms', 'impressum', 'support'].map((path) => ({ path, locale: 'en' as const })),
];
for (const doc of ['privacy', 'terms'] as const) {
  for (const { version } of await versionParams(doc))
    legalPages.push({ path: `${doc}/${version}`, locale: 'en' });
}
for (const doc of ['privacy', 'terms', 'impressum', 'support'] as const) {
  for (const { version } of await versionParams(doc, 'de')) {
    legalPages.push({ path: `de/${doc}/${version}`, locale: 'de' });
  }
}
const pages = [...legalPages, { path: 'licenses', locale: 'en' as const }];
const served = new Set(pages.map(({ path }) => `/${path}`));

describe.skipIf(!built)('built Direction documents', () => {
  it.each(legalPages)('keeps the legal body and facts of /$path', ({ path }) => {
    const live = main(read(path));
    const preview = main(read(`preview/${path}`));
    const prose = DomUtils.findOne((el) => moduleClass(el, 'prose'), live.children)!;
    // The title is legal text: unchanged, in the heading and the document title.
    const title = textOf(tags('h1', live.children)[0]);
    expect(textOf(tags('h1', preview.children)[0])).toBe(title);
    expect(textOf(tags('title', read(`preview/${path}`).children)[0])).toBe(title);
    const bodies = DomUtils.findAll((el) => 'data-legal-text' in el.attribs, preview.children);
    expect(normalize(bodies.map((el) => DomUtils.textContent(el)).join(' '))).toBe(textOf(prose));
    expect(bodies.flatMap((el) => tags('h2', el.children).map(textOf))).toEqual(
      tags('h2', prose.children).map(textOf),
    );
    expect(bodies.flatMap((el) => tags('mark', el.children).map(textOf))).toEqual(
      tags('mark', prose.children).map(textOf),
    );

    const liveLinks = tags('a', prose.children);
    const previewLinks = bodies.flatMap((el) => tags('a', el.children));
    expect(previewLinks.map(textOf)).toEqual(liveLinks.map(textOf));
    expect(previewLinks.map((a) => a.attribs.href)).toEqual(
      liveLinks.map(({ attribs: { href } }) => {
        const path = href.split(/[?#]/, 1)[0];
        return served.has(path) ? `/preview${href}` : href;
      }),
    );

    const liveMeta = DomUtils.findOne((el) => moduleClass(el, 'meta'), live.children);
    const previewMeta = DomUtils.findOne((el) => hasClass(el, 'dd-meta'), preview.children);
    expect(Boolean(previewMeta)).toBe(Boolean(liveMeta));
    if (liveMeta && previewMeta) {
      // The first two live spans hold version (including its note) and the localized in-force date or status.
      const [version, status] = tags('span', liveMeta.children);
      expect(tags('p', previewMeta.children).slice(0, 2).map(textOf)).toEqual(
        [version, status].map(textOf).map(brand),
      );
      const livePrevious = DomUtils.findOne((el) => moduleClass(el, 'previous'), liveMeta.children)!;
      const previewPrevious = DomUtils.findOne((el) => hasClass(el, 'dd-previous'), previewMeta.children)!;
      const [previousLabel, none] = tags('span', livePrevious.children);
      expect(textOf(tags('p', previewPrevious.children)[0])).toBe(brand(textOf(previousLabel)));
      if (!tags('a', livePrevious.children).length) {
        expect(textOf(tags('p', previewPrevious.children)[1])).toBe(brand(textOf(none)));
      }
      expect(tags('a', previewMeta.children).map((a) => [textOf(a), a.attribs.href])).toEqual(
        tags('a', liveMeta.children).map((a) => [textOf(a), `/preview${a.attribs.href}`]),
      );
    }

    for (const [liveClass, previewClass] of [
      ['draft', 'dd-draft'],
      ['archived', 'dd-archived'],
    ]) {
      const liveNote = DomUtils.findOne((el) => moduleClass(el, liveClass), live.children);
      const previewNote = DomUtils.findOne((el) => hasClass(el, previewClass), preview.children);
      expect(Boolean(previewNote)).toBe(Boolean(liveNote));
      if (liveNote && previewNote) {
        expect(textOf(previewNote)).toBe(brand(textOf(liveNote)));
        expect(tags('a', previewNote.children).map((a) => a.attribs.href)).toEqual(
          tags('a', liveNote.children).map((a) => `/preview${a.attribs.href}`),
        );
      }
    }
  });

  it.each(pages)('exports /preview/$path as isolated HTML in $locale', ({ path, locale }) => {
    const preview = read(`preview/${path}`);
    const body = main(preview);
    expect(tags('html', preview.children)[0].attribs.lang).toBe(locale);
    const titles = tags('h1', preview.children);
    expect(titles).toHaveLength(1);
    expect(textOf(tags('title', preview.children)[0])).toBe(textOf(titles[0]));
    expect(body.attribs).toMatchObject({ id: 'main', tabindex: '-1' });
    const skip = DomUtils.findOne((el) => hasClass(el, 'dx-skip'), preview.children)!;
    expect(skip.attribs.href).toBe('#main');
    expect(textOf(skip)).toBe(messages(locale).a11y.skip);
    const meta = tags('meta', preview.children);
    expect(meta.find((tag) => tag.attribs.name === 'robots')?.attribs.content).toContain('noindex');
    expect(
      meta.filter(({ attribs }) => /^(og|twitter):/.test(attribs.property ?? attribs.name ?? '')),
    ).toEqual([]);
    for (const name of ['script', 'form', 'style']) expect(tags(name, preview.children)).toEqual([]);
    const svgNodes = new Set(
      tags('svg', preview.children).flatMap((svg) => [svg, ...DomUtils.findAll(() => true, svg.children)]),
    );
    const outsideSvg = DomUtils.findAll((el) => !svgNodes.has(el), preview.children);
    expect(outsideSvg.filter((el) => 'style' in el.attribs)).toEqual([]);
    // Published source citations can be navigated to. The page itself loads only same-origin resources.
    const liveExternal = new Set(tags('a', main(read(path)).children).map((a) => a.attribs.href));
    for (const { name, attribs } of outsideSvg) {
      for (const url of [attribs.href, attribs.src, attribs.poster, attribs.srcset]) {
        if (!url || !/^(?:https?:)?\/\//i.test(url)) continue;
        if (name === 'a' && url === attribs.href && liveExternal.has(url)) continue;
        expect(new URL(url, SITE_URL).origin, url).toBe(SITE_URL);
      }
      if (name === 'link' && ['alternate', 'canonical'].includes(attribs.rel)) {
        expect(new URL(attribs.href, SITE_URL).pathname).toMatch(/^\/preview\//);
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
      const body = main(read(`preview/${path}`));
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
      const live = main(read(path));
      const liveContact = DomUtils.findOne(
        (el) => el.attribs['aria-labelledby'] === 'contact-title',
        live.children,
      )!;
      const original = tags('a', liveContact.children).map((a) => [brand(textOf(a)), a.attribs.href]);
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
    const page = main(read('preview/licenses'));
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

  it('keeps every preview document out of discovery files and links from public pages', () => {
    const paths = /\/preview\/(?:de\/)?(?:privacy|terms|impressum|support|licenses)(?=[/?#"'<>\s]|$)/;
    for (const name of ['sitemap.xml', 'robots.txt']) {
      expect(readFileSync(join(OUT, name), 'utf8')).not.toMatch(paths);
    }
    for (const name of readdirSync(OUT, { recursive: true, encoding: 'utf8' })) {
      if (!name.endsWith('.html') || name === 'preview.html' || name.startsWith('preview/')) continue;
      const doc = parseDocument(readFileSync(join(OUT, name), 'utf8'));
      expect(
        tags('a', doc.children).filter((a) => paths.test(a.attribs.href)),
        name,
      ).toEqual([]);
    }
    for (const path of ['privacy', 'terms', 'impressum', 'support', 'licenses']) {
      expect(existsSync(join(OUT, 'preview', 'de', `${path}.html`))).toBe(false);
    }
  });
});
