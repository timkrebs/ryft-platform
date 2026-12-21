import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { list, parse, type AtRule, type Node, type Rule } from 'postcss';
import { describe, expect, it } from 'vitest';
import { Landing } from '../src/components/direction/Landing';

const ROOT = join(import.meta.dirname, '..');
const STYLES = join(ROOT, 'src/styles');
const MOTION = 'direction-motion.css';
const DOCUMENTS = 'direction-documents.css';
const readCss = (path: string) => parse(readFileSync(path, 'utf8'), { from: path });
const motion = () => readCss(join(STYLES, MOTION));
const animation = /^(?:-webkit-)?animation(?:-|$)/;
const transition = /^(?:-webkit-)?transition(?:-|$)/;
const motionAtRule = /^(?:(?:-webkit-)?keyframes|starting-style)$/;
const moving = new Set(['transform', 'translate', 'scale', 'rotate', 'opacity']);
const focusExclusion = ':not(:focus-visible):not(:has(:focus-visible))';

function atRulesAbove(node: Node) {
  const rules: AtRule[] = [];
  for (let parent = node.parent; parent; parent = parent.parent) {
    if (parent.type === 'atrule') rules.push(parent as AtRule);
  }
  return rules;
}

function expectGuards(node: Node) {
  const guards = atRulesAbove(node).map(({ name, params }) => `${name} ${params}`);
  expect(guards, node.toString()).toContain('media (prefers-reduced-motion: no-preference)');
  if ('prop' in node && /(?:timeline|range)/.test(String(node.prop))) {
    expect(guards).toContain('supports (animation-timeline: view())');
  }
}

function moduleStyles() {
  const dir = join(ROOT, 'src/components/direction');
  const paths = readdirSync(dir, { recursive: true, withFileTypes: true }).flatMap((entry) => {
    if (!entry.isFile()) return [];
    const path = join(entry.parentPath, entry.name);
    if (entry.name.endsWith('.module.css')) return [path];
    if (!/\.tsx?$/.test(entry.name)) return [];
    const source = readFileSync(path, 'utf8');
    return [...source.matchAll(/\b(?:from|import)\s*['"]([^'"]+\.module\.css)['"]/g)].map(([, specifier]) =>
      specifier!.startsWith('@/')
        ? join(ROOT, 'src', specifier!.slice(2))
        : resolve(dirname(path), specifier!),
    );
  });
  return new Set(paths);
}

