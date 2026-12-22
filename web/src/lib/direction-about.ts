import type { Metadata } from 'next';
import { ownPath, type Locale } from './i18n';
import { absoluteUrl } from './site';

const details = {
  en: {
    title: 'About RYFT Lab — Why we built our iPhone app',
    description:
      'RYFT Lab helps people who mix strength and endurance training plan their next workout. Learn how the app uses Apple Health and how to contact us.',
    alt: 'About RYFT – Two runners cast long shadows.',
  },
  de: {
    title: 'Über RYFT Lab — Warum wir die iPhone-App entwickeln',
    description:
      'RYFT Lab entwickelt die App für Menschen, die Kraft- und Ausdauertraining kombinieren. Erfahre, wie wir Apple Health nutzen und wie du uns erreichst.',
    alt: 'Über RYFT – Zwei Laufende werfen lange Schatten.',
  },
};

export function directionAboutMetadata(locale: Locale): Metadata {
  const { title, description, alt } = details[locale];
  const url = absoluteUrl(ownPath(locale, '/about'));
  const images = [{ url: absoluteUrl('/og/about-' + locale + '.png'), width: 1200, height: 630, alt }];
  const en = absoluteUrl('/about');
  return {
    title: { absolute: title },
    applicationName: 'RYFT',
    description,
    alternates: { canonical: url, languages: { en, de: absoluteUrl('/de/about'), 'x-default': en } },
    openGraph: {
      type: 'website',
      siteName: 'RYFT',
      title,
      description,
      url,
      locale: locale === 'de' ? 'de_DE' : 'en_GB',
      alternateLocale: locale === 'de' ? 'en_GB' : 'de_DE',
      images,
    },
    twitter: { card: 'summary_large_image', title, description, images },
  };
}
