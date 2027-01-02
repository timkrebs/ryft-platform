// The German pages (web D27, amended by #312 r1), read from the front matter of content/legal/de.
//
// `served`: the paths under /de that Hosting answers itself, every other safe /de/… path is a 301
// to the English page (D18). `published`: the paths that anything may link to (links, footer,
// sitemap, hreflang).
//  - The German home ('', i.e. /de itself, web D38) and /about and /beta are not legal texts: always served and
//    published.
//  - A permalink /<doc>/<version> is always served (a draft is reachable by its direct URL only)
//    and published once its file's `status` is `published`. A single document (impressum,
//    support) has the one version of its front matter.
//  - An alias /<doc> is served and published only when the file of the version it shows is
//    published: privacy and terms show their newest built German file, a single document its file.
//  - A versioned file with `status: review` is not built: no path at all, served or published (D478).
// Publishing a page changes its front matter and nothing else.
//
// Node built-ins only: scripts/check-hosting.mjs reaches this file through ./hosting.mjs, and
// deploy.yml's `site` job runs it on a checkout without `npm ci`. So the front matter is read by
// the small strict parser below instead of gray-matter; tests/german-paths.test.ts checks that
// both agree on every German file and that check-hosting's imports stay built-ins and relative files.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';

const VERSION = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
/**
 * The closed set of `status` values. `review`: a versioned text held for counsel and the owner, never
 * built (no page, no permalink, no alias, no redirect, no list); only the user moves it on (D478).
 */
export const STATUSES = ['draft', 'published', 'review'];

/**
 * Whether a legal file is part of the build: `draft` (its permalink, noindex) and `published` only.
 * Anything else (review, or a value frontOf would refuse) is never built.
 */
export function isBuilt(front) {
  return front?.status === 'draft' || front?.status === 'published';
}
const SINGLE_QUOTED = /^'((?:[^']|'')*)'(?:\s+#.*)?$/;
const DOUBLE_QUOTED = /^"([^"\\]*)"(?:\s+#.*)?$/;

/** The value of a `key: value` line: single-quoted, double-quoted (no escapes) or plain. */
function scalar(raw, where) {
  const value = raw.trim();
  let m = SINGLE_QUOTED.exec(value);
  if (m) return m[1].replaceAll("''", "'");
  m = DOUBLE_QUOTED.exec(value);
  if (m) return m[1];
  if (/^['"]/.test(value)) throw new Error(`${where}: unsupported quoting in ${value}`);
  return value.replace(/\s+#.*$/, '');
}

/**
 * `status` and `version` from the `---` block at the top of an MDX file. Throws when the block is
 * missing or unclosed, a key repeats, or `status` is not draft, published or review; never guesses.
 * @returns {{ status: 'draft' | 'published' | 'review', version?: string }}
 */
export function frontOf(file) {
  const lines = readFileSync(file, 'utf8')
    .replace(/^\uFEFF/, '')
    .split(/\r?\n/);
  if (lines[0] !== '---') throw new Error(`${file}: front matter must start on the first line with ---`);
  const end = lines.indexOf('---', 1);
  if (end < 0) throw new Error(`${file}: front matter is not closed by ---`);
  const found = {};
  for (const line of lines.slice(1, end)) {
    const m = /^(status|version):(?:[ \t]+(.*))?$/.exec(line);
    if (!m) continue;
    if (m[1] in found) throw new Error(`${file}: front matter repeats \`${m[1]}\``);
    found[m[1]] = scalar(m[2] ?? '', `${file}: ${m[1]}`);
  }
  if (!STATUSES.includes(found.status)) {
    throw new Error(`${file}: front matter needs \`status\` to be draft, published or review`);
  }
  return found;
}

const front = frontOf;

function versionOf(file, data) {
  if (typeof data.version !== 'string' || !VERSION.test(data.version)) {
    throw new Error(`${file}: front matter needs a quoted \`version\` (a safe path segment)`);
  }
  return data.version;
}

/** @returns {{ served: string[], published: string[] }} */
export function readGermanPaths(webRoot) {
  const legal = join(webRoot, 'content/legal/de');
  const served = ['', '/about', '/beta'];
  const published = [...served];
  const entries = readdirSync(legal, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name));
  for (const entry of entries) {
    const name = entry.name;
    if (entry.isFile() && name.endsWith('.mdx')) {
      const doc = name.slice(0, -4);
      const file = join(legal, name);
      const data = front(file);
      if (!isBuilt(data)) throw new Error(`${file}: \`status: ${data.status}\` is for versioned texts only`);
      const permalink = `/${doc}/${versionOf(file, data)}`;
      served.push(permalink);
      if (data.status === 'published') {
        served.push(`/${doc}`);
        published.push(permalink, `/${doc}`);
      }
    } else if (entry.isDirectory()) {
      // Newest first, like versionsOf(): the alias shows the first built version. A text in review is
      // skipped entirely: no permalink, and it is never the version an alias shows.
      const versions = readdirSync(join(legal, name))
        .filter((file) => file.endsWith('.mdx'))
        .map((file) => file.slice(0, -4))
        .sort()
        .reverse()
        .map((version) => ({ version, data: front(join(legal, name, `${version}.mdx`)) }))
        .filter(({ data }) => isBuilt(data));
      versions.forEach(({ version, data }, index) => {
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
