import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { DomUtils, parseDocument } from 'htmlparser2';
import { createElement, Fragment } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import de from '../messages/de.json';
import en from '../messages/en.json';
import { DirectionBeta, directionBetaMetadata } from '../src/components/direction/Beta';
import { SkipLink } from '../src/components/direction/Shell';
import trackers from '../src/content/trackers.json';
import { localePath } from '../src/lib/i18n';
import { BUILD_YEAR, isBetaOpen, WAITLIST_OPEN } from '../src/lib/site';

const URL = 'https://testflight.apple.com/join/Example?one=1&two=2';
const locales = [
  { locale: 'en', copy: en, date: 'January 2027', path: 'beta' },
  { locale: 'de', copy: de, date: 'Januar 2027', path: 'de/beta' },
] as const;
const publicCopy = (text: string) => text.replace(/\bryft\b/gi, 'RYFT');

function links(doc: ReturnType<typeof parseDocument>) {
  return DomUtils.getElementsByTagName('a', doc.children).map((a) => a.attribs.href);
}

function expectState(
  doc: ReturnType<typeof parseDocument>,
  locale: 'en' | 'de',
  t: (typeof locales)[number]['copy'],
  date: string,
  open: boolean,
  url: string | null,
) {
  const page = DomUtils.textContent(doc);
  const join = DomUtils.getElementById('join', doc.children);
  const waitlist = WAITLIST_OPEN && !open;
  expect(DomUtils.getElementsByTagName('form', doc.children)).toHaveLength(waitlist ? 1 : 0);
  expect(Boolean(join)).toBe(!waitlist);
  const lists = DomUtils.getElementsByTagName('ol', join?.children ?? []);
  const steps = [t.beta.join.install, t.beta.join.signIn, t.beta.join.allow, t.beta.join.consent];

  expect(page).toContain(waitlist ? t.beta.waitlist.context : publicCopy(t.beta.heading));
  expect(links(doc).filter((href) => href === url)).toHaveLength(open ? 1 : 0);
  if (open) {
    expect(page).not.toContain(date);
    expect(page).toContain(t.beta.join.testflight);
    expect(page).toContain(publicCopy(t.beta.lead));
    expect(DomUtils.textContent(join!)).toContain(t.beta.join.title);
    expect(lists).toHaveLength(2);
    const stepItems = lists[0].children.filter((node) => node.type === 'tag');
    expect(stepItems).toHaveLength(4);
    steps.forEach((step, index) => {
      expect(DomUtils.textContent(stepItems[index])).toContain(publicCopy(step));
    });
    expect(lists[1].children.filter((node) => node.type === 'tag').map(DomUtils.textContent)).toEqual(
      trackers.health_access.steps[locale].map(publicCopy),
    );
  } else {
    expect(lists).toEqual([]);
    expect(links(doc).some((href) => href?.includes('testflight.apple.com'))).toBe(false);
    expect(page).toContain(date);
    expect(page).not.toMatch(/\b1(?:\. Januar| January) 2027/);
    expect(page).toContain(waitlist ? t.beta.waitlist.timing : t.landing.betaOpens);
    expect(page).not.toContain(t.beta.join.testflight);
    if (waitlist) {
      expect(page).toContain(t.beta.waitlist.consent);
      expect(page).not.toContain(t.beta.preLaunch.joinBody);
      expect(page).not.toContain(t.beta.preLaunch.joinTitle);
    } else {
      expect(page).toContain(publicCopy(t.beta.preLaunch.lead));
      for (const copy of [t.beta.preLaunch.joinTitle, t.beta.join.opens, t.beta.preLaunch.joinBody]) {
        expect(DomUtils.textContent(join!)).toContain(copy);
      }
    }
    for (const step of steps) expect(page).not.toContain(publicCopy(step));
  }
}