describe('Direction motion', () => {
  it('guards animations, transitions and start states and excludes keyboard focus where motion starts', () => {
    const css = motion();
    css.walkAtRules(motionAtRule, expectGuards);
    css.walkDecls((decl) => {
      const ancestors = atRulesAbove(decl);
      if (
        !animation.test(decl.prop) &&
        !transition.test(decl.prop) &&
        !moving.has(decl.prop) &&
        !ancestors.some(({ name }) => name === 'starting-style')
      )
        return;
      expectGuards(decl);
      if (ancestors.some(({ name }) => name.endsWith('keyframes')) || transition.test(decl.prop)) return;
      if (decl.parent?.type !== 'rule') throw new Error(decl.toString());
      for (const selector of decl.parent.selectors) {
        if (selector.includes('.dl-')) {
          expect(selector).toMatch(/:not\(:focus-(?:within|visible)\)/);
        } else expect(selector.replace(/\s+/g, '').endsWith(focusExclusion), selector).toBe(true);
      }
    });
  });

  it('runs the entrance and selector independently of scroll timelines and never loops', () => {
    const names: string[] = [];
    motion().walkDecls('animation', (d) => {
      if (d.parent?.type !== 'rule' || !d.parent.selector.includes('.dl-')) return;
      expect(d.value).not.toContain('infinite');
      if (!atRulesAbove(d).some((r) => r.name === 'supports')) names.push(d.parent.selector);
    });
    for (const target of ['.dl-intro', '.dl-stage', '.dl-device', '.dl-track', '.dl-score-panel'])
      expect(names.join(' ')).toContain(target);
    motion().walkAtRules('keyframes', (r) => {
      if (!r.params.startsWith('dl-')) return;
      expect(atRulesAbove(r).some((a) => a.params.includes('no-preference'))).toBe(true);
    });
  });
  it('guards scroll effects, with full bars and photos at rest', () => {
    const scroll = /^(animation-timeline|view-timeline-name|animation-range|timeline-scope)$/;
    motion().walkDecls(scroll, expectGuards);
    expect(motion().toString()).toContain('.dl-stages');
    expect(motion().toString()).toContain('.dl-photo');
  });

  it('only animates the properties allowed by the films', () => {
    const css = motion();
    const inkSteps: string[] = [];
    const skySteps: string[] = [];
    css.walkAtRules(motionAtRule, (frames) => {
      const ink = frames.name === 'keyframes' && frames.params === 'dl-ink';
      const sky = frames.name === 'keyframes' && frames.params === 'dl-sky';
      const glass = frames.name === 'keyframes' && frames.params === 'dl-glass';
      frames.walkDecls((decl) => {
        if (decl.prop === 'animation-timing-function') {
          if (decl.parent?.type === 'rule') {
            const step = `${decl.parent.selector} ${decl.value}`;
            if (ink) inkSteps.push(step);
            if (sky) skySteps.push(step);
          }
          return;
        }
        expect(
          moving.has(decl.prop) ||
            (ink && decl.prop === 'color') ||
            (glass && ['backdrop-filter', '-webkit-backdrop-filter'].includes(decl.prop)) ||
            (frames.params.startsWith('dl-') && ['clip-path', 'stroke-dashoffset'].includes(decl.prop)),
          `${frames.params}: ${decl.prop}`,
        ).toBe(true);
      });
    });
    expect(inkSteps).toEqual(['45.8% step-start']);
    expect(skySteps).toEqual(inkSteps);
    css.walkDecls(/^(?:-webkit-)?transition(?:-property)?$/, (decl) => {
      for (const value of list.comma(decl.value)) {
        const [property] = list.space(value);
        expect(property && (moving.has(property) || property === 'visibility'), decl.toString()).toBe(true);
      }
    });
  });

  it('pins the morning stage only under the motion guards and leaves its static state unpinned', () => {
    const pinned: string[] = [];
    motion().walkDecls((decl) => {
      const selector = decl.parent?.type === 'rule' ? (decl.parent as Rule).selector : '';
      const pin =
        (decl.prop === 'position' && decl.value === 'sticky') ||
        decl.prop === 'scroll-margin-top' ||
        (decl.prop === 'height' && selector.includes('.dl-runner'));
      if (!pin) return;
      const guards = atRulesAbove(decl).map(({ name, params }) => `${name} ${params}`);
      expect(guards, decl.toString()).toContain('media (prefers-reduced-motion: no-preference)');
      expect(guards, decl.toString()).toContain('supports (animation-timeline: view())');
      pinned.push(decl.prop);
    });
    expect([...new Set(pinned)].sort()).toEqual(['height', 'position', 'scroll-margin-top']);
    // Runner heights stay at or under 300svh.
    motion().walkDecls('--dl-run', (decl) => {
      expect(Number.parseFloat(decl.value), decl.toString()).toBeLessThanOrEqual(300);
    });
    readCss(join(STYLES, 'direction-landing.css')).walkDecls((decl) => {
      expect(decl.prop).not.toMatch(/^(?:view-timeline|scroll-margin)/);
      expect(decl.value).not.toBe('sticky');
    });
  });

  it('draws the three sample rings from the page’s own scores and keeps the stage’s extras decorative', () => {
    for (const locale of ['en', 'de'] as const) {
      const html = renderToStaticMarkup(createElement<{ locale?: 'en' | 'de' }>(Landing, { locale }));
      const stage = html.match(/<div class="dl-morning">([\s\S]*?)<fieldset/)?.[1] ?? '';
      const arcs = [...stage.matchAll(/<circle class="dl-ring-arc"[^>]*stroke-dashoffset="(\d+)"/g)];
      expect(arcs.map((m) => m[1])).toEqual(['18', '9', '41']);
      expect(stage.match(/<svg[^>]*aria-hidden="true"/g)).toHaveLength(3);
      const hours = '<span class="dl-hours" aria-hidden="true"><span>23:38</span><span>03:00</span></span>';
      expect(stage).toContain(hours);
      expect(stage.match(/<small>[^<]+<\/small>/g)).toEqual([
        `<small>${locale === 'en' ? 'Sample data' : 'Beispieldaten'}</small>`,
      ]);
      // The stage adds nothing to the tab order.
      expect(stage).not.toMatch(/<(?:a|button|input|select|textarea|summary)\b|tabindex/i);
    }
  });

  it('guards document motion, holds focused cards still and only moves transform or opacity', () => {
    const css = readCss(join(STYLES, DOCUMENTS));
    css.walkAtRules(motionAtRule, (frames) => {
      expectGuards(frames);
      frames.walkDecls((decl) => expect(moving.has(decl.prop), decl.toString()).toBe(true));
    });
    css.walkDecls(animation, (decl) => {
      expectGuards(decl);
      if (decl.parent?.type !== 'rule') throw new Error(decl.toString());
      for (const selector of decl.parent.selectors) expect(selector).toContain(':not(:focus-within)');
    });
  });

  it('keeps the other Direction stylesheets still', () => {
    const direction = readdirSync(STYLES)
      .filter(
        (name) =>
          name.startsWith('direction') &&
          name.endsWith('.css') &&
          ![MOTION, DOCUMENTS, 'direction-device.css'].includes(name),
      )
      .map((name) => join(STYLES, name));
    const modules = moduleStyles();
    // direction-pages.css (step 9) moves on its own, guarded; tests/direction-pages.test.ts holds it.
    for (const path of [...direction.filter((p) => !p.endsWith('/direction-pages.css')), ...modules]) {
      const css = readCss(path);
      // D40 limits About motion to the heading and photograph, with no hidden text.
      if (path.endsWith('/direction-about.css')) {
        const frames: string[] = [];
        css.walkAtRules(motionAtRule, (rule) => {
          expectGuards(rule);
          expect(rule.name).toBe('keyframes');
          frames.push(rule.params);
          rule.walkDecls((decl) => expect(decl.prop).toBe('transform'));
          rule.remove();
        });
        expect(frames).toEqual(['da-lift', 'da-settle']);
        const effects: string[] = [];
        css.walkDecls(animation, (decl) => {
          expectGuards(decl);
          if (decl.parent?.type !== 'rule') throw new Error(decl.toString());
          effects.push(decl.parent.selector + ' ' + decl.toString());
          decl.remove();
        });
        expect(effects).toEqual([
          '.da-cover h1 animation: da-lift 1s cubic-bezier(0.16, 1, 0.3, 1)',
          '.da-story img animation: da-settle linear both',
          '.da-story img animation-timeline: view()',
          '.da-story img animation-range: entry 0% cover 65%',
        ]);
      }
      // D39 permits just the mobile menu fade. Check its guard before testing the remaining sheet.
      if (path.endsWith('/direction.css')) {
        css.walkAtRules('media', (rule) => {
          if (rule.params !== '(prefers-reduced-motion: no-preference)') return;
          rule.walkRules((child) => {
            expect(child.selector).toBe('.dx-nav-panel:is(:popover-open, :target)');
          });
          rule.walkDecls((decl) => {
            expect(['transition: opacity 140ms ease-out', 'opacity: 0']).toContain(decl.toString());
          });
          rule.remove();
        });
      }
      css.walkAtRules(motionAtRule, (rule) => expect.fail(`@${rule.name} in ${path}`));
      css.walkDecls((decl) => {
        expect(decl.prop, path).not.toMatch(animation);
        expect(decl.prop, path).not.toMatch(transition);
        if (decl.prop === 'opacity') expect(Number.parseFloat(decl.value), path).not.toBe(0);
      });
    }
  });

  it('uses the lead’s film values and keeps the motion stylesheet local to the landing page', () => {
    const css = motion();
    const scope = css.nodes.find((node) => node.type === 'rule');
    expect(scope?.type).toBe('rule');
    if (scope?.type !== 'rule') throw new Error('Missing motion values');
    const values = new Map<string, string>();
    scope.walkDecls((decl) => {
      expect(decl.prop).toMatch(/^--dx-/);
      values.set(decl.prop, decl.value);
    });
    for (const [name, value] of Object.entries({
      'ease-move': 'cubic-bezier(0.16, 1, 0.3, 1)',
      'ease-fade': 'ease-out',
      'ease-back': 'cubic-bezier(0.34, 1.56, 0.64, 1)',
      'scroll-per-s': '200px',
      entry: '100px',
      'bar-entry': '150px',
      'lag-90': '18px',
      'lag-120': '24px',
      'headline-rise': '44px',
      'headline-time': '1s',
    })) {
      expect(values.get(`--dx-${name}`), name).toBe(value);
    }
    const page = readFileSync(join(ROOT, 'src/components/direction/Home.tsx'), 'utf8');
    expect(page).toContain("import '@/styles/direction-motion.css'");
  });
});
