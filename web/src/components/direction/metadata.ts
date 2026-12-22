import type { Metadata } from 'next';
import { runnerCard } from '@/lib/direction-home';
import type { Locale } from '@/lib/i18n';
import { pageMetadata } from '@/lib/metadata';
import { brand } from './copy';

type DirectionMeta = {
  locale: Locale;
  /** The English path, e.g. `/privacy` (as `pageMetadata` takes it). */
  path: string;
  canonicalPath?: string;
  /** Shown as the tab title unchanged; the name is written in capitals (web D33). */
  title: string;
  description?: string;
  noindex?: boolean;
  /** Both language versions are indexable; the paths are their canonicals (hreflang). */
  translations?: { en: string; de: string };
};

/**
 * The Direction pages' metadata (web D33 step 10, D38): the shared canonical, hreflang, Open Graph and
 * Twitter rules of `pageMetadata`, with an absolute title and the name in capitals. A page is indexable
 * unless it says `noindex`.
 */
export function directionMetadata({ title, description, ...page }: DirectionMeta): Metadata {
  const text = brand(description ?? `${title} · RYFT`);
  const absolute = /\bRYFT\b/.test(title) ? title : `${title} · RYFT`;
  const useRunner =
    ['/beta', '/science', '/faq'].includes(page.path) ||
    (page.path === '/support' && page.locale === 'en' && !page.noindex);
  const card = useRunner ? { images: [runnerCard(page.locale)] } : {};
  const metadata = pageMetadata({
    ...page,
    title,
    description: text,
    siteName: 'RYFT',
  });
  return {
    ...metadata,
    title: { absolute },
    openGraph: { ...metadata.openGraph, ...card, title: absolute },
    twitter: { ...metadata.twitter, ...card, title: absolute },
    applicationName: 'RYFT',
  };
}
