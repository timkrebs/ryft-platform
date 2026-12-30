import type { MetadataRoute } from 'next';
import { localePath, locales, publishedGermanPaths } from '@/lib/i18n';
import { SINGLE, VERSIONED, loadLegal } from '@/lib/legal';
import { absoluteUrl } from '@/lib/site';

export const dynamic = 'force-static';

// D463: marketing URLs redirect to www and belong in that host's sitemap.
// Only list the local licences and published document aliases.
export default async function sitemap(): Promise<MetadataRoute.Sitemap> {
  const pages = ['/licenses'];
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
