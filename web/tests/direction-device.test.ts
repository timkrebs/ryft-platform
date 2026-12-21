import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { parse, type AtRule, type Node } from 'postcss';
import { describe, expect, it } from 'vitest';
import { Landing } from '../src/components/direction/Landing';

describe('Today to Sleep', () => {
  for (const locale of ['en', 'de'] as const) {
    it(`keeps one accessible Today image and a readable sleep comparison (${locale})`, () => {
      const html = renderToStaticMarkup(createElement<{ locale: typeof locale }>(Landing, { locale }));
      const rail = html.match(/<div class="dl-rail">[\s\S]*?<nav class="dl-track"/)?.[0] ?? '';
      expect(rail.match(/<img /g)).toHaveLength(1);
      expect(rail).toMatch(/<img alt="[^"]*82 ?%[^"]*91 ?%[^"]*"/);
      expect(rail).toContain('class="dl-layers" aria-hidden="true"');
      expect(rail).toContain('<figure class="dl-callout">');
      expect(rail).toContain(locale === 'en' ? '45 minutes short' : '45 Minuten fehlen');
      expect(rail).toContain(locale === 'en' ? '8h 17m' : '8 Std. 17 Min.');
      expect(rail).toContain(locale === 'en' ? '>7h 32m<' : '>7 Std. 32 Min.<');
      const face = rail.split('<div class="dl-face" aria-hidden="true">')[1]?.split('</svg>')[0] ?? '';
      expect(face).toContain(locale === 'en' ? 'Bed by 22:50' : 'Bis 22:50 ins Bett');
      expect(face).toContain(locale === 'en' ? 'Awake' : 'Wach');
      expect(face.match(/<rect /g)).toHaveLength(16);
      expect(rail).not.toMatch(/<(?:a|input|button|script)\b|tabindex/i);
    });
  }

  it('only adds a runway with screen motion, named timelines and ranges supported', () => {
    const css = parse(readFileSync(join(import.meta.dirname, '../src/styles/direction-device.css'), 'utf8'));
    const pins: string[] = [];
    css.walkDecls((decl) => {
      const guards: string[] = [];
      for (let p: Node | undefined = decl.parent; p; p = p.parent) {
        if (p.type === 'atrule') guards.push((p as AtRule).params);
      }
      if (!guards.length) {
        expect(decl.toString()).toMatch(/^display: (contents|none)$/);
        return;
      }
      expect(guards).toContain('(prefers-reduced-motion: no-preference)');
      expect(guards.join(' ')).toContain('screen and (min-height: 520px)');
      expect(guards.join(' ')).toContain('screen and (min-height: 690px)');
      expect(guards.join(' ')).not.toContain('max-aspect-ratio');
      expect(guards.join(' ')).toContain('view-timeline-name: --dl-device');
      expect(guards.join(' ')).toContain('animation-range: contain 0% contain 100%');
      if (decl.value === 'sticky') pins.push(decl.parent!.toString());
      if (decl.prop === 'animation-timeline') expect(decl.value).toBe('--dl-device');
    });
    expect(pins).toHaveLength(2);
    expect(pins[0]).toContain('.dl-pin');
    expect(pins[1]).toContain('.dl-callout');
    css.walkAtRules('keyframes', (frames) => {
      frames.walkDecls((decl) => expect(['transform', 'opacity']).toContain(decl.prop));
    });
    expect(css.toString()).not.toMatch(/\.dl-(morning|runner|how)\b|backdrop-filter|scroll-snap/);
  });
});
