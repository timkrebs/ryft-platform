import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { guides } from '../science-docs/topics.mjs';

const dir = 'out/science/docs';
const source = readFileSync('content/science/en.mdx', 'utf8');

describe.skipIf(!existsSync('out/index.html'))('standalone science site', () => {
  it('exports every method and every equation from the versioned reference', () => {
    const ids = [...source.matchAll(/<h2 id="([^"]+)">/g)].map((match) => match[1]).sort();
    expect(guides.map((guide) => guide.id).sort()).toEqual(ids);
    for (const id of ids) {
      const body = source.split('<h2 id="' + id + '">')[1].split('<h2 id=')[0];
      const page = readFileSync(join(dir, id + '.html'), 'utf8');
      expect(page.match(/<math\b/g)?.length ?? 0, id).toBe(body.match(/<Formula\b/g)?.length ?? 0);
      expect(page).toContain('href="https://docs.ryftlab.de/' + id + '"');
    }
  });
  it('keeps navigation and assets portable between the host root and the marketing mirror', () => {
    for (const id of ['index', 'overview', 'topics', ...guides.map((guide) => guide.id)]) {
      const page = readFileSync(join(dir, id + '.html'), 'utf8');
      for (const [, href] of page.matchAll(/href="([^"]+)"/g)) {
        if (href.startsWith('https://') || href.startsWith('#')) continue;
        expect(href, id).toMatch(/^\.\//);
        const file = join(dir, href);
        expect(existsSync(file) || existsSync(file + '.html'), id + ' → ' + href).toBe(true);
      }
    }
  });
});
