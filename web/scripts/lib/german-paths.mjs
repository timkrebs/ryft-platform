// The German beta plus the aliases and permalinks backed by German legal content.
import { readdirSync } from 'node:fs';
import { join } from 'node:path';

export function readGermanPaths(webRoot) {
  const legal = join(webRoot, 'content/legal/de');
  return [
    '/beta',
    ...readdirSync(legal, { withFileTypes: true }).flatMap((entry) => {
      const name = entry.name;
      if (entry.isFile() && name.endsWith('.mdx')) return [`/${name.slice(0, -4)}`];
      if (!entry.isDirectory()) return [];
      const versions = readdirSync(join(legal, name)).filter((file) => file.endsWith('.mdx'));
      return versions.length ? [`/${name}`, ...versions.map((file) => `/${name}/${file.slice(0, -4)}`)] : [];
    }),
  ];
}
