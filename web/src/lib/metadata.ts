import type { Metadata } from 'next';
import { messages, ownPath, type Locale } from './i18n';
import { SITE_NAME, SITE_URL, absoluteUrl } from './site';

/** Shared by the root layouts. */
export function rootMetadata(locale: Locale): Metadata {
  const t = messages(locale);
  return {
    metadataBase: new URL(SITE_URL),
    title: { default: `${SITE_NAME} — ${t.site.tagline}`, template: `%s · ${SITE_NAME}` },
    description: t.site.description,
    applicationName: SITE_NAME,
    // The tab icon is the site's own mark (web D23); the touch icon is the app's (web D22).
    icons: {
      icon: [
        { url: '/favicon.svg?v=pixel-r', type: 'image/svg+xml' },
        { url: '/favicon-32.png?v=pixel-r', sizes: '32x32', type: 'image/png' },
      ],
      apple: [{ url: '/apple-touch-icon.png', sizes: '180x180' }],
    },
    manifest: '/site.webmanifest',
    formatDetection: { telephone: false, email: false, address: false },
  };
}

type PageMeta = {
  locale: Locale;
  /** The English path, e.g. `/privacy`. */
  path: string;
  canonicalPath?: string;
  title?: string;
  description?: string;
  /** Drafts, the styleguide, the app-link fallback and 404 stay out of search engines. */
  noindex?: boolean;
  /** Both language versions are indexable. Paths are their respective canonicals. */
  translations?: { en: string; de: string };
  /** The name in Open Graph and Twitter titles; the Direction pages write it in capitals (web D33). */
  siteName?: string;
};

/** Title, description, canonical, Open Graph and Twitter for a page. */
export function pageMetadata({
  locale,
  path,
  canonicalPath = path,
  title,
  description,
  noindex,
  translations,
  siteName = SITE_NAME,
}: PageMeta): Metadata {
  const t = messages(locale);
  // The page's own URL, which exists whether or not anything links to it (a draft's permalink).
  const url = absoluteUrl(ownPath(locale, path));
  const ogTitle = title ? `${title} · ${siteName}` : `${siteName} — ${t.site.tagline}`;
  const desc = description ?? t.site.description;
  const image = {
    url: '/og/en.png',
    width: 1200,
    height: 630,
    alt: `${siteName} — ${t.site.tagline}`,
  };
  return {
    title: title ?? { absolute: `${SITE_NAME} — ${t.site.tagline}` },
    description: desc,
    alternates: {
      canonical: absoluteUrl(ownPath(locale, canonicalPath)),
      languages: translations && {
        en: absoluteUrl(translations.en),
        de: absoluteUrl(translations.de),
        'x-default': absoluteUrl(translations.en),
      },
    },
    openGraph: {
      type: 'website',
      siteName,
      url,
      title: ogTitle,
      description: desc,
      locale: locale === 'de' ? 'de_DE' : 'en_GB',
      images: [image],
    },
    twitter: { card: 'summary_large_image', title: ogTitle, description: desc, images: [image.url] },
    robots: noindex ? { index: false, follow: true } : undefined,
  };
}
