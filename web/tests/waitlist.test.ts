import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';

const url = 'https://testflight.apple.com/join/Example';

afterEach(() => {
  vi.unstubAllEnvs();
  vi.resetModules();
});

async function preview(flag?: string, beta?: string, testflight?: string) {
  vi.stubEnv('NEXT_PUBLIC_WAITLIST_OPEN', flag);
  vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', beta);
  vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', testflight);
  vi.resetModules();
  return import('@/lib/site');
}

it.each([undefined, '', '0', 'true', ' 1', '1 '])('fails closed with %s', async (flag) => {
  expect((await preview(flag)).WAITLIST_OPEN).toBe(false);
});

describe.each([
  ['en', 'Join waitlist', '/beta#waitlist', 'Email address', 'Waitlist privacy'],
  ['de', 'Zur Warteliste', '/de/beta#waitlist', 'E-Mail-Adresse', 'Datenschutz zur Warteliste'],
] as const)('%s launch alert', (locale, action, href, label, summary) => {
  it.each([
    [undefined, undefined, undefined, false],
    ['1', undefined, url, true],
    ['1', '1', ' ', true],
    ['1', '1', url, false],
  ] as const)('renders with waitlist=%s, beta=%s and link=%s', async (flag, beta, link, enabled) => {
    const { WAITLIST_OPEN, BETA_OPEN, TESTFLIGHT_URL } = await preview(flag, beta, link);
    expect(WAITLIST_OPEN).toBe(enabled);
    const { DirectionBeta } = await import('@/components/direction/Beta');
    const { DirectionHome } = await import('@/components/direction/Home');
    const home = renderToStaticMarkup(createElement(DirectionHome, { locale }));
    const html = renderToStaticMarkup(
      createElement(DirectionBeta, {
        locale,
        open: BETA_OPEN,
        testflightUrl: TESTFLIGHT_URL,
      }),
    );
    expect(home).not.toContain('<form');
    if (!enabled) {
      expect(html + home).not.toMatch(/<form|#waitlist|wl-2026-12-21/);
      expect(html + home).not.toContain(action);
      expect(html).not.toContain(summary);
      if (BETA_OPEN) expect(html).toContain(url);
      return;
    }
    for (const [markup, count] of [
      [home, 2],
      [html, 1],
    ] as const) {
      const links = DomUtils.getElementsByTagName('a', parseDocument(markup).children);
      expect(links.filter((a) => a.attribs.href === href).map(DomUtils.textContent)).toEqual(
        Array(count).fill(action),
      );
    }
    expect(html).not.toMatch(/<script|testflight.apple.com|id="join"|How to join|So machst du mit/);
    const doc = parseDocument(html);
    const forms = DomUtils.getElementsByTagName('form', doc.children);
    expect(forms).toHaveLength(1);
    const target = DomUtils.getElementById('waitlist', doc.children)!;
    expect(DomUtils.getElementsByTagName('form', target.children)[0]).toBe(forms[0]);
    expect(forms[0].attribs).toMatchObject({
      method: 'post',
      action: 'https://api.ryftlab.de/waitlist/subscribe',
    });
    const tags = (name: string) => DomUtils.getElementsByTagName(name, forms[0].children);
    const inputs = tags('input');
    expect(inputs.map((i) => i.attribs.name).sort()).toEqual(['email', 'locale', 'notice', 'website']);
    const field = (name: string) => inputs.find((i) => i.attribs.name === name)!.attribs;
    expect(field('locale')).toMatchObject({ type: 'hidden', value: locale });
    expect(field('notice')).toMatchObject({ type: 'hidden', value: 'wl-2026-12-21' });
    expect(field('website').value ?? '').toBe('');
    expect(field('email')).toMatchObject({ type: 'email', autocomplete: 'email', required: '' });
    expect(tags('label')[0].attribs.for).toBe(field('email').id);
    expect(tags('label').map(DomUtils.textContent)).toEqual([label]);
    const title = DomUtils.getElementsByTagName('h1', target.children)[0];
    expect(DomUtils.textContent(title)).toBe(
      locale === 'de' ? 'Sei beim Start dabei.' : 'Be there at launch.',
    );
    expect(DomUtils.getElementsByTagName('em', title.children).map(DomUtils.textContent)).toEqual([
      locale === 'de' ? 'Start' : 'launch',
    ]);
    expect(tags('button').map(DomUtils.textContent)).toEqual([
      locale === 'de' ? 'Bestätigungsmail anfordern' : 'Send confirmation email',
    ]);
    expect(tags('summary').map(DomUtils.textContent)).toEqual([summary]);
    const details = tags('details')[0];
    expect(DomUtils.getElementsByTagName('p', details.children)).toHaveLength(5);
    expect(DomUtils.textContent(details)).toContain(
      locale === 'de'
        ? 'Exchange Online speichert die Daten zur Nachrichtenverfolgung für 90 Tage, auch wenn wir deinen Eintrag vorher löschen.'
        : 'Exchange Online retains message trace data for 90 days, even if we delete your entry sooner.',
    );
    expect(DomUtils.getElementsByTagName('a', details.children).map((a) => a.attribs.href)).toEqual([
      'mailto:support@ryftlab.de',
      '/privacy',
      '/privacy',
    ]);
  });
});

it.each([
  [undefined, undefined, 'Beta details', '/beta', false],
  ['1', undefined, 'Join waitlist', '/beta#waitlist', false],
  ['1', '1', 'Join the beta', '/beta', true],
] as const)(
  'uses the public beta page on /open and the local preview on /parts for waitlist=%s, beta=%s',
  async (flag, beta, cta, href, live) => {
    await preview(flag, beta, url);
    const { default: Parts } = await import('@/app/(direction)/parts/page');
    const { default: Open } = await import('@/app/(direction)/open/page');
    for (const Page of [Parts, Open]) {
      const doc = parseDocument(renderToStaticMarkup(createElement(Page)));
      expect(DomUtils.getElementsByTagName('form', doc.children)).toHaveLength(0);
      const nav = DomUtils.getElementsByTagName('nav', doc.children)[0];
      // The public site owns its waitlist and has no #waitlist fragment.
      const publicWaitlist = Page === Open && !live;
      const target = Page === Open ? 'https://www.ryftlab.de/beta' : href;
      const action = DomUtils.getElementsByTagName('a', nav.children).filter(
        (a) => a.attribs.href === target,
      );
      expect(action.map(DomUtils.textContent)).toEqual([publicWaitlist ? 'Join waitlist' : cta]);
      const links = DomUtils.getElementsByTagName('a', doc.children).filter((a) => a.attribs.href === url);
      expect(links.map(DomUtils.textContent)).toEqual(live && Page === Open ? ['Open in TestFlight'] : []);
    }
  },
);
