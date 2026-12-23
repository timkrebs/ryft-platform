import { readFileSync } from 'node:fs';
import { evaluate } from '@mdx-js/mdx';
import matter from 'gray-matter';
import type { MDXComponents } from 'mdx/types';
import { createElement, type ReactElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import * as runtime from 'react/jsx-runtime';
import remarkGfm from 'remark-gfm';
import { describe, expect, it } from 'vitest';
import { brand } from '../src/components/direction/copy';
import { directionScienceText } from '../src/components/direction/Science';
import { loadMdx } from '../src/lib/content';

// loadMdx gained a text transform and an intro split for /preview/science (web D33 step 7). The live pages must
// render as before: legal texts untouched, public prose with brandText, and never a URL or an attribute changed.

type Render = (props: { components?: MDXComponents }) => ReactElement;
const render = (Content: Render, components?: MDXComponents) => renderToStaticMarkup(Content({ components }));
// The science text uses <Formula tex>; a stub keeps the tex attribute visible in the markup.
const science = { Formula: ({ tex }: { tex: string }) => createElement('code', { 'data-tex': tex }) };

describe('loadMdx', () => {
  it('leaves a legal text exactly as written (no brand transform)', async () => {
    for (const rel of [
      'legal/en/impressum.mdx',
      'legal/en/website-privacy.mdx',
      'legal/en/privacy/2026-12-17.mdx',
    ]) {
      const { content } = matter(readFileSync(`content/${rel}`, 'utf8'));
      const plain = await evaluate(content, { ...runtime, remarkPlugins: [remarkGfm], development: false });
      const { Content } = await loadMdx(rel);
      expect(render(Content), rel).toBe(render(plain.default as Render));
      expect(render(Content), rel).toMatch(/\b(?:RYFT|Ryft)\b/);
    }
  });

  it('applies brandText to public prose by default and the given transform when passed', async () => {
    const live = render((await loadMdx('science/en.mdx')).Content, science);
    const preview = render((await loadMdx('science/en.mdx', { text: brand })).Content, science);
    expect(live).toMatch(/\bryft\b/);
    expect(live).not.toMatch(/>[^<]*\bRYFT\b/);
    expect(preview).toMatch(/\bRYFT\b/);
    expect(preview).not.toMatch(/>[^<]*\bryft\b/);
  });

  it('changes only the Today placement claim in branded Direction science prose', async () => {
    const original = render((await loadMdx('science/en.mdx', { text: brand })).Content, science);
    const preview = render(
      (await loadMdx('science/en.mdx', { text: directionScienceText })).Content,
      science,
    );
    const placement = 'The number at the top of Today. It blends Recovery';
    expect(original).toContain(placement);
    expect(preview === original.replace(placement, 'Readiness blends Recovery')).toBe(true);
  });

  it('never changes a link destination or a component attribute', async () => {
    const source = matter(readFileSync('content/science/en.mdx', 'utf8')).content;
    const preview = render((await loadMdx('science/en.mdx', { text: () => 'X' })).Content, science);
    for (const [, href] of source.matchAll(/\]\(([^)]+)\)/g)) expect(preview).toContain(`href="${href}"`);
    const tex = [...source.matchAll(/String\.raw`([^`]+)`/g)].map(([, value]) => value);
    expect(tex.length).toBeGreaterThan(0);
    for (const value of tex) {
      const escaped = value
        .replaceAll('&', '&amp;')
        .replaceAll('"', '&quot;')
        .replaceAll("'", '&#x27;')
        .replaceAll('<', '&lt;')
        .replaceAll('>', '&gt;');
      expect(preview).toContain(`data-tex="${escaped}"`);
    }
  });

  it('splits before the first h2 only when asked', async () => {
    const whole = await loadMdx('science/en.mdx');
    expect(whole.Intro).toBeUndefined();
    const { Intro, Content } = await loadMdx('science/en.mdx', { text: brand, splitBeforeH2: true });
    const intro = render(Intro!, science);
    const body = render(Content, science);
    expect(intro).toContain('This page describes scoring model');
    expect(intro).not.toContain('<h2');
    expect(body.startsWith('<h2 id="sources">')).toBe(true);
    expect(body).not.toContain('This page describes scoring model');
    expect(render(whole.Content, science)).toContain('<h2 id="sources">');
  });
});
