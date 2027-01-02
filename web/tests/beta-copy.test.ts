import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement } from 'react';
import { renderToReadableStream, renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DirectionDocument } from '../src/components/direction/Documents';

const url = 'https://testflight.apple.com/join/Example';
function setEnrollment(open: boolean) {
  vi.stubEnv('NEXT_PUBLIC_BETA_OPEN', '1');
  vi.stubEnv('NEXT_PUBLIC_TESTFLIGHT_URL', open ? url : '');
  vi.resetModules();
}

const locales = [
  { locale: 'en', invite: /by invitation/i, plan: /planned for January 2027/i, path: '/beta' },
  { locale: 'de', invite: /mit Einladung/i, plan: /für Januar 2027 geplant/i, path: '/de/beta' },
] as const;

describe.each(locales)('beta copy in $locale', ({ locale, invite, plan, path }) => {
  it.each([false, true])('explains access and Apple Health limits with open=%s', async (open) => {
    vi.stubEnv('NEXT_PUBLIC_WAITLIST_OPEN', undefined);
    setEnrollment(open);
    const { DirectionBeta } = await import('../src/components/direction/Beta');
    const doc = parseDocument(
      renderToStaticMarkup(createElement(DirectionBeta, { locale, open, testflightUrl: url })),
    );
    const join = DomUtils.textContent(DomUtils.getElementById('join', doc.children)!);
    const { Landing } = await import('../src/components/direction/Landing');
    const home = parseDocument(
      renderToStaticMarkup(createElement<{ locale?: 'en' | 'de' }>(Landing, { locale })),
    );
    const beta = DomUtils.getElementById('beta', home.children)!;
    expect(DomUtils.getElementsByTagName('a', beta.children)[0].attribs.href).toBe(path);
    for (const text of [join, DomUtils.textContent(beta)]) {
      if (open) {
        expect(text).not.toMatch(/invitation|Einladung|2027/i);
      } else {
        expect(text).toMatch(invite);
        expect(text).toMatch(plan);
      }
      expect(text).toContain('TestFlight');
    }
    const sources = DomUtils.getElementById('sources', doc.children)!;
    const copy = DomUtils.textContent(sources);
    expect(copy).toMatch(/not verified which readings Suunto|nicht geprüft, welche Messwerte Suunto/);
    expect(copy).toMatch(/Garmin Connect.*HRV/);
    expect(copy).toMatch(/7 (nights|Nächte).*HRV.*7 (days|Tage).*30/);
    expect(copy).toMatch(/without HRV|ohne HRV/);
    expect(copy).toMatch(/direct connections|direkte Verbindungen/i);
    expect(copy).toMatch(/not yet available|noch nicht verfügbar/i);
    expect(DomUtils.getElementsByTagName('a', sources.children).map((a) => a.attribs.href)).toContain(
      path.replace('beta', 'about#partnerships'),
    );
  });

  it('renders the Support device guidance and current access link', async () => {
    const page = await DirectionDocument({ locale, doc: 'support' });
    const stream = await renderToReadableStream(page);
    const doc = parseDocument(await new Response(stream).text());
    expect(Boolean(DomUtils.getElementById('dd-draft-label', doc.children))).toBe(locale === 'de');
    const main = DomUtils.getElementById('main', doc.children)!;
    const support = DomUtils.textContent(main);
    expect(support).toMatch(/not verified|nicht geprüft/i);
    expect(support).toMatch(/Health app|Health-App/);
    expect(support).toMatch(/without HRV|ohne HRV/);
    const topics = DomUtils.getElementsByTagName('section', main.children);
    const invites = topics.find((section) => /Invites|Einladungen/.test(DomUtils.textContent(section)))!;
    expect(DomUtils.textContent(invites)).toMatch(/invitation|Einladung/);
    expect(DomUtils.textContent(invites)).not.toMatch(/2027|invitation only|nur mit Einladung/);
    expect(DomUtils.getElementsByTagName('a', invites.children).map((a) => a.attribs.href)).toEqual([
      'mailto:support@ryftlab.de',
      locale === 'en' ? 'https://www.ryftlab.de/beta' : path,
    ]);
  });
});

afterEach(() => {
  vi.unstubAllEnvs();
  vi.resetModules();
});

it.each([false, true])('uses the live enrollment state for the FAQ with open=%s', async (open) => {
  setEnrollment(open);
  const { DirectionFaq } = await import('../src/components/direction/Pages');
  const doc = parseDocument(renderToStaticMarkup(createElement(DirectionFaq)));
  const join = DomUtils.getElementsByTagName('details', doc.children).find((item) =>
    DomUtils.textContent(item).includes('How do I join?'),
  )!;
  const text = DomUtils.textContent(join);
  expect(text).toContain('TestFlight');
  if (open) expect(text).not.toMatch(/invit|2027/i);
  else expect(text).toMatch(/by invitation.*planned for January 2027/i);
  expect(DomUtils.getElementsByTagName('a', join.children)[0]?.attribs.href).toBe('/beta');
});
