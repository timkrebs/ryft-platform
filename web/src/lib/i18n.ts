import en from '../../messages/en.json';
import de from '../../messages/de.json';
import { readGermanPaths } from '../../scripts/lib/german-paths.mjs';

export const locales = ['en', 'de'] as const;
export type Locale = (typeof locales)[number];

export type Messages = typeof en;
type GermanMessages = Pick<Messages, 'beta' | 'sticker'> & {
  licenses: Pick<Messages['licenses'], 'photos'>;
  site: Pick<Messages['site'], 'tagline' | 'description'>;
  a11y: Pick<Messages['a11y'], 'skip' | 'home' | 'mainNav' | 'footerNav'>;
  nav: Pick<Messages['nav'], 'how' | 'science' | 'beta'>;
  landing: Pick<Messages['landing'], 'betaOpens'>;
  direction: Omit<Messages['direction'], 'onThisPage'>;
  footer: Omit<Messages['footer'], 'science' | 'beta'>;
  legal: Omit<
    Messages['legal'],
    'privacyTitle' | 'termsTitle' | 'impressumTitle' | 'supportTitle' | 'archived' | 'toCurrent' | 'steps'
  > & {
    steps: Omit<Messages['legal']['steps'], 'alt'>;
  };
};
const german: GermanMessages = de;
/** The German paths a link may point to: `/beta` and every legal page whose file is published. */
export const publishedGermanPaths: ReadonlySet<string> = new Set(readGermanPaths(process.cwd()).published);

export function messages(locale: 'en'): Messages;
export function messages(locale: Locale): GermanMessages;
export function messages(locale: Locale): GermanMessages {
  return locale === 'de' ? german : en;
}

/**
 * The link rules for a set of published German paths (web D27, #312 r1): a German page is linked
 * only once its legal file is published; until then every link goes to the English page. Exported
 * as a function so that a test can publish a fixture.
 */
export function linker(published: ReadonlySet<string>) {
  return {
    /** Maps an English path to its German counterpart, once that page is published. */
    localePath(locale: Locale, path: string): string {
      return locale === 'de' && published.has(path) ? `/de${path}` : path;
    },
    /** A link written in German content (`/de/impressum`): kept when published, else the English page. */
    germanHref(href: string): string {
      const m = /^\/de(\/[^#?]*)([#?].*)?$/.exec(href);
      if (!m) return href;
      return published.has(m[1]) ? href : `${m[1]}${m[2] ?? ''}`;
    },
    /**
     * The other language of this page, when a link to it may be shown: every German page has an
     * English one (draft or not); an English page has a German one once it is published.
     */
    pairedLocale(locale: Locale, path: string): Locale | undefined {
      if (locale === 'de') return 'en';
      if (published.has(path)) return 'de';
    },
  };
}

export const { localePath, germanHref, pairedLocale } = linker(publishedGermanPaths);

/** The URL path of a page in its own language, whether or not anything links to it. */
export function ownPath(locale: Locale, path: string): string {
  return locale === 'de' ? `/de${path}` : path;
}

/** BCP 47 tag for formatting dates and numbers. */
export function intlLocale(locale: Locale): string {
  return locale === 'de' ? 'de-DE' : 'en-GB';
}

/** Fills `{name}` placeholders. */
export function format(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (m, k) => (k in values ? String(values[k]) : m));
}
