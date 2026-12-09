import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import matter from 'gray-matter';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import en from '../messages/en.json';
import docsConfig from '../science-docs/firebase.docs.json';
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

it('requires the restrictive directives in the docs Hosting policy', () => {
  const policies = docsConfig.hosting.headers.flatMap((rule) =>
    rule.headers.filter(({ key }) => key.toLowerCase() === 'content-security-policy'),
  );
  expect(policies).toHaveLength(1);
  const directives = policies[0].value.split(';').map((part) => part.trim().split(/\s+/));
  const expected = {
    'default-src': ["'none'"],
    'script-src': ["'none'"],
    'style-src': ["'self'"],
    'img-src': ["'self'"],
    'connect-src': ["'none'"],
    'object-src': ["'none'"],
    'base-uri': ["'none'"],
    'form-action': ["'none'"],
    'frame-ancestors': ["'none'"],
  };
  for (const [required, expectedValues] of Object.entries(expected)) {
    const matches = directives.filter(([name]) => name.toLowerCase() === required);
    expect(
      matches.map(([, ...values]) => values),
      required,
    ).toEqual([expectedValues]);
  }
});

function expectRescoreAdvice(copy: string) {
  expect(copy).toContain('2026.12.3');
  expect(copy).toContain('455 days for accounts with current consent to health-data processing');
  expect(copy).not.toMatch(/every account/i);
  expect(copy).toMatch(/compare (?:the |their )?stored model versions/i);
  expect(copy).not.toMatch(/history is scored again|earlier days can be compared under the same rules/i);
}

it('explains the historical score window in the Model versions reference', () => {
  const mdx = readFileSync('content/science/en.mdx', 'utf8');
  expectRescoreAdvice(mdx.split('<h2 id="versions">')[1].split('<h2')[0]);
});

it('explains the historical score window in the versions guide answer', () => {
  expectRescoreAdvice(guides.find(({ id }) => id === 'versions')!.answer);
});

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
  it('explains the historical score window in the versions FAQ', () => {
    const page = html('versions');
    expectRescoreAdvice(page.split('<h2 id="example">')[1].split('</p>')[0]);
    expect(page).not.toMatch(/history is scored again|earlier days can be compared under the same rules/i);
  });

  it.each(['readiness', 'recovery', 'strain', 'sleep', 'baselines'])(
    'places the wellness notice directly before the method on %s',
    (id) => {
      const page = html(id);
      const disclaimer = en.home.scores.disclaimer;
      expect(page.split(disclaimer)).toHaveLength(2);
      expect(page).toContain(`Method details</h2><p class="wellness" role="note">${disclaimer}</p><article>`);
    },
  );

  it.each(['sources', 'versions', 'journal'])('keeps the method on %s free of a score notice', (id) => {
    expect(html(id)).not.toContain(en.home.scores.disclaimer);
  });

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
