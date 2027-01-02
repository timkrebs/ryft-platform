import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { evaluate } from '@mdx-js/mdx';
import matter from 'gray-matter';
import { DomUtils, parseDocument } from 'htmlparser2';
import { renderToStaticMarkup } from 'react-dom/server';
import * as runtime from 'react/jsx-runtime';
import remarkGfm from 'remark-gfm';
import { describe, expect, it } from 'vitest';
import { frontOf, isBuilt } from '../scripts/lib/german-paths.mjs';
import { sitePolicyVersion } from '../scripts/lib/policy.mjs';

const root = 'content/legal';
// A text in review is not built (D478): only draft and published files have routes.
const documents = readdirSync(root, { recursive: true, encoding: 'utf8' })
  .filter((name) => name.endsWith('.mdx') && isBuilt(frontOf(join(root, name))))
  .sort();
const normalize = (text: string) => text.replace(/\s+/gu, ' ').trim();

describe.skipIf(!existsSync('out/index.html'))('exported legal documents', () => {
  it.each(documents)('preserves the approved text of %s on every route', async (file) => {
    const { content, data } = matter(readFileSync(join(root, file), 'utf8'));
    const [locale, doc, version] = file.slice(0, -4).split('/');
    const alias = (locale === 'en' ? '' : 'de/') + doc;
    const routes: string[] = [];
    if (version || locale === 'de') routes.push(alias + '/' + data.version);
    const current =
      locale === 'en' && doc === 'privacy'
        ? version === sitePolicyVersion('.')
        : file === documents.filter((name) => name.startsWith(locale + '/' + doc + '/')).at(-1);
    if (!version || current) routes.push(alias);

    // Compile the source with ordinary Markdown semantics, independently of the site's text transforms.
    const { default: Source } = await evaluate(content, { ...runtime, remarkPlugins: [remarkGfm] });
    const expected = normalize(
      DomUtils.textContent(parseDocument(renderToStaticMarkup(Source({ components: { Todo: 'mark' } })))),
    );

    for (const route of routes) {
      const html = parseDocument(readFileSync(join('out', route + '.html'), 'utf8'));
      const main = DomUtils.findOne((el) => el.name === 'main', html.children)!;
      // The legal text sits in the elements marked `data-legal-text` (the Direction document page, web D38):
      // the article, or on Support the lead and its topic cards.
      const bodies = DomUtils.findAll((el) => 'data-legal-text' in el.attribs, main.children);
      expect(bodies.length, route).toBeGreaterThan(0);
      expect(normalize(bodies.map((el) => DomUtils.textContent(el)).join(' ')), route).toBe(expected);
      const title = DomUtils.findOne((el) => el.name === 'h1', main.children)!;
      expect(DomUtils.textContent(title), route).toBe(data.title);
      const note = data.status === 'draft' ? data.draftNote : version && data.versionNote;
      if (note) expect(normalize(DomUtils.textContent(main)), route).toContain(normalize(note));
    }
  });
});
