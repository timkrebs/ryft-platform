import type { Metadata } from 'next';
import type { Locale } from './i18n';
import { absoluteUrl } from './site';

/** The two homes (web D33 step 10): English at the root, German below `/de`. */
export const homes: Record<Locale, string> = { en: '/', de: '/de' };

/** The home's "how it works" section: `/#how`, `/de#how`. */
export const howHref = (locale: Locale) => `${homes[locale]}#how`;

const details = {
  en: {
    title: 'RYFT — Sleep, recovery & workout tracking for iPhone',
    description:
      'See how your Apple Health data shapes your estimated sleep need and recovery. Log strength workouts in RYFT and track your daily strain.',
    alt: 'RYFT — How hard today? A runner on a sunlit road at dawn.',
  },
  de: {
    title: 'RYFT — Schlaf, Erholung und Training auf dem iPhone',
    description:
      'Mit Daten aus Apple Health schätzt RYFT deinen Schlafbedarf und deine Erholung. Protokolliere dein Krafttraining und verfolge deine tägliche Belastung.',
    alt: 'RYFT — Wie viel geht heute? Ein Läufer im Morgenlicht.',
  },
};

export function runnerCard(locale: Locale) {
  return {
    url: absoluteUrl('/og/direction-' + locale + '.png'),
    width: 1200,
    height: 630,
    alt: details[locale].alt,
  };
}

// Indexable: the canonical is the home itself, hreflang pairs `/` with `/de`, x-default is `/`.
export function directionHomeMetadata(locale: Locale): Metadata {
  const { title, description } = details[locale];
  const url = absoluteUrl(homes[locale]);
  const image = runnerCard(locale);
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
