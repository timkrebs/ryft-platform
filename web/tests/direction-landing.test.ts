import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import matter from 'gray-matter';
import { parse } from 'postcss';
import { describe, expect, it } from 'vitest';
import adminConfig from '../config/admin.json';
import en from '../messages/en.json';
import { builtHashes } from '../scripts/lib/csp.mjs';
import { cornerRadius } from '../scripts/lib/corner-radius.mjs';
import { IMAGES, SOURCE_DIR } from '../scripts/lib/direction-images.mjs';
import { allExcept, firebaseJson, jsRegExp } from '../scripts/lib/hosting.mjs';
import { FAQ_QUESTIONS, brand } from '../src/components/direction/copy';
import { PICTURES } from '../src/components/direction/Picture';
import { BETA_OPEN } from '../src/lib/site';
import tokens from '../src/styles/tokens.json';

// The Direction landing page, still (web D33 step 4): /preview, the CSS file that styles it, the app pictures it
// draws, and the copy it takes from the site. What the page level promises: no script, noindex, no live link to
// it, real alt text, one eager image, the files the markup names, the colours and type the CSS uses, the
// weights the cards show, the five open-or-closed details.
const ROOT = resolve(import.meta.dirname, '..');
const read = (path: string) => readFileSync(join(ROOT, path), 'utf8');

