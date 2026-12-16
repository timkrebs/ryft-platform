import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import de from '../messages/de.json';
import en from '../messages/en.json';
import { isBetaOpen } from '../src/lib/site';

// The beta pages say nothing about joining until the launch (web D27, #312 r1): the launch content
// shows only with NEXT_PUBLIC_BETA_OPEN=1 AND NEXT_PUBLIC_TESTFLIGHT_URL. tests/output.test.ts
// checks the same on the export the build made with the environment it ran in.

const URL = 'https://testflight.apple.com/join/EXAMPLE';

describe('isBetaOpen', () => {
  it('is true only when the switch is exactly "1" and a TestFlight link is set', () => {
    expect(isBetaOpen(undefined, undefined)).toBe(false);
    expect(isBetaOpen(undefined, URL)).toBe(false);
    expect(isBetaOpen('1', undefined)).toBe(false);
    expect(isBetaOpen('1', URL)).toBe(true);
  });

  it('takes nothing but "1" as the switch, and an empty link as no link', () => {
    for (const open of ['', ' 1', '1 ', '0', 'true', 'on', 'yes', '11', null, undefined]) {
      expect(isBetaOpen(open, URL), JSON.stringify(open)).toBe(false);
    }
    for (const link of ['', null, undefined]) expect(isBetaOpen('1', link), JSON.stringify(link)).toBe(false);
  });
});

type Env = { testflight?: string; open?: string };

/** The beta page and its metadata as a build with this environment makes them. */
async function build(locale: 'en' | 'de', env: Env) {
  vi.resetModules();
  vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', env.testflight);
  vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', env.open);
  const { BetaPage, betaMetadata } = await import('../src/views/Beta');
  const html = renderToStaticMarkup(BetaPage({ locale }));
  return { html, description: betaMetadata(locale).description };
}

/** The page without its sources section, which names third-party trackers (and Google Health). */
const withoutSources = (html: string) => html.replace(/<section id="sources"[\s\S]*?<\/section>/, '');
const section = (html: string, id: string) =>
  new RegExp(`<section id="${id}"[\\s\\S]*?</section>`).exec(html)?.[0] ?? '';

afterEach(() => vi.unstubAllEnvs());

const COMBINATIONS: [string, Env, boolean][] = [
  ['nothing set', {}, false],
  ['the link only', { testflight: URL }, false],
  ['the switch only', { open: '1' }, false],
  ['the switch set to something but "1"', { testflight: URL, open: 'true' }, false],
  ['the switch and the link', { testflight: URL, open: '1' }, true],
];

describe.each([
  ['en', en.beta, '1 January 2027', 'Open in TestFlight', 'Apple or Google'],
  ['de', de.beta, '1. Januar 2027', 'In TestFlight öffnen', 'Apple oder Google'],
] as const)('the %s beta page', (locale, t, date, button, signIn) => {
  it.each(COMBINATIONS)('with %s', async (_name, env, open) => {
    const { html, description } = await build(locale, env);
    const page = withoutSources(html);
    const join = section(html, 'join');
    expect(join).not.toBe('');
    if (open) {
      expect(join).toContain(signIn);
      expect(join).toContain(button);
      expect(join).toContain(URL);
      expect(join).toContain(t.join.consent);
      expect(join).toContain(t.join.allow);
      expect(join).toContain('<ol');
      expect(html).toContain(t.lead);
      expect(page).not.toContain(date);
      expect(description).toBe(t.description);
    } else {
      // Pre-launch: the opening date and nothing to follow.
      expect(html).toContain(date);
      expect(join).toContain(t.join.opens);
      expect(join).toContain(t.preLaunch.joinBody);
      for (const gone of [t.join.install, t.join.signIn, t.join.allow, t.join.consent, button]) {
        expect(html).not.toContain(gone);
      }
      expect(join).not.toContain('<ol');
      expect(html).not.toContain('testflight.apple.com');
      // No sign-in offer anywhere; the sources table names Google Health as a data source only.
      expect(page).not.toContain('Google');
      expect(html).toContain(t.preLaunch.lead);
      expect(html).not.toContain(t.lead);
      expect(description).toBe(t.preLaunch.description);
      expect(description).toContain(date);
      expect(description).not.toContain('Google');
    }
  });
});

// The app-link fallback (/open) follows the same predicate: its TestFlight button needs the switch
// AND the link (web D27, #312 r1), and "About RYFT" is the primary button without it.
describe('the /open page', () => {
  const OPEN_COMBINATIONS: [string, Env, boolean][] = [
    ['nothing set', {}, false],
    ['the link only', { testflight: URL }, false],
    ['the switch only', { open: '1' }, false],
    ['the switch and the link', { testflight: URL, open: '1' }, true],
  ];

  it.each(OPEN_COMBINATIONS)('with %s', async (_name, env, open) => {
    vi.resetModules();
    vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', env.testflight);
    vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', env.open);
    const { OpenPage } = await import('../src/views/Open');
    const html = renderToStaticMarkup(OpenPage());
    const about = /<a href="\/" class="([^"]*)"/.exec(html)?.[1] ?? '';
    expect(about).toContain('button');
    if (open) {
      expect(html).toContain(`href="${URL}"`);
      expect(html).toContain(en.open.testflight);
      expect(about).toContain('button-secondary');
    } else {
      expect(html).not.toContain('testflight.apple.com');
      expect(html).not.toContain(en.open.testflight);
      expect(about).toContain('button-primary');
    }
    expect(html).toContain(en.open.about);
  });
});

describe('the pre-launch strings', () => {
  it('invite nobody to join', () => {
    for (const t of [en.beta.preLaunch, de.beta.preLaunch]) {
      for (const text of [t.description, t.lead, t.joinTitle, t.joinBody]) {
        expect(text).not.toMatch(/Google|TestFlight|sign in|anmeld/i);
      }
    }
  });
});

it.each(COMBINATIONS)('labels the hero action for %s', async (_name, env, open) => {
  vi.resetModules();
  vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', env.testflight);
  vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', env.open);
  const { Opening } = await import('../src/views/atlas/Opening');
  const html = renderToStaticMarkup(Opening());
  expect(html).toContain('href="/beta">' + (open ? 'Join the beta' : 'Beta details'));
});

it('offers only the home link on a sticker even during open enrollment', async () => {
  vi.resetModules();
  vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', URL);
  vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', '1');
  const { StickerPage } = await import('../src/views/Sticker');
  expect(renderToStaticMarkup(StickerPage()).match(/href="[^"]*"/g)).toEqual(['href="/"']);
});