describe.each(locales)('Direction Beta in $locale', ({ locale, copy: t, date }) => {
  it.each([false, true])('renders the complete localized page with open=%s', (open) => {
    const doc = parseDocument(
      renderToStaticMarkup(
        createElement(
          Fragment,
          null,
          createElement(SkipLink, { locale }),
          createElement(DirectionBeta, { locale, open, testflightUrl: URL }),
        ),
      ),
    );
    expectState(doc, locale, t, date, open, URL);
    const page = DomUtils.textContent(doc);
    expect(page).not.toMatch(/\bryft\b/);
    const sourceCopy = t.beta.sources;
    const fieldset = DomUtils.getElementsByTagName('fieldset', doc.children)[0];
    expect(DomUtils.textContent(DomUtils.getElementsByTagName('legend', fieldset.children)[0])).toBe(
      sourceCopy.title,
    );
    const inputs = DomUtils.getElementsByTagName('input', fieldset.children);
    expect(inputs.map((input) => input.attribs.value)).toEqual(
      trackers.trackers.map((tracker) => tracker.id),
    );
    expect(
      inputs.every(
        (input) => input.attribs.type === 'radio' && input.attribs.name === inputs[0].attribs.name,
      ),
    ).toBe(true);
    expect(inputs.filter((input) => 'checked' in input.attribs)).toEqual([inputs[0]]);
    trackers.trackers.forEach((tracker, index) => {
      const radio = inputs[index];
      const label = DomUtils.getElementsByTagName('label', fieldset.children).find(
        (label) => label.attribs.for === radio.attribs.id,
      );
      expect(DomUtils.textContent(label!)).toBe(publicCopy(tracker.name));
      const panel = DomUtils.getElementById(radio.attribs['aria-controls'], fieldset.children)!;
      expect(DomUtils.textContent(panel)).toContain(
        sourceCopy.forms[tracker.form as keyof typeof sourceCopy.forms],
      );
      const table = DomUtils.getElementsByTagName('table', panel.children)[0];
      expect(DomUtils.textContent(DomUtils.getElementsByTagName('caption', table.children)[0])).toBe(
        sourceCopy.caption.replace('{name}', publicCopy(tracker.name)),
      );
      const rows = DomUtils.getElementsByTagName('tr', table.children);
      expect(rows).toHaveLength(Object.keys(sourceCopy.signals).length + 1);
      expect(rows[0].children.filter((node) => node.type === 'tag').map(DomUtils.textContent)).toEqual([
        sourceCopy.signal,
        sourceCopy.availability,
      ]);
      const notes: Partial<Record<string, Record<'en' | 'de', string>>> = tracker.capability_notes;
      Object.entries(sourceCopy.signals).forEach(([key, signal], index) => {
        const [heading, value] = rows[index + 1].children.filter((node) => node.type === 'tag');
        expect(DomUtils.textContent(heading)).toBe(signal);
        const status = tracker.capabilities[
          key as keyof typeof tracker.capabilities
        ] as keyof typeof sourceCopy.statuses;
        expect(DomUtils.textContent(value)).toContain(sourceCopy.statuses[status]);
        if (notes[key]) expect(DomUtils.textContent(value)).toContain(publicCopy(notes[key][locale]));
      });
      for (const limit of tracker.limits[locale])
        expect(DomUtils.textContent(panel)).toContain(publicCopy(limit));
    });

    for (const copy of [
      t.a11y.skip,
      WAITLIST_OPEN && !open
        ? t.beta.waitlist.action
        : locale === 'de'
          ? open
            ? 'Beta beitreten'
            : 'Beta-Infos'
          : open
            ? t.direction.join
            : en.landing.betaDetails,
      t.direction.product,
      t.direction.help,
      t.direction.legal,
      t.direction.faq,
      t.direction.copyright.replace('{year}', String(BUILD_YEAR)),
      t.site.tagline,
      t.footer.noTracking,
      t.beta.who.title,
      ...t.beta.who.items,
      sourceCopy.recovery,
      t.beta.testers.title,
      ...t.beta.testers.items,
      t.beta.support.title,
      t.beta.support.page,
      t.beta.privacy,
      t.beta.privacyLink,
      t.beta.wellness,
    ])
      expect(page).toContain(publicCopy(copy));

    const hrefs = links(doc);
    for (const path of ['/beta', '/support', '/privacy', '/terms', '/impressum', '/faq', '/licenses']) {
      expect(hrefs).toContain(localePath(locale, path));
    }
    expect(hrefs).toContain(locale === 'de' ? '/de' : '/');
    expect(hrefs).toContain('/science');
    expect(hrefs.some((href) => href.startsWith('mailto:') && !href.includes('?'))).toBe(true);
    if (locale === 'de') {
      for (const copy of [
        en.beta.heading,
        en.beta.preLaunch.lead,
        en.beta.join.title,
        en.beta.lead,
        en.beta.sources.title,
        en.beta.testers.title,
      ]) {
        expect(page).not.toContain(publicCopy(copy));
      }
    }
  });

  it('uses invitation or open TestFlight metadata under the same gate as the page', () => {
    for (const [enabled, url] of [
      [false, null],
      [false, URL],
      [true, null],
      [true, URL],
    ] as const) {
      const metadata = directionBetaMetadata(locale, enabled, url);
      const open = enabled && !!url;
      const title = metadata.openGraph?.title;
      expect(title).toMatch(/RYFT.*iPhone.*TestFlight/);
      expect(metadata.title).toEqual({ absolute: title });
      expect(metadata.twitter?.title).toBe(title);
      for (const description of [
        metadata.description,
        metadata.openGraph?.description,
        metadata.twitter?.description,
      ]) {
        expect(description).toMatch(/Apple Health/);
        if (open) {
          expect(description).toMatch(/TestFlight/);
          expect(description).not.toMatch(/20\d\d|invitation|Einladung/i);
        } else {
          expect(description).toContain(date);
          expect(description).toMatch(locale === 'en' ? /by invitation only/ : /nur mit Einladung/);
        }
      }
    }
  });

  it('keeps the before state, body and description, when the switch is on but no link exists', () => {
    const doc = parseDocument(
      renderToStaticMarkup(createElement(DirectionBeta, { locale, open: true, testflightUrl: null })),
    );
    expectState(doc, locale, t, date, false, null);
    expect(directionBetaMetadata(locale, true, null).description).toBe(
      publicCopy(t.beta.preLaunch.description),
    );
    expect(directionBetaMetadata(locale, true, URL).description).toBe(publicCopy(t.beta.description));
    expect(directionBetaMetadata(locale, false, URL).description).toBe(
      publicCopy(t.beta.preLaunch.description),
    );
  });
});

