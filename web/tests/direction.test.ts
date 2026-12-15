import { existsSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import { appDir } from '../scripts/lib/app-icon.mjs';
import { DIRECTION_COLOR_FILE, directionColors } from '../scripts/lib/direction-colors.mjs';
import tokens from '../src/styles/tokens.json';

// The Direction tokens (web D33 step 2b, D35): generated from the app's DirectionColor.swift at the pin,
// light only. Text on the Direction grounds reaches WCAG AA 4.5:1; Volt, Recovery and Strain are never text
// on Pure or Cloud (the owner's rule).
type Name = keyof typeof tokens.direction.colors;
const colors = tokens.direction.colors;

function luminance(hex: string) {
  const n = Number.parseInt(hex.slice(1), 16);
  const lin = (c: number) => {
    const s = c / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin((n >> 16) & 255) + 0.7152 * lin((n >> 8) & 255) + 0.0722 * lin(n & 255);
}

function contrast(fg: Name, bg: Name) {
  const [l1, l2] = [luminance(colors[fg]), luminance(colors[bg])].sort((x, y) => y - x);
  return (l1 + 0.05) / (l2 + 0.05);
}

/** The grounds text sits on: Pure (cards, white) and Cloud (the screen). */
const grounds: Name[] = ['pure', 'cloud'];
/** The colours a page may set text in. */
const text: Name[] = ['carbon', 'muted'];
/** Never text on Pure or Cloud: marks, fills and dots only. */
const neverText: Name[] = ['volt', 'recovery', 'strain'];

describe('the Direction colours', () => {
  it('are light-only opaque hex values, with the tint the handover names', () => {
    expect(Object.keys(colors).length).toBeGreaterThan(0);
    for (const [name, value] of Object.entries(colors)) expect(value, name).toMatch(/^#[0-9a-f]{6}$/);
    const volt = Number.parseInt(colors.volt.slice(1), 16);
    const rgb = [(volt >> 16) & 255, (volt >> 8) & 255, volt & 255].join(' ');
    expect(tokens.direction.tints).toEqual({ 'volt-50': `rgb(${rgb} / 0.5)` });
  });

  for (const fg of text) {
    for (const bg of grounds) {
      it(`${fg} on ${bg} reaches 4.5:1`, () => {
        expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
      });
    }
  }

  // The page steps set text only in `text`; this list is the contract they read. The owner's three stay
  // out of it, and the reason is pinned: each falls under 4.5:1 on a ground.
  it('keep Volt, Recovery and Strain out of the text colours', () => {
    for (const name of neverText) {
      expect(text, `${name} is never text on ${grounds.join(' or ')}`).not.toContain(name);
      expect(Math.min(...grounds.map((bg) => contrast(name, bg))), name).toBeLessThan(4.5);
    }
  });
});

describe('the Direction tokens match the app', () => {
  // The environment only: never the test runner's own argv. In CI the app is checked out at web/.app-ref.
  // A missing app skips outside CI; a file the parser can't read always fails.
  const dir = appDir(process.env, []);
  const present = existsSync(join(dir, DIRECTION_COLOR_FILE));
  if (!present && process.env.CI) {
    it('finds the app’s Direction colours', () => {
      throw new Error(`${join(dir, DIRECTION_COLOR_FILE)} not found (set RYFT_APP_DIR).`);
    });
    return;
  }
  it.skipIf(!present)(`equal ${DIRECTION_COLOR_FILE} at the pin`, () => {
    const fix = 'run `npm run tokens -- --app <the app at web/.app-ref>`';
    expect(colors, fix).toEqual(directionColors(dir));
  });
});

describe('the Direction web type scale', () => {
  const css = readFileSync(join(resolve(import.meta.dirname, '..'), 'src/styles/direction-type.css'), 'utf8');
  const body = css.replace(/\/\*[\s\S]*?\*\//g, '');

  it('holds no colour: colours come from the app (D33)', () => {
    expect(body).not.toMatch(/#[0-9a-f]{3,8}\b|rgba?\(|hsla?\(|color/i);
  });

  it('gives every style a mobile size next to its desktop size', () => {
    const sizes = [...body.matchAll(/--direction-type-([\w-]+?)-size:/g)].map(([, n]) => n);
    expect(sizes.length).toBeGreaterThan(10);
    for (const name of sizes.filter((n) => !/^(button-small|button|link|label|caption)$/.test(n))) {
      expect(body, name).toContain(`--direction-type-${name}-size-mobile:`);
    }
  });
});
