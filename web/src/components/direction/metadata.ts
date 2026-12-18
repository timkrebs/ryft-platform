import type { Metadata } from 'next';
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
  return {
    ...pageMetadata({ ...page, title, description: text, siteName: 'RYFT' }),
    // The tab names the site, as every page did before the switch ("Privacy policy · RYFT").
    title: { absolute: /\bRYFT\b/.test(title) ? title : `${title} · RYFT` },
    applicationName: 'RYFT',
  };
}
