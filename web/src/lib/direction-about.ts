import type { Metadata } from 'next';
import { ownPath, type Locale } from './i18n';
import { absoluteUrl } from './site';

const details = {
  en: {
    title: 'About RYFT',
    description:
      'Learn who builds RYFT, how the app puts sleep and training in context and how to get in touch about technology partnerships.',
    alt: 'About RYFT – Two runners cast long shadows.',
  },
  de: {
    title: 'Über RYFT',
    description:
      'Wer hinter RYFT steht, wie die App Schlaf und Training einordnet und wie du uns bei Fragen zu technischen Partnerschaften erreichst.',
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
