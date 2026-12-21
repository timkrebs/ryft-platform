import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement, type FunctionComponent } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import en from '../messages/en.json';
import { Landing } from '../src/components/direction/Landing';
import { landingCopy } from '../src/components/direction/landing-copy';
import { DirectionFaq } from '../src/components/direction/Pages';

// The owner's sentence on price (D12 B, 2026-12-21), word for word. It is the only answer to a cost question on
// the site, and no live page says "no subscription": the privacy text in force describes RYFT Plus.
const SENTENCE = {
  en: 'The beta is free. Your scores, your history and the export of your data stay free after the beta too. If RYFT Plus comes later, it adds features; it never takes away what you already have.',
  de: 'Die Beta ist kostenlos. Deine Werte, dein Verlauf und der Export deiner Daten bleiben auch nach der Beta kostenlos. Wenn später RYFT Plus kommt, kommen Funktionen dazu; was du schon hast, bleibt.',
} as const;
const STALE = /no subscription|free during the beta|kein(?:e)? Abo|ohne Abo/i;

const text = (html: string) => DomUtils.textContent(parseDocument(html)).replace(/\s+/g, ' ');
const renderPage = (page: FunctionComponent) => text(renderToStaticMarkup(createElement(page)));
const renderLanding = (locale: 'en' | 'de') =>
  text(renderToStaticMarkup(createElement<{ locale?: 'en' | 'de' }>(Landing, { locale })));

describe('what the site says about price', () => {
  it('answers the cost question in the FAQ with the sentence', () => {
    const cost = en.home.faq.items.find((item) => item.q === 'Does ryft cost anything?');
    expect(cost?.a).toBe(SENTENCE.en);
    const page = renderPage(DirectionFaq);
    expect(page).toContain(SENTENCE.en);
    expect(page).not.toMatch(STALE);
  });

  it.each(['en', 'de'] as const)('answers the cost question on the %s home with the sentence', (locale) => {
    const [, answer] = landingCopy[locale].questions.find(([q]) => /cost|kostet/i.test(q))!;
    expect(answer).toBe(SENTENCE[locale]);
    const page = renderLanding(locale);
    expect(page).toContain(SENTENCE[locale]);
    expect(page).not.toMatch(STALE);
  });
});

// The built site (out/), every page. Skipped before a build unless REQUIRE_OUT=1 (CI's "Tests on the built site").
const OUT = 'out';
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

function* pages(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* pages(p);
    else if (p.endsWith('.html')) yield p;
  }
}

describe.skipIf(!built)('the built site on price', () => {
  it('serves the sentence on /faq, / and /de', () => {
    const page = (file: string) => text(readFileSync(join(OUT, file), 'utf8'));
    expect(page('faq.html')).toContain(SENTENCE.en);
    expect(page('index.html')).toContain(SENTENCE.en);
    expect(page('de.html')).toContain(SENTENCE.de);
  });

  it('says "no subscription" on no page', () => {
    const stale = [...pages(OUT)].filter((file) => STALE.test(text(readFileSync(file, 'utf8'))));
    expect(stale.map((file) => relative(OUT, file))).toEqual([]);
  });
});
