import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
import adminConfig from '../config/admin.json';
import { builtHashes } from '../scripts/lib/csp.mjs';
import { allExcept, firebaseJson, jsRegExp } from '../scripts/lib/hosting.mjs';
import icons from '../src/components/direction/icons.json';
import { WORDMARK_PATHS } from '../src/components/direction/wordmark-paths';
import tokens from '../src/styles/tokens.json';
import { directionDiscoveryTests } from './helpers/direction-discovery';

// CI explicitly runs this suite again after the static export.
describe('Direction discovery', directionDiscoveryTests);

// The Direction shell and parts (web D33 step 3, D36): /parts, the CSS file that styles them, and the
// icons and wordmark they carry. What the page level promises that D35's token tests could not: the colours
// the CSS uses, the text pairs and their contrast, the glass fallback, the focus outline, no motion.
const ROOT = resolve(import.meta.dirname, '..');
const read = (path: string) => readFileSync(join(ROOT, path), 'utf8');
const PACKAGE = 'docs/work/2026-12-15-direction-web';

/** The CSS without comments. */
const strip = (css: string) => css.replace(/\/\*[\s\S]*?\*\//g, '');
const CSS = strip(read('src/styles/direction.css'));

type Rule = { selector: string; decls: Map<string, string> };

/** Every declaration block of the CSS, at-rules flattened: a media or supports block yields its own rules. */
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

/** The body of the block that opens at the end of the first match of `header`, by brace matching. */
function blockAfter(css: string, header: RegExp): string {
  const match = header.exec(css)!;
  const start = match.index + match[0].length;
  let depth = 0;
  for (let i = start; i < css.length; i++) {
    if (css[i] === '{') depth++;
    if (css[i] === '}' && depth-- === 0) return css.slice(start, i);
  }
  throw new Error('unbalanced braces');
}

// The colour maths (the same as tests/direction.test.ts).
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

/** A Direction colour by token name; `volt-50` is the tint, laid over Pure (the card it sits on). */
function token(name: string): Rgb {
  if (name !== 'volt-50') return rgbOf(colors[name]!);
  const tint = /rgb\((\d+) (\d+) (\d+) \/ 0\.5\)/.exec(tokens.direction.tints['volt-50'])!;
  return over([Number(tint[1]), Number(tint[2]), Number(tint[3])], 0.5, rgbOf(colors.pure!));
}

/** The token a `var(--direction-<name>)` value names. */
function tokenOf(value: string | undefined) {
  return /^var\(--direction-([a-z0-9-]+)\)$/.exec(value ?? '')?.[1];
}

describe('the icons and the wordmark', () => {
  it('are the package’s files (web D36: copied into src, checked against the package)', () => {
    expect(read('src/components/direction/icons.json')).toBe(read(`${PACKAGE}/icons.json`));
    const svg = read(`${PACKAGE}/wordmark.svg`);
    const paths = [...svg.matchAll(/<path d="([^"]+)"/g)].map((m) => m[1]);
    expect(paths.length).toBeGreaterThan(0);
    expect([...WORDMARK_PATHS]).toEqual(paths);
    expect(svg).toContain('viewBox="0 0 88 21"');
  });

  it('are 61 icons of a 20 × 20 box, stroke 1.6, round, drawn with path, circle and rect only', () => {
    expect(Object.keys(icons.icons)).toHaveLength(61);
    expect(icons.viewBox).toBe('0 0 20 20');
    expect(icons.stroke_width).toBe(1.6);
    expect(icons.stroke_linecap).toBe('round');
    expect(icons.stroke_linejoin).toBe('round');
    expect(icons.fill).toBe('none');
    const allowed = ['path', 'circle', 'rect'];
    for (const [name, markup] of Object.entries(icons.icons)) {
      const tags = [...markup.matchAll(/<(\/?\w+)/g)].map((m) => m[1]!);
      expect(tags.length, name).toBeGreaterThan(0);
      for (const tag of tags) expect(allowed, `${name}: <${tag}>`).toContain(tag);
      expect(markup, name).not.toMatch(/\b(?:on\w+|href|style|fill|stroke)\s*=|<script|javascript:/i);
    }
  });

  it('take their colour from the text: no fixed ink in the sources', () => {
    expect(read('src/components/direction/wordmark-paths.ts')).not.toMatch(/#[0-9a-f]{3,8}\b|fill=/i);
    expect(read('src/components/direction/Wordmark.tsx')).toContain('fill="currentColor"');
    expect(read('src/components/direction/Icon.tsx')).toContain('stroke="currentColor"');
  });
});

// CSS's named colours: none may be typed in a value.
const NAMED_COLOURS = `aliceblue antiquewhite aqua aquamarine azure beige bisque black blanchedalmond blue blueviolet brown
  burlywood cadetblue chartreuse chocolate coral cornflowerblue cornsilk crimson cyan darkblue darkcyan
  darkgoldenrod darkgray darkgreen darkgrey darkkhaki darkmagenta darkolivegreen darkorange darkorchid
  darkred darksalmon darkseagreen darkslateblue darkslategray darkslategrey darkturquoise darkviolet
  deeppink deepskyblue dimgray dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro
  ghostwhite gold goldenrod gray green greenyellow grey honeydew hotpink indianred indigo ivory khaki
  lavender lavenderblush lawngreen lemonchiffon lightblue lightcoral lightcyan lightgoldenrodyellow
  lightgray lightgreen lightgrey lightpink lightsalmon lightseagreen lightskyblue lightslategray
  lightslategrey lightsteelblue lightyellow lime limegreen linen magenta maroon mediumaquamarine
  mediumblue mediumorchid mediumpurple mediumseagreen mediumslateblue mediumspringgreen mediumturquoise
  mediumvioletred midnightblue mintcream mistyrose moccasin navajowhite navy oldlace olive olivedrab
  orange orangered orchid palegoldenrod palegreen paleturquoise palevioletred papayawhip peachpuff peru
  pink plum powderblue purple rebeccapurple red rosybrown royalblue saddlebrown salmon sandybrown
  seagreen seashell sienna silver skyblue slateblue slategray slategrey snow springgreen steelblue tan
  teal thistle tomato turquoise violet wheat white whitesmoke yellow yellowgreen`;
const NAMED = new Set(NAMED_COLOURS.split(/\s+/));

describe('direction.css: colours', () => {
  const tokensCss = read('src/styles/tokens.css');
  const typeCss = read('src/styles/direction-type.css');

  it('are var(--direction-*) only: no hex, rgb, hsl, colour function or named colour', () => {
    expect(CSS).not.toMatch(/#[0-9a-f]{3,8}\b/i);
    expect(CSS).not.toMatch(/\b(?:rgba?|hsla?|hwb|lab|lch|oklab|oklch|color|color-mix|light-dark)\(/i);
    const named: string[] = [];
    for (const { selector, decls } of RULES) {
      for (const [prop, value] of decls) {
        if (prop.startsWith('--')) continue;
        const words = value.replace(/var\([^)]*\)/g, '').match(/[a-z]+/gi) ?? [];
        if (words.some((word) => NAMED.has(word.toLowerCase()))) named.push(`${selector} { ${prop} }`);
      }
    }
    expect(named).toEqual([]);
  });

  it('use only tokens that exist, and only Direction colours in colour properties', () => {
    for (const [, name] of CSS.matchAll(/var\(--(direction-[a-z0-9-]+)\)/g)) {
      expect(tokensCss + typeCss, name).toContain(`--${name}:`);
    }
    // Properties that can carry a colour (not border-radius, -width, -style and the like).
    const colourProps =
      /^(?:color|background(?:-color)?|border(?:-(?:top|right|bottom|left|block|inline)(?:-(?:start|end))?)?(?:-color)?|outline(?:-color)?|fill|stroke)$/;
    for (const { selector, decls } of RULES) {
      for (const [prop, value] of decls) {
        if (!colourProps.test(prop) && prop !== 'box-shadow') continue;
        for (const [, name] of value.matchAll(/var\(--([a-z0-9-]+)\)/g)) {
          expect(name, `${selector} { ${prop} }`).toMatch(/^direction-(?!type-)/);
        }
      }
    }
  });

  it('set type only from the Direction type file', () => {
    const typeProps = /^(?:font-size|font-weight|line-height|letter-spacing|font-family)$/;
    const typeValue = /^(?:inherit|var\(--(?:direction-type|dx)-[a-z0-9-]+\))$/;
    const alias = /^--dx-.*-(?:size|line)$/;
    for (const { selector, decls } of RULES) {
      for (const [prop, value] of decls) {
        if (typeProps.test(prop)) expect(value, `${selector} { ${prop} }`).toMatch(typeValue);
        // The responsive aliases only name Direction type values.
        if (alias.test(prop)) expect(value, `${selector} { ${prop} }`).toMatch(/^var\(--direction-type-/);
      }
    }
  });
});

describe('direction.css: text and contrast', () => {
  const textOk = ['carbon', 'muted', 'pure'];

  it('sets text only in Carbon, Muted, or Pure on Carbon: never Volt, Recovery, Sleep or Strain', () => {
    for (const { selector, decls } of RULES) {
      const value = decls.get('color');
      if (value === undefined || value === 'inherit') continue;
      const name = tokenOf(value);
      expect(textOk, `${selector} { color: ${value} }`).toContain(name);
      if (name !== 'pure') continue;
      // Pure text needs a Carbon ground: some rule of the same class gives it one.
      const classes = [...selector.matchAll(/\.(dx-[\w-]+)/g)].map((m) => m[1]!);
      const onCarbon = (r: Rule) => tokenOf(r.decls.get('background')) === 'carbon';
      const sameClass = (r: Rule) => classes.some((c) => new RegExp(`\\.${c}(?![\\w-])`).test(r.selector));
      const ground = RULES.some((r) => onCarbon(r) && sameClass(r));
      expect(ground, `${selector}: Pure text without a Carbon ground`).toBe(true);
    }
  });

  it('keeps every pair a rule sets itself at 4.5:1 or better', () => {
    let pairs = 0;
    for (const { selector, decls } of RULES) {
      const fg = tokenOf(decls.get('color'));
      const bg = tokenOf(decls.get('background'));
      if (!fg || !bg) continue;
      pairs++;
      expect(contrast(token(fg), token(bg)), `${selector}: ${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5);
    }
    expect(pairs).toBeGreaterThan(2);
  });

  // The pairs the markup makes by inheritance: text on the page, on a card, on a Volt card, in the glass bar.
  // Each is a ground the parts use (src/components/direction), listed so a new one is a decision.
  const pairs = [
    ['carbon', 'cloud', 'body text and headings on the page'],
    ['muted', 'cloud', 'the lead, the tagline, the footer'],
    ['carbon', 'pure', 'text and links on a card, nav links, pills'],
    ['muted', 'pure', 'card text, table heads, "On this page"'],
    ['carbon', 'volt', 'the Volt card, the primary button'],
    ['pure', 'carbon', 'the dark button, the skip link'],
    ['carbon', 'volt-50', 'an icon on its tile (non-text, 3:1 would do)'],
  ];
  for (const [text, ground, where] of pairs) {
    it(`${text} on ${ground} reaches 4.5:1 (${where})`, () => {
      expect(contrast(token(text!), token(ground!))).toBeGreaterThanOrEqual(4.5);
    });
  }

  it('keeps Carbon text readable on the glass bar over the darkest thing that can scroll under it', () => {
    // The glass is Pure at 70 % on a blur of the page; the page's darkest ground is Carbon.
    const worst = over(token('pure'), 0.7, token('carbon'));
    expect(contrast(token('carbon'), worst)).toBeGreaterThanOrEqual(4.5);
    // The same bar, in the fallback, is Pure itself.
    expect(contrast(token('carbon'), token('pure'))).toBeGreaterThanOrEqual(4.5);
  });
});

describe('the sticky landing bar', () => {
  const rule = (selector: string) => RULES.find((r) => r.selector === selector)?.decls;

  it('keeps the photo full bleed and reserves clearance for anchors and keyboard focus', () => {
    expect(rule('.dl-page > .dl-main')?.get('width')).toBe('100%');
    expect(rule('.dx-nav-wrap')?.get('position')).toBe('sticky');
    expect(rule('.dl-page > .dx-nav-wrap')?.get('top')).toBe('var(--dl-nav-top)');
    expect(rule('.direction:has(.dl-page)')?.get('scroll-padding-top')).toBe(
      'calc(var(--dl-nav-height) + 16px)',
    );
    expect(rule('.dx-nav-links')?.get('display')).toBe('flex');
    expect(rule('.dl-page .dx-nav a:focus-visible')?.get('outline-color')).toBe('var(--direction-pure)');
  });

  it('keeps white controls readable on the solid fallback and on glass over white', () => {
    const nav = rule('.dl-page .dx-nav')!;
    const tint = rule('.dl-page .dx-nav::before')!;
    expect(tokenOf(nav.get('background'))).toBe('carbon');
    expect(tokenOf(nav.get('color'))).toBe('pure');
    expect(tokenOf(tint.get('background'))).toBe('carbon');
    const ink = token('pure');
    expect(contrast(ink, over(token('carbon'), Number(tint.get('opacity')), ink))).toBeGreaterThanOrEqual(
      4.5,
    );
  });
});

describe('direction.css: the glass bar, focus, motion', () => {
  // The condition is "backdrop-filter or -webkit-backdrop-filter", and the block opens right after it.
  const GUARD = /@supports\s*\(\s*\(\s*backdrop-filter:[^{]*\bor\b[^{]*-webkit-backdrop-filter:[^{]*\{/;

  it('falls back to a solid Pure bar and keeps backdrop-filter inside its @supports guard', () => {
    const nav = RULES.find((r) => r.selector === '.dx-nav')!;
    expect(tokenOf(nav.decls.get('background'))).toBe('pure');
    expect(CSS).toMatch(GUARD);
    const inside = blockAfter(CSS, GUARD);
    expect(inside).toMatch(/-webkit-backdrop-filter:/);
    expect(inside).toMatch(/(?<!-webkit-)backdrop-filter:/);
    expect(CSS.replace(inside, '').replace(GUARD, '')).not.toMatch(/backdrop-filter\s*:/);
    // The tint is a token on its own layer, and its opacity is the only thing that makes it glass.
    const tint = RULES.find((r) => r.selector === '.dx-nav::before')!;
    expect(tokenOf(tint.decls.get('background'))).toBe('pure');
    expect(tint.decls.get('opacity')).toBe('0.7');
  });

  it('draws a visible :focus-visible outline on links, buttons and summaries, and never removes it', () => {
    const shared = '.direction :is(a, button, summary, [tabindex]):focus-visible';
    const focus = RULES.find((r) => r.selector === shared);
    expect(focus, 'the shared focus rule').toBeDefined();
    const outline = /^(\d+)px solid (var\(--direction-carbon\))$/.exec(focus!.decls.get('outline') ?? '');
    expect(outline, 'a solid Carbon outline').not.toBeNull();
    expect(Number(outline![1])).toBeGreaterThanOrEqual(2);
    for (const { selector, decls } of RULES) {
      for (const prop of ['outline', 'outline-style', 'outline-width']) {
        const value = decls.get(prop);
        if (value !== undefined) expect(value, `${selector} { ${prop} }`).not.toMatch(/^(?:none|0)\b/);
      }
    }
    // The skip link sits on Carbon, so its outline is Pure.
    const skip = RULES.find((r) => r.selector === '.direction .dx-skip:focus-visible')!;
    expect(skip.decls.get('outline')).toContain('var(--direction-pure)');
  });

  it('only fades the open menu when motion is enabled', () => {
    const guard = /@media \(prefers-reduced-motion: no-preference\)\s*\{/;
    const fade = blockAfter(CSS, guard);
    expect(fade).toContain('.dx-nav-panel:is(:popover-open, :target)');
    expect(fade).toContain('transition: opacity');
    expect(CSS.replace(fade, '')).not.toContain('transition:');
    expect(CSS).not.toMatch(/\b(?:animation|will-change|scroll-behavior)\b|@keyframes/);
    // The transforms are static states: the skip link off screen and in view, the open row's chevron.
    const transforms = RULES.filter((r) => r.decls.has('transform')).map((r) => r.selector);
    expect(transforms.sort()).toEqual([
      '.direction .dx-skip:focus-visible',
      '.dx-skip',
      '.dx-toc-row[open] summary .dx-chevron',
    ]);
  });

  it('switches all navigation at 960px independently of the 760px hero', () => {
    const queries = [...CSS.matchAll(/@media\s*([^{]+)\{/g)].map((m) => m[1]!.trim());
    expect(new Set(queries)).toEqual(
      new Set([
        '(min-width: 960px)',
        '(width < 960px)',
        '(960px <= width < 1200px)',
        '(prefers-reduced-motion: no-preference)',
      ]),
    );
    const wide = RULES.find(
      (r) => r.selector.split(', ').includes('.dx-nav') && r.decls.has('grid-template-columns'),
    );
    expect(wide?.decls.get('display')).toBe('grid');
    for (const rule of RULES.filter((r) => r.selector === '.dx-nav-links')) {
      expect(rule.decls.get('position')).not.toBe('absolute');
    }
  });
});

// The built page (after `npm run build`; CI always builds first).
const OUT = join(ROOT, 'out');
const built = existsSync(join(OUT, 'parts.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

function* files(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* files(p);
    else yield p;
  }
}

describe.skipIf(!built)('the built /parts', () => {
  const page = () => readFileSync(join(OUT, 'parts.html'), 'utf8');
  const html = built ? [...files(OUT)].filter((f) => f.endsWith('.html')) : [];
  // Every page that is not the parts page itself.
  const others = () => html.filter((f) => relative(OUT, f) !== 'parts.html');

  it('is noindex by meta tag, English, with the skip link, one h1 and the wordmark named RYFT', () => {
    const p = page();
    expect(p).toMatch(/<meta name="robots" content="noindex/);
    expect(p).toContain('<html lang="en" class="direction"');
    expect(p).toContain('<title>Direction parts · RYFT</title>');
    expect(p).toMatch(/<a class="dx-skip" href="#main">Skip to content<\/a>/);
    expect(p).toContain('<main id="main"');
    expect(p.match(/<h1[\s>]/g)).toHaveLength(1);
    expect(p).toContain('role="img" aria-label="RYFT"');
    expect(p.match(/<svg[^>]*aria-hidden="true"/g)!.length).toBeGreaterThan(61);
  });

  it('carries no script, no inline style, no form and nothing from another origin', () => {
    const p = page();
    expect(p).not.toMatch(/<script\b/i);
    expect(p).not.toMatch(/<style\b|<form\b|<input\b|<iframe\b/i);
    expect(p.replace(/<svg[\s\S]*?<\/svg>/g, '')).not.toMatch(/\sstyle="/);
    for (const [, url] of p.matchAll(/\s(?:src|href|action|srcset)="(https?:\/\/[^"]+)"/g)) {
      expect(url, 'external reference').toMatch(/^https:\/\/ryftlab\.de\//);
    }
    // A dev page, not shared: it drops the site's Open Graph and Twitter tags.
    expect(p).not.toMatch(/property="og:|name="twitter:/);
    // Next adds `<link rel="preconnect" href="/">` (its own origin) to every page; no hint names another one.
    for (const [hint] of p.matchAll(/<link[^>]+(?:preconnect|dns-prefetch)[^>]*>/g)) {
      expect(hint, 'resource hint').toMatch(/href="\/"/);
    }
  });

  it('shows the parts: the three radii, the Volt card, the table, the 61 icons with their names', () => {
    const p = page();
    expect(p).toContain('dx-card dx-card-md');
    expect(p).toContain('dx-card dx-card-sm');
    expect(p).toContain('dx-card-volt');
    expect(p).toMatch(/<table class="dx-table"[\s\S]*<th scope="col"[\s\S]*<th scope="row"/);
    expect(p).toContain('<details class="dx-toc-row"');
    for (const name of Object.keys(icons.icons)) {
      expect(p, name).toContain(`<span class="dx-icon-name">${name}</span>`);
    }
  });

  it('is not in the sitemap or robots.txt, and no other page links to it', () => {
    expect(readFileSync(join(OUT, 'sitemap.xml'), 'utf8')).not.toMatch(/\/parts/);
    expect(readFileSync(join(OUT, 'robots.txt'), 'utf8')).not.toMatch(/parts|disallow/i);
    expect(others().length).toBeGreaterThan(10);
    for (const f of others()) {
      expect(readFileSync(f, 'utf8'), f).not.toMatch(/(?:href|src|action)="[^"]*\/parts(?:[/"?#])/);
    }
  });

  it('links to the site’s pages and its own sections', () => {
    const destinations = [
      '/',
      '/science',
      '/about',
      '/beta',
      '/support',
      '/faq',
      '/privacy',
      '/terms',
      '/licenses',
    ];
    destinations.push('/impressum');
    for (const [, href] of page().matchAll(/<a[^>]+href="([^"]+)"/g)) {
      const path = href!.split('#')[0] || '/parts';
      if (href!.startsWith('#') || path === '/parts') continue;
      expect(destinations, href).toContain(path);
    }
  });

  it('is served by the marketing CSP and no other: one CSP rule matches /parts', () => {
    const { hashes, adminHashes } = builtHashes(OUT);
    const config = firebaseJson({ hashes, adminHashes, config: adminConfig });
    const headerRules = config.hosting.headers as { regex: string; headers: { key: string }[] }[];
    const hasCsp = (r: (typeof headerRules)[number]) =>
      r.headers.some((h) => h.key === 'Content-Security-Policy');
    const matching = headerRules.filter((r) => hasCsp(r) && jsRegExp(r.regex).test('/parts'));
    expect(matching.map((r) => r.regex)).toEqual([`^/${allExcept('admin')}$`]);
    // The meta tag carries noindex: no CSP rule for the page, so the one-CSP-per-path proof is untouched.
    expect(headerRules.some((r) => hasCsp(r) && /parts/.test(r.regex))).toBe(false);
  });
});

describe.skipIf(!built)('the built FAQ, open, sticker and 404 pages', () => {
  const page = (path: string) => readFileSync(join(OUT, `${path}.html`), 'utf8');

  it('carries the FAQ text and its destinations, including consent withdrawal', async () => {
    const { DomUtils, parseDocument } = await import('htmlparser2');
    const { brand } = await import('../src/components/direction/copy');
    const { default: en } = await import('../messages/en.json');
    const normalize = (text: string) => text.replace(/\s+/g, ' ').trim();
    const textOf = (node: Parameters<typeof DomUtils.textContent>[0]) =>
      normalize(DomUtils.textContent(node));
    const faq = (path: string) => {
      const doc = parseDocument(page(path));
      return DomUtils.getElementsByTagName('details', doc.children).flatMap(({ children }) => {
        const [answer] = DomUtils.getElementsByTagName('p', children);
        if (!answer) return []; // The mobile contents disclosure is not a FAQ item.
        const [question] = DomUtils.getElementsByTagName('summary', children);
        const [link] = DomUtils.getElementsByTagName('a', children);
        return [
          {
            question: textOf(question),
            answer: textOf(answer),
            link: link ? { label: textOf(link), href: link.attribs.href } : undefined,
          },
        ];
      });
    };
    const shown = faq('faq');
    expect(shown).toHaveLength(en.home.faq.items.length);
    expect(shown).toEqual(
      expect.arrayContaining(
        en.home.faq.items.map(({ q, a, link }) => ({
          question: brand(q),
          answer: brand(a),
          link: link && { href: link.href, label: brand(link.label) },
        })),
      ),
    );
    const withdrawal = en.home.faq.items.find(({ q }) => q === 'What happens if I withdraw my consent?')!;
    expect(shown.find(({ question }) => question === brand(withdrawal.q))?.answer).toBe(brand(withdrawal.a));
  });

  it('excludes the FAQ redirect from the sitemap and keeps open, sticker and the 404 page out of search, no scripts', () => {
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    expect(page('faq')).not.toMatch(/<meta name="robots" content="noindex/);
    expect(sitemap).not.toContain('<loc>https://ryftlab.de/faq</loc>');
    for (const path of ['open', 'sticker', '404']) {
      expect(page(path)).toMatch(/<meta name="robots" content="noindex/);
      expect(page(path)).not.toMatch(/<script\b/i);
      expect(sitemap).not.toContain(`/${path}<`);
    }
  });

  it.each(['open', 'sticker'])('sets no-referrer on /%s', (path) => {
    expect(page(path)).toContain('<meta name="referrer" content="no-referrer"');
  });
});

it('uses a self-hosted alpine illustration on public documents and fallback cards', () => {
  expect(CSS).toContain('/art/ryft-alpine.svg');
  expect(read('public/art/ryft-alpine.svg')).not.toMatch(/<script|<foreignObject|href=|url\(https?:/i);
});
