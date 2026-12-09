import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import matter from 'gray-matter';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { guides } from '../science-docs/topics.mjs';
import { renderFormula } from '../src/lib/mathml.mjs';
import { scienceGuide } from '../src/lib/science-docs';

const dir = 'out/science/docs';
const origin = 'https://docs.ryftlab.de';
const articles = [
  'sources',
  'baselines',
  'readiness',
  'recovery',
  'strain',
  'sleep',
  'journal',
  'limitations',
  'versions',
];
const pages = ['index', 'overview', 'topics', ...articles, '404'];
const html = (id: string) => readFileSync(join(dir, id + '.html'), 'utf8');

it('enables the science guide only for the exact release switch', () => {
  expect(scienceGuide('on')).toBe(origin + '/overview');
  for (const value of [undefined, '', 'off', 'ON', 'true', ' on']) expect(scienceGuide(value)).toBeNull();
});

// The reference component compiles its full MDX document during this render.
it.each([undefined, 'on'])(
  'renders the site links with the release switch set to %s',
  { timeout: 30_000 },
  async (value) => {
    vi.stubEnv('RYFT_SCIENCE_DOCS_LIVE', value);
    vi.resetModules();
    try {
      const { HomePage } = await import('../src/views/Home');
      const { SciencePage } = await import('../src/views/Science');
      const home = renderToStaticMarkup(HomePage({ locale: 'en' }));
      const science = renderToStaticMarkup(await SciencePage({ locale: 'en' }));
      const destination = value === 'on' ? origin + '/overview' : '/science';
      for (const page of [home, science]) {
        const links = [...page.matchAll(/<a\b[^>]*href="([^"]+)"[^>]*>Science<\/a>/g)];
        expect(links.length).toBeGreaterThan(0);
        expect(links.map(([, href]) => href)).toEqual(links.map(() => destination));
        expect(page.includes(origin)).toBe(value === 'on');
      }
      expect(science.includes('Explore the science documentation')).toBe(value === 'on');
    } finally {
      vi.unstubAllEnvs();
      vi.resetModules();
    }
  },
);

describe.skipIf(!existsSync('out'))('standalone science site', () => {
  it('exports the overview, topic index and nine reference articles', () => {
    expect(
      readdirSync(dir)
        .filter((file) => file.endsWith('.html'))
        .sort(),
    ).toEqual(pages.map((id) => id + '.html').sort());
    expect(guides.map(({ id }) => id).sort()).toEqual([...articles].sort());
  });

  it('shows the reviewed model and every source formula verbatim in section order', () => {
    const { content, data } = matter(readFileSync('content/science/en.mdx', 'utf8'));
    const sections = [...content.matchAll(/<h2 id="([^"]+)">[\s\S]*?<\/h2>([\s\S]*?)(?=<h2 id=|$)/g)];
    expect(sections.map(([, id]) => id).sort()).toEqual([...articles].sort());
    let total = 0;
    for (const [, id, body] of sections) {
      const formulas = [...body.matchAll(/<Formula\s+tex=\{String\.raw`([^`]*)`\}/g)];
      const expected = formulas.map(([, tex]) => renderFormula(tex));
      const page = html(id);
      expect(page.match(/<math\b[\s\S]*?<\/math>/g) ?? [], id).toEqual(expected);
      expect(page).toContain('Model ' + data.model);
      expect(page).toContain('Reviewed ' + data.checked);
      expect(page).toContain('href="' + origin + '/' + id + '"');
      total += expected.length;
    }
    expect(total).toBe(11);
  });

  it.each(pages)('%s uses script-free markup, same-origin resources and working links', (id) => {
    const page = html(id);
    expect(page).not.toMatch(/<script\b|\s(?:style|on[\w:-]+)\s*=/i);
    expect(page).toMatch(/<link\b[^>]*\brel="stylesheet"/);
    if (id === '404') {
      expect(page).toContain('href="/overview"');
      expect(page).toContain('href="/topics"');
    }
    // Hosting can serve 404.html at any depth. Resolve its references from a nested miss.
    const base = origin + (id === '404' ? '/missing/nested/page' : '/' + id);
    for (const [, tag, attrs] of page.matchAll(/<([\w:-]+)\b([^>]*)>/g)) {
      for (const [, attr, double, single, bare] of attrs.matchAll(
        /\s(src|href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi,
      )) {
        const url = new URL(double ?? single ?? bare, base);
        const resource = attr.toLowerCase() === 'src' || (tag === 'link' && !/\brel="canonical"/.test(attrs));
        if (resource) expect(url.origin).toBe(origin);
        if (url.origin !== origin || url.hash) continue;
        const file = join(dir, url.pathname);
        expect(existsSync(file) || existsSync(file + '.html'), url.href).toBe(true);
      }
    }
  });
});

describe.skipIf(!existsSync('out/index.html') || process.env.RYFT_SCIENCE_DOCS_LIVE === 'on')(
  'main site with docs off',
  () => {
    it.each(['index', 'science'])('keeps the existing Science destination on %s', (id) => {
      const page = readFileSync('out/' + id + '.html', 'utf8');
      expect(page).toContain('href="/science"');
      expect(page).not.toMatch(/docs\.ryftlab\.de|\/science\/docs|Explore the science documentation/);
    });

    it('excludes the guide from the main Hosting release', () => {
      expect(JSON.parse(readFileSync('firebase.json', 'utf8')).hosting.ignore).toContain('science/docs/**');
    });
  },
);
