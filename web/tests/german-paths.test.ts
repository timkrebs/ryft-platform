import { mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import matter from 'gray-matter';
import { describe, expect, it } from 'vitest';
import { frontOf, readGermanPaths } from '../scripts/lib/german-paths.mjs';

const WEB = resolve(__dirname, '..');
const GERMAN = join(WEB, 'content/legal/de');

function* mdx(dir: string): Generator<string> {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* mdx(p);
    else if (e.name.endsWith('.mdx')) yield p;
  }
}

describe('the German front matter reader', () => {
  it('agrees with gray-matter on every file of content/legal/de', () => {
    const files = [...mdx(GERMAN)];
    expect(files.length).toBeGreaterThan(0);
    for (const file of files) {
      const { data } = matter(readFileSync(file, 'utf8'));
      const read = frontOf(file);
      expect(read.status, file).toBe(data.status);
      expect(read.version, file).toBe(data.version);
    }
  });

  it('serves and publishes by the status of each file', () => {
    const { served, published } = readGermanPaths(WEB);
    expect(served).toContain('/beta');
    expect(published).toContain('/beta');
    // The German home, /de itself (web D38).
    expect(served).toContain('');
    expect(published).toContain('');
    for (const file of mdx(GERMAN)) {
      const { data } = matter(readFileSync(file, 'utf8'));
      const doc = file.slice(GERMAN.length + 1, -4);
      const permalink = doc.includes('/') ? `/${doc}` : `/${doc}/${data.version}`;
      // A text in review is not built: no path at all (D478).
      expect(served.includes(permalink), file).toBe(data.status !== 'review');
      expect(published.includes(permalink), file).toBe(data.status === 'published');
    }
  });

  describe('on its own files', () => {
    const dir = mkdtempSync(join(tmpdir(), 'german-paths-'));
    const write = (name: string, text: string) => {
      const file = join(dir, name);
      writeFileSync(file, text);
      return file;
    };
    const FRONT = (lines: string[]) => `---\n${lines.join('\n')}\n---\n\nBody\n`;

    it('reads quoted and plain values, comments and CRLF', () => {
      const cases: [string[], { status: string; version?: string }][] = [
        [['status: draft', "version: '2026-11-27'"], { status: 'draft', version: '2026-11-27' }],
        [['status: "published"', 'version: "v1.2"'], { status: 'published', version: 'v1.2' }],
        [['status: published # in force', "version: 'a'"], { status: 'published', version: 'a' }],
        [['title: "x"', 'status: draft'], { status: 'draft' }],
        [['status: review', "version: '2026-12-31'"], { status: 'review', version: '2026-12-31' }],
      ];
      for (const [lines, want] of cases) {
        const file = write('ok.mdx', FRONT(lines));
        expect(frontOf(file)).toEqual(want);
        const { data } = matter(readFileSync(file, 'utf8'));
        expect(data.status).toBe(want.status);
        expect(data.version).toBe(want.version);
        const crlf = write('crlf.mdx', FRONT(lines).replaceAll('\n', '\r\n'));
        expect(frontOf(crlf)).toEqual(want);
      }
    });

    it('throws rather than guesses', () => {
      for (const text of [
        'no front matter\n',
        '---\nstatus: draft\n',
        FRONT(["version: '1'"]),
        FRONT(['status:']),
        FRONT(['status: Published']),
        FRONT(['status: archived']),
        FRONT(['status: Review']),
        FRONT(['status: reviewed']),
        FRONT(["status: 'draft"]),
        FRONT(['status: draft', 'status: published']),
        FRONT(['status: draft', "version: 'a'", "version: 'b'"]),
      ]) {
        expect(() => frontOf(write('bad.mdx', text)), text).toThrow();
      }
    });

    it('rejects a German file without a safe version', () => {
      const legal = join(dir, 'content/legal/de');
      const make = (version: string) => {
        rmSync(join(dir, 'content'), { recursive: true, force: true });
        mkdirSync(legal, { recursive: true });
        writeFileSync(
          join(legal, 'support.mdx'),
          FRONT(['status: draft', ...(version ? [`version: ${version}`] : [])]),
        );
      };
      make("'2026-11-26'");
      expect(readGermanPaths(dir).served).toContain('/support/2026-11-26');
      make('');
      expect(() => readGermanPaths(dir)).toThrow(/version/);
      make("'../x'");
      expect(() => readGermanPaths(dir)).toThrow(/version/);
    });

    it('gives a text in review no path, and the alias the newest built version (D478)', () => {
      const legal = join(dir, 'content/legal/de');
      rmSync(join(dir, 'content'), { recursive: true, force: true });
      mkdirSync(join(legal, 'privacy'), { recursive: true });
      const put = (rel: string, status: string, version: string) =>
        writeFileSync(join(legal, rel), FRONT([`status: ${status}`, `version: '${version}'`]));
      put('privacy/2026-01-01.mdx', 'published', '2026-01-01');
      put('privacy/2026-02-01.mdx', 'review', '2026-02-01');
      const { served, published } = readGermanPaths(dir);
      expect(served.filter((p) => p.includes('2026-02-01'))).toEqual([]);
      expect(published.filter((p) => p.includes('2026-02-01'))).toEqual([]);
      // The alias shows 2026-01-01, published: it is served and published.
      expect(served).toContain('/privacy');
      expect(published).toContain('/privacy');
      // review is for versioned texts only.
      put('support.mdx', 'review', '2026-01-01');
      expect(() => readGermanPaths(dir)).toThrow(/versioned texts only/);
    });

    it('cleans up', () => rmSync(dir, { recursive: true, force: true }));
  });
});

