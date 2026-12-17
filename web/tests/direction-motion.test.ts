import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { list, parse, type AtRule, type Node } from 'postcss';
import { describe, expect, it } from 'vitest';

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
  expect(guards, node.toString()).toContain('supports (animation-timeline: view())');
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
        expect(selector.replace(/\s+/g, '').endsWith(focusExclusion), selector).toBe(true);
      }
    });
  });

  it('defines the navigation and hero load entrances as starting styles', () => {
    const selectors: string[] = [];
    motion().walkAtRules('starting-style', (starting) => {
      starting.walkRules((rule) => {
        selectors.push(rule.selector);
      });
    });
    for (const target of [
      '.dx-nav-wrap',
      '.dl-display .dl-word',
      '.dl-hero-text > .dx-pill',
      '.dl-hero-lead',
      '.dl-hero-actions',
      '.dl-facts',
    ]) {
      expect(selectors.join('\n'), target).toContain(target);
    }
  });

  it('only animates the properties allowed by the films', () => {
    const css = motion();
    css.walkAtRules(motionAtRule, (frames) => {
      frames.walkDecls((decl) => {
        if (decl.prop === 'animation-timing-function') return;
        expect(moving.has(decl.prop), `${frames.params}: ${decl.prop}`).toBe(true);
      });
    });
    css.walkDecls(/^(?:-webkit-)?transition(?:-property)?$/, (decl) => {
      for (const value of list.comma(decl.value)) {
        const [property] = list.space(value);
        expect(property && moving.has(property), decl.toString()).toBe(true);
      }
    });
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
          name.startsWith('direction') && name.endsWith('.css') && ![MOTION, DOCUMENTS].includes(name),
      )
      .map((name) => join(STYLES, name));
    const modules = moduleStyles();
    // direction-pages.css (step 9) moves on its own, guarded; tests/direction-pages.test.ts holds it.
    for (const path of [...direction.filter((p) => !p.endsWith('/direction-pages.css')), ...modules]) {
      const css = readCss(path);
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
      'lag-110': '22px',
      'lag-120': '24px',
      'lag-250': '50px',
      'lag-300': '60px',
      'parallax-range': '820px',
      'headline-rise': '44px',
      'headline-time': '1s',
      'headline-overlap': '0.55',
    })) {
      expect(values.get(`--dx-${name}`), name).toBe(value);
    }
    const page = readFileSync(join(ROOT, 'src/app/(direction)/preview/page.tsx'), 'utf8');
    expect(page).toContain("import '@/styles/direction-motion.css'");
  });
});
