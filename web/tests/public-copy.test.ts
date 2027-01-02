import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { messages, type Locale } from '../src/lib/i18n';

const content = (locale: Locale, name: string) => readFileSync(`content/legal/${locale}/${name}.mdx`, 'utf8');

it('gives an iPhone fallback without guessing why a link opened in the browser', () => {
  expect(messages('en').open.body).toBe('This link opens in ryft. Try it on an iPhone with ryft installed.');
});

describe.each(['de', 'en'] as const)('%s website copy', (locale) => {
  const de = locale === 'de';
  it('distinguishes GA4 retention, the browser choice and aggregate reports', () => {
    const analytics = content(locale, 'website-privacy').split('## 5.')[1].split('## 6.')[0];
    for (const phrase of de
      ? [
          'Ereignisdaten und Nutzerdaten',
          '14 Monate',
          'Nutzerkennung',
          'monatlich',
          'Standardberichte',
          '180 Tage',
          'Formular',
        ]
      : [
          'event and user data',
          '14 months',
          'user identifier',
          'monthly',
          'standard reports',
          '180 days',
          'using a form',
        ]) {
      expect(analytics).toContain(phrase);
    }
  });

  it('separates optional signup, objections, complaints and our own support address', () => {
    const notice = content(locale, 'website-privacy');
    expect(notice.split('## 6.')[1].split('## 7.')[0]).toContain(de ? 'freiwillig' : 'optional');
    const rights = notice.split('## 8.')[1];
    expect(rights).toContain(de ? 'ohne Begründung' : 'without giving a reason');
    expect(rights).toContain(de ? 'Direktwerbung' : 'direct marketing');
    expect(rights).toContain('(https://www.lda.bayern.de/de/beschwerde.html)');
    expect(rights).not.toMatch(/Ansbach[^\n]*mailto:/);
  });

  it('distinguishes waitlist signup from invitations and qualifies account deletion', () => {
    const support = content(locale, 'support');
    expect(support).toContain(de ? 'Die meisten Kontodaten' : 'most account data');
    expect(support).not.toContain('removes everything');
    expect(support).toContain(de ? 'Abschnitt 8' : 'section 8');
    expect(support).toContain(de ? 'vor dem Start' : 'before then');
    expect(support).toContain(`(https://www.ryftlab.de/${de ? 'de/' : ''}beta)`);
  });

  it('includes data sources in the licence introduction', () => {
    expect(messages(locale).licenses.intro).toContain(de ? 'Datenquellen' : 'data sources');
  });
});
