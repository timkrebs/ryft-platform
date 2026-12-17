import type { Metadata } from 'next';
import type { Locale } from './i18n';
import { absoluteUrl } from './site';

export const previewHomes = { en: '/preview', de: '/preview/de' };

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

// Pass the pair of actual routes together. Preview German lives below /preview.
export function directionHomeMetadata(
  locale: Locale,
  paths: Record<Locale, string>,
  noindex: boolean,
): Metadata {
  const { title, description, alt } = details[locale];
  const url = absoluteUrl(paths[locale]);
  const image = { url: absoluteUrl('/og/direction-' + locale + '.png'), width: 1200, height: 630, alt };
  const languages = {
    en: absoluteUrl(paths.en),
    de: absoluteUrl(paths.de),
    'x-default': absoluteUrl(paths.en),
  };
  const locales = { en: 'en_GB', de: 'de_DE' };
  return {
    title: { absolute: title },
    applicationName: 'RYFT',
    description,
    robots: noindex ? { index: false, follow: true } : undefined,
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