/**
 * The specifiers an ES module imports or re-exports statically, its dynamic import()s and
 * require()s. Comments are scanned too, on purpose: stripping them without a full tokenizer can
 * swallow real code (a '/*' inside a string), and an import-like comment only fails closed.
 */
function specifiers(source: string): string[] {
  return [
    ...source.matchAll(/\b(?:import|export)\s+(?:[^'";]*?\s+from\s+)?['"]([^'"]+)['"]/g),
    ...source.matchAll(/\b(?:import|require)\(\s*['"]([^'"]+)['"]\s*\)/g),
  ].map((m) => m[1]);
}

describe('scripts/check-hosting.mjs', () => {
  // deploy.yml's `site` job runs it on a checkout without `npm ci`.
  it('imports only node: modules and relative files, transitively', () => {
    const seen = new Set<string>();
    const bare: string[] = [];
    const walk = (file: string) => {
      if (seen.has(file)) return;
      seen.add(file);
      for (const spec of specifiers(readFileSync(file, 'utf8'))) {
        if (spec.startsWith('node:')) continue;
        if (spec.startsWith('./') || spec.startsWith('../')) walk(resolve(dirname(file), spec));
        else bare.push(`${file.slice(WEB.length + 1)} imports ${spec}`);
      }
    };
    walk(join(WEB, 'scripts/check-hosting.mjs'));
    expect(bare).toEqual([]);
    // The walk really reached the German reader.
    expect([...seen].map((f) => f.slice(WEB.length + 1))).toEqual(
      expect.arrayContaining([
        'scripts/lib/hosting.mjs',
        'scripts/lib/german-paths.mjs',
        'scripts/lib/csp.mjs',
      ]),
    );
  });

  it('the walker sees bare, relative, re-exported, dynamic and required imports', () => {
    expect(
      specifiers(
        [
          "const glob = '**/*.gz'; // a '/*' in a string hides nothing below",
          "import a from 'gray-matter';",
          "import { b } from './b.mjs';",
          "import './side.mjs';",
          "export { c } from '../c.mjs';",
          "const d = await import('left-pad');",
          "const f = require('yaml');",
          'import {',
          '  e,',
          "} from 'node:fs';",
        ].join('\n'),
      ),
    ).toEqual(['gray-matter', './b.mjs', './side.mjs', '../c.mjs', 'node:fs', 'left-pad', 'yaml']);
  });
});
