import { describe, expect, it } from 'vitest';
import en from '../messages/en.json';
import de from '../messages/de.json';

/** Every string in a nested object or array, with its dotted path (arrays by index). */
function leaves(tree: unknown, prefix = ''): [string, string][] {
  if (typeof tree === 'string') return [[prefix.slice(0, -1), tree]];
  if (tree && typeof tree === 'object') {
    return Object.entries(tree).flatMap(([k, v]) => leaves(v, `${prefix}${k}.`));
  }
  throw new Error(`${prefix}: not a string`);
}

describe('UI strings', () => {
  const enKeys = new Map(leaves(en));

  it('matches the English keys and placeholders used by the German pages', () => {
    const shared = ['a11y', 'site', 'nav', 'footer', 'legal', 'beta', 'sticker', 'direction'];
    const englishOnly = new Set([
      'a11y.sampleData',
      'site.name',
      'nav.menu',
      'footer.science',
      'footer.beta',
      'legal.privacyTitle',
      'legal.termsTitle',
      'legal.impressumTitle',
      'legal.supportTitle',
      'legal.archived',
      'legal.toCurrent',
      'legal.steps.alt',
    ]);
    const expected = new Map(
      [...enKeys].filter(
        ([key]) =>
          key === 'licenses.intro' ||
          key === 'licenses.photos' ||
          key === 'landing.betaOpens' ||
          (shared.includes(key.split('.')[0]) && !englishOnly.has(key)),
      ),
    );
    const placeholders = (value: string) => [...value.matchAll(/\{(\w+)\}/g)].map(([, key]) => key).sort();
    const actual = new Map(leaves(de));
    expect([...actual.keys()].sort()).toEqual([...expected.keys()].sort());
    for (const [path, value] of actual) {
      expect(value.trim(), path).not.toBe('');
      expect(placeholders(value), path).toEqual(placeholders(expected.get(path)!));
    }
  });

  it('are never empty', () => {
    for (const [key, value] of enKeys) expect(value.trim(), key).not.toBe('');
  });

  it('use only {placeholders} the views fill', () => {
    // Every placeholder the views fill ({holder} is split out by the Licences view).
    const known = new Set([
      'year',
      'holder',
      'policy',
      'n',
      'license',
      'version',
      'date',
      'model',
      'values',
      'today',
      'name',
    ]);
    for (const [key, value] of enKeys) {
      for (const [, name] of value.matchAll(/\{(\w+)\}/g))
        expect(known.has(name), `${key}: {${name}}`).toBe(true);
    }
  });
});

it('explains which scores need heart rate and how a logged strength session contributes Strain', () => {
  const answer = en.home.faq.items.find((item) => item.q === 'Which devices work?')!.a;
  expect(answer).not.toMatch(/Strain[^.]*stay empty/);
  expect(answer).toMatch(/strength session[^.]*log[^.]*Train[^.]*Strain[^.]*sets/i);
  expect(answer).toMatch(
    /Strain, Recovery and Readiness from heart rate[^.]*watch or ring[^.]*Apple Health/i,
  );
  if (/check.in/i.test(answer)) expect(answer).toMatch(/privacy policy of 17 December 2026/i);
});
