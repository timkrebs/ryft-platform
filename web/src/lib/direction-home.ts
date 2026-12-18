import type { Metadata } from 'next';
import type { Locale } from './i18n';
import { absoluteUrl } from './site';

/** The two homes (web D33 step 10): English at the root, German below `/de`. */
export const homes: Record<Locale, string> = { en: '/', de: '/de' };

/** The home's "how it works" section: `/#how`, `/de#how`. */
export const howHref = (locale: Locale) => `${homes[locale]}#how`;

const details = {
  en: {
    title: 'RYFT — Workout, sleep and recovery on iPhone',
    description:
      'RYFT uses Apple Health data to show how you slept, how well you recovered and how much effort to aim for in your next workout.',
    alt: 'RYFT — How hard today? A runner on a sunlit road at dawn.',
  },
  de: {
    title: 'RYFT — Workout, Schlaf und Erholung auf dem iPhone',
    description:
      'RYFT zeigt dir anhand deiner Daten aus Apple Health, wie du geschlafen hast, wie gut du erholt bist und wie intensiv dein nächstes Workout sein kann.',
    alt: 'RYFT — Wie viel geht heute? Ein Läufer im Morgenlicht.',
  },
};

// Indexable: the canonical is the home itself, hreflang pairs `/` with `/de`, x-default is `/`.
export function directionHomeMetadata(locale: Locale): Metadata {
  const { title, description, alt } = details[locale];
  const url = absoluteUrl(homes[locale]);
  const image = { url: absoluteUrl('/og/direction-' + locale + '.png'), width: 1200, height: 630, alt };
  const languages = {
    en: absoluteUrl(homes.en),
    de: absoluteUrl(homes.de),
    'x-default': absoluteUrl(homes.en),
  };
  const locales = { en: 'en_GB', de: 'de_DE' };
  return {
    title: { absolute: title },
    applicationName: 'RYFT',
    description,
    alternates: { canonical: url, languages },
    openGraph: {
      type: 'website',
      siteName: 'RYFT',
      title,
      description,
      url,
      locale: locales[locale],
      alternateLocale: locales[locale === 'de' ? 'en' : 'de'],
      images: [image],
    },
    twitter: { card: 'summary_large_image', title, description, images: [image] },
  };
}
