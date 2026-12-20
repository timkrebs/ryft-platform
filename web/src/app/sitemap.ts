import type { MetadataRoute } from 'next';
import { localePath, locales, publishedGermanPaths } from '@/lib/i18n';
import { SINGLE, VERSIONED, loadLegal } from '@/lib/legal';
import { absoluteUrl } from '@/lib/site';

export const dynamic = 'force-static';

// Published pages only: no drafts, no /parts or /styleguide, no app-link fallback, no 404. Both homes
// (`/` and `/de`) are listed (web D38).
export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const pages = ['/', '/de', '/about', '/de/about', '/science', '/faq', '/beta', '/licenses', '/de/beta'];
  for (const locale of locales) {
    for (const doc of [...VERSIONED, ...SINGLE]) {
      const path = `/${doc}`;
      if (locale === 'de' && !publishedGermanPaths.has(path)) continue;
      const { data } = await loadLegal(locale, doc);
      if (data.status === 'published') pages.push(localePath(locale, path));
    }
  }
  return pages.map((path) => ({ url: absoluteUrl(path) }));
}