/** The CSS without comments. */
const strip = (css: string) => css.replace(/\/\*[\s\S]*?\*\//g, '');
const CSS = strip(read('src/styles/direction-landing.css'));

type Rule = { selector: string; decls: Map<string, string> };

/** Every declaration block of the CSS, at-rules flattened: a media block yields its own rules. */
function rules(css: string): Rule[] {
  const out: Rule[] = [];
  for (const [, selector, body] of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    const decls = new Map<string, string>();
    for (const part of body!.split(';')) {
      const i = part.indexOf(':');
      if (i > 0) decls.set(part.slice(0, i).trim(), part.slice(i + 1).trim());
    }
    out.push({ selector: selector!.trim().replace(/\s+/g, ' '), decls });
  }
  return out;
}
const RULES = rules(CSS);

// The colour maths (the same as tests/direction-shell.test.ts).
type Rgb = [number, number, number];
const colors: Record<string, string> = tokens.direction.colors;

function rgbOf(hex: string): Rgb {
  const n = Number.parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function luminance([r, g, b]: Rgb) {
  const lin = (c: number) => {
    const s = c / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrast(a: Rgb, b: Rgb) {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
}

/** `top` at `alpha` over `under`. */
function over(top: Rgb, alpha: number, under: Rgb): Rgb {
  const mix = (i: number) => Math.round(top[i]! * alpha + under[i]! * (1 - alpha));
  return [mix(0), mix(1), mix(2)];
}

const tone = (name: string) => rgbOf(colors[name]!);

/** The token a `var(--direction-<name>)` value names. */
function tokenOf(value: string | undefined) {
  return /^var\(--direction-([a-z0-9-]+)\)$/.exec(value ?? '')?.[1];
}

/** `color-mix(in srgb, var(--direction-<name>) <n>%, transparent)`: the name and the share. */
function mixOf(value: string | undefined) {
  const m = /^color-mix\(in srgb, var\(--direction-([a-z0-9-]+)\) (\d+)%, transparent\)$/.exec(value ?? '');
  return m ? { name: m[1]!, percent: Number(m[2]) } : undefined;
}

/**
 * A page or a document holds a phrase, as a boolean: a failing `expect(page).toContain(…)` would print the whole
 * page. `yes` and `no` fail with the phrase.
 */
const holds = (text: string, needle: string | RegExp) =>
  typeof needle === 'string' ? text.includes(needle) : needle.test(text);
const yes = (text: string, needle: string | RegExp) =>
  expect(holds(text, needle), `has ${needle}`).toBe(true);
const no = (text: string, needle: string | RegExp) =>
  expect(holds(text, needle), `has ${needle}`).toBe(false);

describe('direction-landing.css: colours', () => {
  const tokensCss = read('src/styles/tokens.css');
  const typeCss = read('src/styles/direction-type.css');

  it('has no literal colour: no hex, rgb, hsl, named colour or colour function but color-mix of tokens', () => {
    expect(CSS).not.toMatch(/#[0-9a-f]{3,8}\b/i);
    expect(CSS).not.toMatch(/\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|light-dark)\(/i);
    // Every color-mix mixes a Direction token with transparent, in sRGB.
    for (const [call] of CSS.matchAll(/color-mix\([^;]*?transparent\)/g)) {
      expect(call, call).toMatch(/^color-mix\(in srgb, var\(--direction-[a-z0-9-]+\) \d+%, transparent\)$/);
    }
    expect(CSS.match(/color-mix\(/g)!.length).toBe(
      CSS.match(/color-mix\(in srgb, var\(--direction-/g)!.length,
    );
  });

  it('uses only tokens that exist, and only Direction colours in colour properties', () => {
    for (const [, name] of CSS.matchAll(/var\(--(direction-[a-z0-9-]+)\)/g)) {
      expect(tokensCss + typeCss, name).toContain(`--${name}:`);
    }
    const colourProps =
      /^(?:color|background(?:-color)?|border(?:-(?:top|right|bottom|left|block|inline)(?:-(?:start|end))?)?(?:-color)?|outline(?:-color)?|fill|stroke)$/;
    for (const { selector, decls } of RULES) {
      for (const [prop, value] of decls) {
        if (prop.startsWith('--') || (!colourProps.test(prop) && prop !== 'box-shadow')) continue;
        for (const [, name] of value.matchAll(/var\(--([a-z0-9-]+)\)/g)) {
          expect(name, `${selector} { ${prop} }`).toMatch(/^direction-(?!type-)/);
        }
      }
    }
  });

  it('sets type only from the Direction type file', () => {
    const typeProps = /^(?:font-size|font-weight|line-height|letter-spacing|font-family)$/;
    const typeValue = /^(?:inherit|var\(--(?:direction-type|dx)-[a-z0-9-]+\))$/;
    const alias = /^--dx-.*-(?:size|line)$/;
    for (const { selector, decls } of RULES) {
      for (const [prop, value] of decls) {
        if (typeProps.test(prop)) expect(value, `${selector} { ${prop} }`).toMatch(typeValue);
        if (alias.test(prop)) expect(value, `${selector} { ${prop} }`).toMatch(/^var\(--direction-type-/);
      }
    }
  });

  it('draws no font: no @font-face, no font file', () => {
    expect(CSS).not.toMatch(/@font-face|\.woff2?\b|\.ttf\b|url\(/i);
  });
});

describe('direction-landing.css: text and contrast', () => {
  it('sets text only in Carbon or Muted, or Pure (or Pure at 72 %) on a Carbon ground: never Volt, Recovery, Sleep or Strain', () => {
    for (const { selector, decls } of RULES) {
      const value = decls.get('color');
      if (value === undefined || value === 'inherit') continue;
      const mix = mixOf(value);
      const name = mix ? mix.name : tokenOf(value);
      expect(['carbon', 'muted', 'pure'], `${selector} { color: ${value} }`).toContain(name);
      if (name !== 'pure') continue;
      // Pure text belongs to a Carbon ground: the Science card and its parts, or the dark pill.
      const classes = [...selector.matchAll(/\.(dx-[\w-]+|dl-[\w-]+)/g)].map((m) => m[1]!);
      expect(
        classes.some((c) => DARK_GROUNDS.some((root) => c.startsWith(root))),
        `${selector}: Pure text outside a Carbon ground`,
      ).toBe(true);
    }
  });

  // The classes that sit on Carbon (a part's name begins with its card's), each with its own Carbon rule.
  const DARK_GROUNDS = ['dl-science', 'dx-pill-dark'];
  it('gives every dark ground a Carbon background', () => {
    for (const root of DARK_GROUNDS) {
      const rule = RULES.find((r) => r.selector === `.${root}`);
      expect(tokenOf(rule?.decls.get('background')), root).toBe('carbon');
    }
  });

  const carbon = tone('carbon');
  const pure = tone('pure');
  // The hero's lead and facts sit on the glow: Volt at its centre share over Cloud.
  const glowShare = Number(/\.dl-glow\s*\{[^}]*?var\(--direction-volt\) (\d+)%/.exec(CSS)![1]) / 100;
  // The pairs the page makes: text on the page, on a card, on the panels, on the Volt card, on the Carbon card
  // with its translucent layers (the Pure share over Carbon).
  const pairs: [string, Rgb, Rgb][] = [
    ['carbon on cloud (the page, the FAQ mark)', carbon, tone('cloud')],
    ['muted on cloud (the lead, the notes, the panels)', tone('muted'), tone('cloud')],
    [
      'muted on the hero glow at its centre (Volt over Cloud)',
      tone('muted'),
      over(tone('volt'), glowShare, tone('cloud')),
    ],
    ['carbon on the hero glow at its centre', carbon, over(tone('volt'), glowShare, tone('cloud'))],
    ['carbon on pure (the cards)', carbon, pure],
    ['muted on pure (card text, FAQ answers)', tone('muted'), pure],
    ['carbon on volt (the primary button, the beta card)', carbon, tone('volt')],
    ['pure on carbon (the dark button, the dark pill)', pure, carbon],
    ['pure on the Science card', pure, carbon],
    ['pure on the Science pill (Pure at 14 % over Carbon)', pure, over(pure, 0.14, carbon)],
    ['pure on the Science panel (Pure at 8 % over Carbon)', pure, over(pure, 0.08, carbon)],
    ['pure at 72 % on the Science card', over(pure, 0.72, carbon), carbon],
    [
      'pure at 72 % on the Science panel',
      over(pure, 0.72, over(pure, 0.08, carbon)),
      over(pure, 0.08, carbon),
    ],
  ];
  for (const [where, fg, bg] of pairs) {
    it(`${where} reaches 4.5:1`, () => {
      expect(contrast(fg, bg)).toBeGreaterThanOrEqual(4.5);
    });
  }

  it('uses the translucent Pure for text only at 72 % or more', () => {
    for (const { selector, decls } of RULES) {
      const mix = mixOf(decls.get('color'));
      if (mix) expect(mix.percent, selector).toBeGreaterThanOrEqual(72);
    }
  });

  it('never sets Volt, Recovery, Sleep or Strain as text: they are strokes, fills and dots', () => {
    const marks = new Set(['volt', 'recovery', 'sleep', 'strain']);
    for (const { selector, decls } of RULES) {
      for (const prop of ['color', 'fill', 'stroke', 'background']) {
        const name = tokenOf(decls.get(prop));
        if (name && marks.has(name)) expect(prop, `${selector} { ${prop} }`).not.toBe('color');
      }
    }
  });
});

describe('direction-landing.css: no motion, no inline style, the breakpoints', () => {
  it('has no motion: no transition, animation, keyframes, will-change or scroll-behavior, nothing hidden to start', () => {
    expect(CSS).not.toMatch(/\b(?:transition|animation|will-change|scroll-behavior)\b|@keyframes/);
    expect(CSS).not.toMatch(/\bopacity\s*:/);
    // The one transform is the hero screen's static centring on a phone.
    const transforms = RULES.filter((r) => r.decls.has('transform')).map(
      (r) => `${r.selector}: ${r.decls.get('transform')}`,
    );
    expect(transforms.sort()).toEqual(['.dl-phone-front: none', '.dl-phone-front: translateX(-50%)']);
  });

  it('keeps the focus outline: never removed, and the score row inset on a phone', () => {
    for (const { selector, decls } of RULES) {
      for (const prop of ['outline', 'outline-style', 'outline-width']) {
        const value = decls.get(prop);
        if (value !== undefined) expect(value, `${selector} { ${prop} }`).not.toMatch(/^(?:none|0)\b/);
      }
    }
    expect(
      RULES.find((r) => r.selector === '.direction .dl-scores-scroll:focus-visible')?.decls.get(
        'outline-offset',
      ),
    ).toBe('-3px');
  });

  it('has the breakpoints 640, 960 and 1180 and no other width query', () => {
    const queries = [...CSS.matchAll(/@media\s*([^{]+)\{/g)].map((m) => m[1]!.trim());
    expect([...new Set(queries)].sort()).toEqual([
      '(min-width: 1180px)',
      '(min-width: 640px)',
      '(min-width: 960px)',
    ]);
  });

  it('has a width class for every weight and value a bar draws', () => {
    const weights = [...en.home.scores.items.recovery.inputs.map(([, w]) => Number.parseInt(w, 10)), 61, 75];
    for (const w of weights) expect(CSS.includes(`.dl-w-${w} {`), `.dl-w-${w}`).toBe(true);
    // Bars are drawn at their width; their meaning is also in text (the figure next to them).
    expect(read('src/components/direction/Landing.tsx')).not.toMatch(/style=\{/);
  });
});

describe('the app pictures', () => {
  const root = (path: string) => join(ROOT, path);

  it('are the script’s: PICTURES has the same ids and widths as scripts/lib/direction-images.mjs', () => {
    expect(Object.keys(PICTURES).sort()).toEqual(IMAGES.map((i) => i.id).sort());
    for (const image of IMAGES) {
      expect([...PICTURES[image.id as keyof typeof PICTURES].widths], image.id).toEqual(image.widths);
    }
  });

  // The files are built, not committed: prebuild runs the script (the built suite below checks them in out/).
  it('are made by the build from committed sources, git-ignored, and not upscaled', () => {
    expect(JSON.parse(read('package.json')).scripts.prebuild).toContain(
      'node scripts/direction-images.mjs --if-missing',
    );
    expect(read('.gitignore')).toMatch(/^\/public\/direction\/$/m);
    for (const image of IMAGES) {
      expect(existsSync(root(`${SOURCE_DIR}/${image.source}`)), image.source).toBe(true);
      expect(Math.max(...image.widths)).toBeLessThanOrEqual(
        PICTURES[image.id as keyof typeof PICTURES].width,
      );
    }
  });

  it('have the corner radius of the files in the CSS border-radius', async () => {
    const css = (name: string) =>
      new RegExp(`--${name}:\\s*([^;]+);`).exec(read('src/styles/direction-landing.css'))![1]!.trim();
    const percent = (value: string) => [...value.matchAll(/([\d.]+)%/g)].map((m) => Number(m[1]));
    for (const [id, name] of [
      ['today', 'dl-phone-radius'],
      ['sleep', 'dl-phone-radius'],
      ['health', 'dl-phone-radius'],
      ['train-card', 'dl-train-radius'],
    ] as const) {
      const source = IMAGES.find((i) => i.id === id)!.source;
      const { width, height } = PICTURES[id];
      const r = await cornerRadius(root(`${SOURCE_DIR}/${source}`));
      const value = css(name);
      if (r === 0) {
        expect(value, `${id} has square corners`).toBe('0');
        continue;
      }
      const [x, y] = percent(value);
      // The border-radius is `x% / y%`, the measured radius as a share of the width and of the height.
      const wantX = (100 * r) / width;
      const wantY = (100 * r) / height;
      expect(
        Math.abs((x ?? 0) - wantX) < 0.3 && Math.abs((y ?? 0) - wantY) < 0.15,
        `${id}: measured ${r} px = ${wantX.toFixed(2)}% / ${wantY.toFixed(2)}%, the CSS has ${value}`,
      ).toBe(true);
    }
  });
});

describe('the copy', () => {
  const t = en;
  const mdx = matter(read('content/science/en.mdx')).data as { model: string };
  const scoring = readFileSync(resolve(ROOT, '../docs/SCORING.md'), 'utf8');
  const architecture = readFileSync(resolve(ROOT, '../docs/ARCHITECTURE.md'), 'utf8');
  const percent = (w: string) => Number.parseInt(w, 10) / 100;
  /** A document holds a phrase: a boolean, so a failure does not print the whole document. */
  const has = (text: string, needle: string | RegExp) =>
    typeof needle === 'string' ? text.includes(needle) : needle.test(text);

  it('shows the scoring model the platform has: the model of the science page is SCORING.md’s', () => {
    expect(scoring.match(/ModelVersion = "([^"]+)"/)![1]).toBe(mdx.model);
  });

  it('shows the Recovery weights SCORING.md and ARCHITECTURE.md state (45, 25, 25, 5 %)', () => {
    const w = t.home.scores.items.recovery.inputs.map(([, weight]) => percent(weight));
    expect(w).toEqual([0.45, 0.25, 0.25, 0.05]);
    // SCORING.md names the largest two (the `no_hrv` reason); ARCHITECTURE.md the four, in this order.
    expect(has(scoring, /HRV carries 0\.45 of recovery against\s+resting HR's 0\.25/), 'SCORING.md').toBe(
      true,
    );
    expect(
      has(
        architecture,
        /Weights: HRV 0\.45, resting HR 0\.25 \(lower is better\),\s+sleep performance 0\.25, respiratory rate 0\.05/,
      ),
      'ARCHITECTURE.md',
    ).toBe(true);
    // And the science page's table, whose model SCORING.md pins.
    const science = read('content/science/en.mdx');
    for (const [label, weight] of [
      ['Heart rate variability (ln)', 0.45],
      ['Resting heart rate', 0.25],
      ['Sleep performance', 0.25],
      ['Respiratory rate', 0.05],
    ] as const) {
      expect(has(science, `| ${label} | ${weight.toFixed(2)} |`), `science: ${label}`).toBe(true);
    }
  });

  it('shows the Readiness weights (60 / 40 %) of ARCHITECTURE.md and the science page', () => {
    const w = t.home.scores.items.readiness.inputs.map(([, weight]) => percent(weight));
    expect(w).toEqual([0.6, 0.4]);
    expect(has(architecture, 'round(0.6 · recovery + 0.4 · sleep performance)'), 'ARCHITECTURE.md').toBe(
      true,
    );
    expect(
      has(
        read('content/science/en.mdx'),
        '0.6 \\cdot \\text{Recovery} + 0.4 \\cdot \\text{Sleep performance}',
      ),
      'science',
    ).toBe(true);
  });

  it('links each score to its anchor on the science page', () => {
    const science = read('content/science/en.mdx');
    for (const id of ['readiness', 'recovery', 'sleep', 'strain'])
      expect(has(science, `<h2 id="${id}">`), id).toBe(true);
  });

  it('takes every sentence it shortens from the site’s own: nothing is new', () => {
    const l = t.landing;
    // How it works: the first sentence of the site's step texts, and the whole third.
    expect(t.home.how.steps[0]!.body.startsWith(l.howBodies[0]!.replace(/\.$/, ''))).toBe(true);
    expect(t.home.how.steps[1]!.body.startsWith(l.howBodies[1]!)).toBe(true);
    expect(t.home.how.steps[2]!.body).toBe(l.howBodies[2]);
    // Privacy: the clause of the site's intro.
    expect(t.home.redesign.privacyIntro).toContain(
      l.privacyExport.replace(/^You can /, '').replace(/\.$/, ''),
    );
    // The beta: /beta's own sentence before the launch, and its date.
    expect(t.beta.preLaunch.lead).toContain(l.betaLeadSoon);
    expect(t.beta.preLaunch.lead).toContain('January 2027');
    expect(l.betaOpens).toBe(`${t.beta.title} · opens January 2027`);
    // The five FAQ questions are the site's list's, in capitals for the name.
    for (const q of FAQ_QUESTIONS) expect(t.home.faq.items.map((i) => brand(i.q))).toContain(q);
    expect(FAQ_QUESTIONS).toHaveLength(5);
  });

  // CI builds one beta state only; this holds the other one too (the open state's strings say "ryft" today).
  it('writes the name in capitals in both beta states', async () => {
    const { betaCopy } = await import('../src/components/direction/Landing');
    for (const open of [false, true]) {
      for (const [key, value] of Object.entries(betaCopy(open))) {
        expect(value, `${open ? 'open' : 'soon'}.${key}`).not.toMatch(/\bryft\b/);
        expect(value.length, `${open ? 'open' : 'soon'}.${key}`).toBeGreaterThan(0);
      }
    }
    expect(betaCopy(true).lead).toContain('RYFT');
  });

  it('writes the name in capitals', () => {
    expect(brand('ryft turns the heart rate; ryft’s scores; support@ryftlab.de')).toBe(
      'RYFT turns the heart rate; RYFT’s scores; support@ryftlab.de',
    );
  });
});

// The built page (after `npm run build`; CI always builds first).
const OUT = join(ROOT, 'out');
const built = existsSync(join(OUT, 'preview.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

function* files(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* files(p);
    else yield p;
  }
}

describe.skipIf(!built)('the built /preview', () => {
  // The page without React's `<!-- -->` text separators.
  const page = () => readFileSync(join(OUT, 'preview.html'), 'utf8').replace(/<!--[\s\S]*?-->/g, '');
  const html = built ? [...files(OUT)].filter((f) => f.endsWith('.html')) : [];
  // Every page that is not the preview's own (`preview.html`, `preview/…`).
  const others = () => html.filter((f) => !/^preview[./]/.test(relative(OUT, f)));
  const text = () =>
    page()
      .replace(/<(script|style|svg)[\s\S]*?<\/\1>/g, '')
      .replace(/<[^>]+>/g, ' ');

  it('is noindex by meta tag, English, with the skip link, one h1 and a main', () => {
    const p = page();
    yes(p, /<meta name="robots" content="noindex/);
    yes(p, '<html lang="en" class="direction"');
    yes(p, '<title>RYFT — Your whole health.</title>');
    yes(p, /<a class="dx-skip" href="#main">Skip to content<\/a>/);
    yes(p, '<main id="main"');
    expect(p.match(/<h1[\s>]/g)).toHaveLength(1);
    const heading = /<h1\b[^>]*>([\s\S]*?)<\/h1>/.exec(p)?.[1] ?? '';
    expect(heading.match(/class="dl-word"/g)).toHaveLength(3);
    expect(heading.replace(/<[^>]+>/g, '')).toBe(en.home.redesign.titleLines.join(' '));
    no(heading, /aria-hidden/);
    // Sections are h2, cards h3: no heading level is skipped.
    expect(p.match(/<h2[\s>]/g)!.length).toBeGreaterThanOrEqual(7);
    expect(p.match(/<h3[\s>]/g)!.length).toBeGreaterThanOrEqual(12);
    no(p, /<h4[\s>]/);
  });

  it('carries no script, no inline style, no form and nothing from another origin', () => {
    const p = page();
    no(p, /<script\b/i);
    no(p, /<style\b|<form\b|<input\b|<iframe\b|<button\b/i);
    no(p, /\sstyle\s*=/i);
    for (const [, url] of p.matchAll(/\s(?:src|href|action|srcset)="(https?:\/\/[^"]+)"/gi)) {
      expect(url, 'external reference').toMatch(/^https:\/\/ryftlab\.de\//);
    }
    no(p, /property="og:|name="twitter:/);
    for (const [hint] of p.matchAll(/<link[^>]+(?:preconnect|dns-prefetch)[^>]*>/g)) {
      expect(hint, 'resource hint').toMatch(/href="\/"/);
    }
  });

  it('ships clipping fallbacks for engines without overflow: clip', () => {
    const clipped = new Set<string>();
    for (const [, href] of page().matchAll(/<link rel="stylesheet" href="(\/[^"]+\.css)"/g)) {
      const css = parse(readFileSync(join(OUT, href!), 'utf8'));
      css.walkAtRules('supports', (feature) => {
        if (!/^not\s*\(\s*overflow\s*:\s*clip\s*\)$/.test(feature.params)) return;
        feature.walkRules((rule) => {
          rule.walkDecls('overflow', ({ value }) => {
            if (value === 'hidden') for (const selector of rule.selectors) clipped.add(selector);
          });
        });
      });
    }
    expect([...clipped]).toEqual(
      expect.arrayContaining(['.dl-stage', '.dl-bar', '.dx-card.dl-beta', '.dl-beta-art']),
    );
  });

  it('is not in the sitemap or robots.txt, and no live page links to it', () => {
    no(readFileSync(join(OUT, 'sitemap.xml'), 'utf8'), /preview/);
    no(readFileSync(join(OUT, 'robots.txt'), 'utf8'), /preview|disallow/i);
    expect(others().length).toBeGreaterThan(10);
    for (const f of others()) {
      expect(
        holds(readFileSync(f, 'utf8'), /(?:href|src|action)="[^"]*\/preview(?:[/"?#])/),
        `${f} links to /preview`,
      ).toBe(false);
    }
  });

  it('links to public pages, the Science preview and its own sections', () => {
    const destinations = [
      '/',
      '/science',
      '/beta',
      '/support',
      '/faq',
      '/privacy',
      '/terms',
      '/licenses',
      '/impressum',
      '/preview',
      '/preview/science',
    ];
    for (const [, href] of page().matchAll(/<a[^>]+href="([^"]+)"/g)) {
      const path = href!.split('#')[0] || '/preview';
      if (href!.startsWith('#')) continue;
      expect(destinations, href).toContain(path);
    }
    // The drawn links: Join the beta and How to join to /beta, Explore the scores to #scores, Read the science.
    const p = page();
    yes(p, 'href="#scores"');
    yes(p, /<a class="dx-button dx-button-primary" href="\/preview\/science">Read the science/);
    expect(p.match(/href="\/beta"/g)!.length).toBeGreaterThanOrEqual(3);
    for (const id of ['readiness', 'recovery', 'sleep', 'strain']) yes(p, `href="/preview/science#${id}"`);
  });

  it('is served by the marketing CSP and no other: one CSP rule matches /preview', () => {
    const { hashes, adminHashes } = builtHashes(OUT);
    const config = firebaseJson({ hashes, adminHashes, config: adminConfig });
    const headerRules = config.hosting.headers as { regex: string; headers: { key: string }[] }[];
    const hasCsp = (r: (typeof headerRules)[number]) =>
      r.headers.some((h) => h.key === 'Content-Security-Policy');
    const matching = headerRules.filter((r) => hasCsp(r) && jsRegExp(r.regex).test('/preview'));
    expect(matching.map((r) => r.regex)).toEqual([`^/${allExcept('admin')}$`]);
    expect(headerRules.some((r) => /preview/.test(r.regex))).toBe(false);
  });

  it('has real alt text, width and height on every image', () => {
    const imgs = [...page().matchAll(/<img\b[^>]*>/g)].map((m) => m[0]);
    expect(imgs).toHaveLength(4);
    for (const img of imgs) {
      expect(img, img).toMatch(/\swidth="\d+"/);
      expect(img, img).toMatch(/\sheight="\d+"/);
      expect(/\salt="([^"]+)"/.exec(img)?.[1]?.length ?? 0, img).toBeGreaterThan(30);
    }
  });

  it('loads one image eagerly with high priority, Today in the hero, and every other lazily', () => {
    const imgs = [...page().matchAll(/<img\b[^>]*>/g)].map((m) => m[0]);
    const eager = imgs.filter((i) => /\sfetchpriority="high"/i.test(i));
    expect(eager).toHaveLength(1);
    yes(eager[0]!, '/direction/today-');
    yes(eager[0]!, /\sloading="eager"/);
    for (const img of imgs.filter((i) => i !== eager[0])) yes(img, /\sloading="lazy"/);
    // The hero's two screens, the Train card and the beta card's screen.
    expect(imgs.map((i) => /\/direction\/([a-z-]+)-\d+\./.exec(i)![1]).sort()).toEqual([
      'health',
      'sleep',
      'today',
      'train-card',
    ]);
  });

  it('names only files that are in out/: every source and image of every picture', () => {
    const urls = new Set<string>();
    for (const [, set] of page().matchAll(/\ssrcset="([^"]+)"/gi)) {
      for (const candidate of set!.split(',')) urls.add(candidate.trim().split(/\s+/)[0]!);
    }
    for (const [, src] of page().matchAll(/<img\b[^>]*\ssrc="([^"]+)"/g)) urls.add(src!);
    expect(urls.size).toBeGreaterThanOrEqual(16);
    for (const url of urls) {
      expect(url, url).toMatch(/^\/direction\/[a-z-]+-\d+\.(?:avif|webp)$/);
      expect(existsSync(join(OUT, url)), url).toBe(true);
    }
    // Every file of public/direction/ is in use.
    const used = [...urls].map((u) => u.replace('/direction/', ''));
    for (const image of IMAGES) {
      for (const w of image.widths)
        for (const ext of ['avif', 'webp']) expect(used).toContain(`${image.id}-${w}.${ext}`);
    }
  });

  it('has five details, the first one open, in the order of the drawn questions', () => {
    const p = page();
    const details = [...p.matchAll(/<details\b([^>]*)>\s*<summary[^>]*>\s*<span>([^<]+)<\/span>/g)].filter(
      (m) => !/dx-toc-row/.test(m[1]!),
    );
    expect(details.map((m) => m[2]!.replace(/&#x27;|&#39;/g, "'"))).toEqual(FAQ_QUESTIONS);
    expect(details[0]![1]).toMatch(/\bopen=""/);
    for (const d of details.slice(1)) expect(d[1]).not.toMatch(/\bopen\b/);
    expect(p.match(/<details\b/g)).toHaveLength(5);
  });

  it('shows four scores, each with its sample value, range, inputs and the weights in text', () => {
    const p = page();
    yes(p, 'role="region" aria-label="The four scores" tabindex="0"');
    for (const n of ['Readiness', 'Recovery', 'Sleep', 'Strain']) yes(p, `>${n}</h3>`);
    for (const v of ['78', '82', '91', '12.4']) yes(p, `<span class="dl-score-number">${v}</span>`);
    for (const w of ['60 %', '40 %', '45 %', '25 %', '5 %']) yes(p, `<dd>${w}</dd>`);
    // The Science card's four weights, as bars and as text.
    expect(p.match(/dl-bar-volt dl-w-(?:45|25|5)"/g)).toHaveLength(4);
    yes(p, 'Illustrative data. RYFT is a wellness app, not a medical device.');
    yes(p, 'Illustrative app views with sample data.');
  });

  it('draws every ring and bar as decoration and gives every svg a role of its own or none', () => {
    const p = page();
    // Decorative, except the wordmark, which is named.
    const named = /aria-hidden="true"|role="img" aria-label="RYFT"/;
    for (const svg of p.match(/<svg\b[^>]*>/g)!) yes(svg, named);
    for (const bar of p.match(/<div class="dl-bar(?: dl-bar-dark)?"[^>]*>/g)!) yes(bar, /aria-hidden="true"/);
  });

  it('writes the name in capitals and follows /beta in both enrollment states', () => {
    no(text(), /\bryft\b/);
    yes(text(), 'RYFT');
    const p = page();
    if (BETA_OPEN) {
      yes(p, 'Public beta');
      no(p, 'opens January 2027');
      yes(p, 'How to join');
    } else {
      yes(p, 'Public beta · opens January 2027');
      yes(p, 'It will be free, places will be limited, and the app will change often.');
      yes(p, 'Beta details');
      no(p, 'Places are limited.');
    }
  });

  it('leaves out the lines the site does not say today, and keeps the site’s own in their place', () => {
    const p = page();
    for (const left of [
      '>Trends</h3>',
      'Export or delete',
      '>No tracking</h3>',
      'Services run in Belgium, the database in Frankfurt',
      'Nothing syncs before you agree',
      'Four scores every morning, and what went into each one',
      'Places are limited.',
      'Your sleep need',
      'Heart-rate reserve (by the minute)',
    ]) {
      no(p, left);
    }
    for (const kept of [
      '>Insights</h3>',
      'Export and delete',
      'No ads, analytics only if you agree',
      'Hosted in the EU',
      'Time asleep',
      'Heart-rate reserve, minute by minute',
      'Logged strength sessions',
    ]) {
      yes(p, kept);
    }
  });
});
