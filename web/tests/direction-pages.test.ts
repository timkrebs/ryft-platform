import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { DomUtils, parseDocument } from 'htmlparser2';
import { list, parse, type AtRule, type Node } from 'postcss';
import { createElement, type FunctionComponent } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import en from '../messages/en.json';
import de from '../messages/de.json';
import { brand } from '../src/components/direction/copy';
import { DirectionFaq, DirectionOpen, DirectionSticker } from '../src/components/direction/Pages';

const readCss = (name: string) =>
  parse(readFileSync(join(import.meta.dirname, '../src/styles', name), 'utf8'));
const styles = () => readCss('direction-pages.css');

function motionValues(name: string) {
  const values = new Map<string, string>();
  const scope = readCss(name).nodes.find((node) => node.type === 'rule');
  if (scope?.type !== 'rule') throw new Error(`Missing motion values in ${name}`);
  scope.walkDecls(/^--dx-/, ({ prop, value }) => {
    values.set(prop, value);
  });
  return values;
}

function expectGuards(node: Node) {
  const ancestors: AtRule[] = [];
  for (let parent = node.parent; parent; parent = parent.parent) {
    if (parent.type === 'atrule') ancestors.push(parent as AtRule);
  }
  const guards = ancestors.map(({ name, params }) => `${name} ${params}`);
  expect(guards, node.toString()).toContain('media (prefers-reduced-motion: no-preference)');
  expect(guards, node.toString()).toContain('supports (animation-timeline: view())');
}

const render = (page: FunctionComponent) => parseDocument(renderToStaticMarkup(createElement(page)));

describe('the Direction subpages', () => {
  it('uses the generated Direction colors', () => {
    const css = styles();
    css.walkDecls((decl) => {
      expect(decl.value, decl.toString()).not.toMatch(
        /#[0-9a-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix)\(/i,
      );
    });
    css.walkDecls(
      /^(?:color|background(?:-color)?|border(?:-.*)?|fill|stroke|(?:box|text)-shadow)$/,
      (decl) => {
        if (decl.prop === 'border-radius') return;
        expect(decl.value, decl.toString()).toMatch(/^(?:[\d.]+px solid )?var\(--direction-[\w-]+\)$/);
      },
    );
  });

  it('guards every motion declaration and excludes focus when applying motion', () => {
    const css = styles();
    const moving = /^(?:opacity|transform|translate|scale|rotate)$/;
    const motion = /^(?:animation|transition)(?:-|$)/;
    css.walkAtRules(/^(?:keyframes|starting-style)$/, (rule) => {
      expectGuards(rule);
      rule.walkDecls((decl) => {
        if (decl.prop !== 'animation-timing-function') expect(decl.prop).toMatch(moving);
      });
    });
    css.walkDecls((decl) => {
      if (moving.test(decl.prop) || motion.test(decl.prop)) expectGuards(decl);
      if (decl.prop === 'transition') {
        for (const value of list.comma(decl.value)) expect(list.space(value)[0]).toMatch(moving);
      }
      if (/^(?:animation|transition)$/.test(decl.prop) && decl.parent?.type === 'rule') {
        for (const selector of decl.parent.selectors) expect(selector).toContain(':not(:focus-within)');
      }
    });
  });

  it('uses the same film values as the Direction landing and Beta pages', () => {
    const values = motionValues('direction-pages.css');
    const shared = motionValues('direction-motion.css');
    for (const name of [
      'ease-move',
      'ease-fade',
      'ease-back',
      'scroll-per-s',
      'entry',
      'lag-90',
      'hero-lag',
      'copy-rise',
      'copy-s',
      'headline-rise',
      'headline-time',
      'tile-rise',
      'tile-s',
      'icon-scale',
    ]) {
      expect(shared.has(`--dx-${name}`), name).toBe(true);
      expect(values.get(`--dx-${name}`), name).toBe(shared.get(`--dx-${name}`));
    }
    for (const [name, value] of values) expect(value, name).toBe(shared.get(name));
  });

  it('renders every FAQ item once, in topic order with the original order within each topic', () => {
    const doc = render(DirectionFaq);
    const sections = DomUtils.getElementsByTagName('section', doc.children);
    const topics = [
      ...new Set([
        'Getting started',
        'Scores and signals',
        'Privacy and data',
        ...en.home.faq.items.map(({ topic }) => topic),
      ]),
    ];
    expect(
      sections.map((section) =>
        DomUtils.textContent(DomUtils.getElementsByTagName('h2', section.children)[0]),
      ),
    ).toEqual(topics);
    expect(
      sections
        .flatMap((section) => DomUtils.getElementsByTagName('details', section.children))
        .map(({ children }) => {
          const [link] = DomUtils.getElementsByTagName('a', children);
          return {
            q: DomUtils.textContent(DomUtils.getElementsByTagName('summary', children)[0]),
            a: DomUtils.textContent(DomUtils.getElementsByTagName('p', children)[0]),
            link: link && { href: link.attribs.href, label: DomUtils.textContent(link) },
          };
        }),
    ).toEqual(
      topics.flatMap((topic) =>
        en.home.faq.items
          .filter((item) => item.topic === topic)
          .map(({ q, a, link }) => ({
            q: brand(q),
            a: brand(a),
            link: link && { href: `/preview${link.href}`, label: brand(link.label) },
          })),
      ),
    );
  });

  it.each([
    { open: false, testflightUrl: null },
    { open: true, testflightUrl: null },
    { open: false, testflightUrl: 'https://testflight.apple.com/join/Example' },
    { open: true, testflightUrl: 'https://testflight.apple.com/join/Example' },
  ])('uses the live beta condition with $open and $testflightUrl', (props) => {
    const doc = parseDocument(renderToStaticMarkup(createElement(DirectionOpen, props)));
    const main = DomUtils.getElementById('main', doc.children)!;
    const links = DomUtils.getElementsByTagName('a', main.children);
    const showTestflight = props.open && Boolean(props.testflightUrl);
    expect(links.map((link) => [DomUtils.textContent(link), link.attribs.href, link.attribs.class])).toEqual(
      showTestflight
        ? [
            [en.open.testflight, props.testflightUrl, 'dx-button dx-button-primary'],
            [brand(en.open.about), '/preview', 'dx-button dx-button-secondary'],
          ]
        : [[brand(en.open.about), '/preview', 'dx-button dx-button-primary']],
    );
  });

  it('carries the complete English and German sticker copy', () => {
    const doc = render(DirectionSticker);
    const heading = DomUtils.getElementsByTagName('h1', doc.children)[0];
    const section = DomUtils.getElementsByTagName('section', doc.children).find(
      (s) => s.attribs.lang === 'de',
    )!;
    expect(DomUtils.textContent(heading)).toBe(brand(en.sticker.title));
    expect(DomUtils.textContent(DomUtils.getElementsByTagName('p', heading.parent!.children)[0])).toBe(
      brand(en.sticker.body),
    );
    expect(DomUtils.textContent(DomUtils.getElementsByTagName('h2', section.children)[0])).toBe(
      brand(de.sticker.title),
    );
    expect(DomUtils.textContent(DomUtils.getElementsByTagName('p', section.children)[0])).toBe(
      brand(de.sticker.body),
    );
  });
});
