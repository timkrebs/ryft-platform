import { readFileSync } from 'node:fs';
import { parse } from 'postcss';
import { expect, it } from 'vitest';

it('shows Enlarge only behind the combined :open and shape() support check', () => {
  const css = parse(readFileSync(new URL('../src/views/atlas/edition.css', import.meta.url), 'utf8'));
  const displays: { value: string; condition: string | null }[] = [];
  css.walkRules((rule) => {
    if (!rule.selectors.some((selector) => selector.endsWith('.enlarge'))) return;
    rule.walkDecls('display', ({ value }) => {
      const parent = rule.parent;
      const condition = parent?.type === 'atrule' && parent.name === 'supports' ? parent.params : null;
      displays.push({ value, condition });
      if (value === 'none') {
        expect(rule.selectors).toContain('.gallery-frame .enlarge');
        expect(parent?.type).toBe('root');
      }
    });
  });
  expect(displays).toEqual([
    { value: 'none', condition: null },
    { value: 'grid', condition: expect.stringMatching(/^selector\(:open\)\s+and\s+\(clip-path:\s*shape\(/) },
  ]);
});