it.each([
  [undefined, undefined, false],
  ['unknown', URL, false],
  ['1', null, false],
  ['0', URL, false],
  ['1', URL, true],
] as const)('uses the live switch (%s, %s → %s)', (flag, url, open) => {
  expect(isBetaOpen(flag, url)).toBe(open);
});

const OUT = 'out';
const built = existsSync(join(OUT, 'index.html'));
if (!built && process.env.REQUIRE_OUT) throw new Error('out/ is missing: run `npm run build` first');

describe.skipIf(!built)('built Direction Beta', () => {
  it.each(locales)(
    'exports /$path as localized, indexable, script-free HTML with the configured state',
    ({ locale, copy, date, path }) => {
      const doc = parseDocument(readFileSync(join(OUT, `${path}.html`), 'utf8'));
      expect(DomUtils.getElementsByTagName('html', doc.children)[0].attribs.lang).toBe(locale);
      const meta = DomUtils.getElementsByTagName('meta', doc.children);
      expect(meta.find((tag) => tag.attribs.name === 'robots')).toBeUndefined();
      expect(DomUtils.textContent(DomUtils.getElementsByTagName('title', doc.children)[0])).toContain('RYFT');
      expect(DomUtils.getElementsByTagName('script', doc.children)).toEqual([]);
      const url = process.env.NEXT_PUBLIC_TESTFLIGHT_URL?.trim() || null;
      const open = isBetaOpen(process.env.NEXT_PUBLIC_BETA_OPEN, url);
      expect(meta.find((tag) => tag.attribs.name === 'description')?.attribs.content).toBe(
        publicCopy(open ? copy.beta.description : copy.beta.preLaunch.description),
      );
      expectState(doc, locale, copy, date, open, url);
      // Each language's canonical is itself; hreflang pairs the two with the English page as x-default.
      const alternates = DomUtils.getElementsByTagName('link', doc.children).filter((link) =>
        ['alternate', 'canonical'].includes(link.attribs.rel),
      );
      expect(
        alternates
          .map((link) => `${link.attribs.rel} ${link.attribs.hreflang ?? '-'} ${link.attribs.href}`)
          .sort(),
      ).toEqual(
        [
          `canonical - https://legal.ryftlab.de/${path}`,
          'alternate en https://legal.ryftlab.de/beta',
          'alternate de https://legal.ryftlab.de/de/beta',
          'alternate x-default https://legal.ryftlab.de/beta',
        ].sort(),
      );
    },
  );

  it('lists both beta pages in the sitemap and links no /preview path from any page', () => {
    const previewPaths = /\/preview\/(?:de\/)?beta\b/;
    const sitemap = readFileSync(join(OUT, 'sitemap.xml'), 'utf8');
    for (const url of ['https://legal.ryftlab.de/beta', 'https://legal.ryftlab.de/de/beta'])
      expect(sitemap).toContain(`<loc>${url}</loc>`);
    for (const name of ['sitemap.xml', 'robots.txt']) {
      expect(readFileSync(join(OUT, name), 'utf8')).not.toMatch(previewPaths);
    }
    for (const name of readdirSync(OUT, { recursive: true, encoding: 'utf8' })) {
      if (!name.endsWith('.html')) continue;
      const doc = parseDocument(readFileSync(join(OUT, name), 'utf8'));
      expect(
        links(doc).filter((href) => previewPaths.test(href)),
        name,
      ).toEqual([]);
    }
  });
});
