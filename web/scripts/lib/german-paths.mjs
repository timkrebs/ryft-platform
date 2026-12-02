// The German pages (web D27, amended by #312 r1), read from the front matter of content/legal/de.
//
// `served`: the paths under /de that Hosting answers itself, every other safe /de/… path is a 301
// to the English page (D18). `published`: the paths that anything may link to (links, footer,
// sitemap, hreflang).
//  - /beta is not a legal text: always served and published.
//  - A permalink /<doc>/<version> is always served (a draft is reachable by its direct URL only)
//    and published once its file's `status` is `published`. A single document (impressum,
//    support) has the one version of its front matter.
//  - An alias /<doc> is served and published only when the file of the version it shows is
//    published: privacy and terms show their newest German file, a single document its file.
// Publishing a page changes its front matter and nothing else.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import matter from 'gray-matter';

const VERSION = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

function front(file) {
  const { data } = matter(readFileSync(file, 'utf8'));
  return data;
}

function versionOf(file, data) {
  if (typeof data.version !== 'string' || !VERSION.test(data.version)) {
    throw new Error(`${file}: front matter needs a quoted \`version\` (a safe path segment)`);
  }
  return data.version;
}

/** @returns {{ served: string[], published: string[] }} */
export function readGermanPaths(webRoot) {
  const legal = join(webRoot, 'content/legal/de');
  const served = ['/beta'];
  const published = ['/beta'];
  const entries = readdirSync(legal, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    const name = entry.name;
    if (entry.isFile() && name.endsWith('.mdx')) {
      const doc = name.slice(0, -4);
      const file = join(legal, name);
      const data = front(file);
      const permalink = `/${doc}/${versionOf(file, data)}`;
      served.push(permalink);
      if (data.status === 'published') {
        served.push(`/${doc}`);
        published.push(permalink, `/${doc}`);
      }
    } else if (entry.isDirectory()) {
      // Newest first, like versionsOf(): the alias shows the first.
      const versions = readdirSync(join(legal, name))
        .filter((file) => file.endsWith('.mdx'))
        .map((file) => file.slice(0, -4))
        .sort()
        .reverse();
      versions.forEach((version, index) => {
        const data = front(join(legal, name, `${version}.mdx`));
        const isPublished = data.status === 'published';
        served.push(`/${name}/${version}`);
        if (isPublished) published.push(`/${name}/${version}`);
        if (index === 0 && isPublished) {
          served.push(`/${name}`);
          published.push(`/${name}`);
        }
      });
    }
  }
  return { served, published };
}
