import en from '../../messages/en.json';
import de from '../../messages/de.json';
import { readGermanPaths } from '../../scripts/lib/german-paths.mjs';

export const locales = ['en', 'de'] as const;
export type Locale = (typeof locales)[number];

export type Messages = typeof en;
type GermanMessages = Pick<Messages, 'beta'> & {
  site: Pick<Messages['site'], 'tagline' | 'description'>;
  a11y: Pick<Messages['a11y'], 'skip' | 'home' | 'mainNav' | 'footerNav'>;
  nav: Pick<Messages['nav'], 'how' | 'science' | 'beta'>;
  footer: Omit<Messages['footer'], 'science' | 'beta'>;
  legal: Omit<
    Messages['legal'],
    'privacyTitle' | 'termsTitle' | 'impressumTitle' | 'supportTitle' | 'archived' | 'toCurrent' | 'steps'
  > & {
    steps: Omit<Messages['legal']['steps'], 'alt'>;
  };
};
const german: GermanMessages = de;
const translatedPaths = new Set(readGermanPaths(process.cwd()));

export function messages(locale: 'en'): Messages;
export function messages(locale: Locale): GermanMessages;
export function messages(locale: Locale): GermanMessages {
  return locale === 'de' ? german : en;
}

/** Maps an English path to its German counterpart where that page exists. */
export function localePath(locale: Locale, path: string): string {
  return locale === 'de' && translatedPaths.has(path) ? `/de${path}` : path;
}

export function pairedLocale(locale: Locale, path: string): Locale | undefined {
  if (translatedPaths.has(path)) return locale === 'en' ? 'de' : 'en';
}

/** BCP 47 tag for formatting dates and numbers. */
export function intlLocale(locale: Locale): string {
  return locale === 'de' ? 'de-DE' : 'en-GB';
}

/** Fills `{name}` placeholders. */
export function format(template: string, values: Record<string, string | number>): string {
  return template.replace(/\{(\w+)\}/g, (m, k) => (k in values ? String(values[k]) : m));
}
