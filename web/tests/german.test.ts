import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';
import config from '../config/admin.json';
import { frontOf, readGermanPaths } from '../scripts/lib/german-paths.mjs';
import { firebaseJson, germanPublished, germanServed, jsRegExp } from '../scripts/lib/hosting.mjs';
import { linker, localePath, pairedLocale } from '../src/lib/i18n';

// Which German pages are served and linked (web D27, #312 r1): /about and /beta always; a permalink
// /<doc>/<version> always served and linked once its file is published; an alias /<doc> served and
// linked only when the file of the version it shows is published. Fixture front matter stands in
// for the owner flipping `status`.

const roots: string[] = [];
afterAll(() => {
  for (const root of roots) rmSync(root, { recursive: true, force: true });
});

type Status = 'draft' | 'published';

/** A content/legal/de tree: the statuses of privacy (two versions), terms, impressum and support. */
function fixture(status: {
  privacyNew: Status;
  privacyOld?: Status;
  terms: Status;
  impressum: Status;
  support: Status;
}): string {
  const root = mkdtempSync(join(tmpdir(), 'ryft-german-'));
  roots.push(root);
  const write = (rel: string, version: string, state: Status) => {
    const file = join(root, 'content/legal/de', rel);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(
      file,
      `---\ntitle: "T"\nversion: '${version}'\neffective: null\nstatus: ${state}\n---\n\nText.\n`,
    );
  };
  write('privacy/2026-12-01.mdx', '2026-12-01', status.privacyNew);
  if (status.privacyOld) write('privacy/2026-11-28.mdx', '2026-11-28', status.privacyOld);
  write('terms/2026-11-26.mdx', '2026-11-26', status.terms);
  write('impressum.mdx', '2026-11-27', status.impressum);
  write('support.mdx', '2026-11-26', status.support);
  return root;
}

const ALL_DRAFT = { privacyNew: 'draft', terms: 'draft', impressum: 'draft', support: 'draft' } as const;

describe('readGermanPaths', () => {
  it('serves the home, /about, /beta and every permalink, and no alias, while every text is a draft', () => {
    const { served, published } = readGermanPaths(fixture(ALL_DRAFT));
    // '' is the German home, /de itself (web D38).
    expect(published).toEqual(['', '/about', '/beta']);
    expect([...served].sort()).toEqual([
      '',
      '/about',
      '/beta',
      '/impressum/2026-11-27',
      '/privacy/2026-12-01',
      '/support/2026-11-26',
      '/terms/2026-11-26',
    ]);
  });

  it('flipping one page to published serves and links its alias and permalink, and only those', () => {
    const { served, published } = readGermanPaths(fixture({ ...ALL_DRAFT, impressum: 'published' }));
    expect(published.sort()).toEqual(['', '/about', '/beta', '/impressum', '/impressum/2026-11-27']);
    expect(served).toContain('/impressum');
    for (const other of ['/privacy', '/terms', '/support']) expect(served).not.toContain(other);
    // The permalinks stay served, published or not.
    for (const p of ['/privacy/2026-12-01', '/terms/2026-11-26', '/support/2026-11-26']) {
      expect(served).toContain(p);
      expect(published).not.toContain(p);
    }
  });

  it('shows the alias of privacy and terms only when their newest German file is published', () => {
    const olderOnly = readGermanPaths(
      fixture({ ...ALL_DRAFT, privacyNew: 'draft', privacyOld: 'published' }),
    );
    expect(olderOnly.served).not.toContain('/privacy');
    expect(olderOnly.published).toContain('/privacy/2026-11-28');
    const newest = readGermanPaths(fixture({ ...ALL_DRAFT, privacyNew: 'published', privacyOld: 'draft' }));
    expect(newest.served).toContain('/privacy');
    expect(newest.published).toEqual(expect.arrayContaining(['/privacy', '/privacy/2026-12-01']));
    expect(newest.published).not.toContain('/privacy/2026-11-28');
  });

  it('refuses a document without a version for its permalink', () => {
    const root = fixture(ALL_DRAFT);
    writeFileSync(join(root, 'content/legal/de/support.mdx'), '---\ntitle: "T"\nstatus: draft\n---\n');
    expect(() => readGermanPaths(root)).toThrow(/version/);
  });
});

describe('what Hosting does with it', () => {
  const redirect = (served: string[]) => {
    const json = firebaseJson({ hashes: [], adminHashes: ["'sha256-YWRtaW4='"], config, served });
    // The rule that sends /de/<path> to English (after the trailing-slash and the two /preview rules).
    return jsRegExp(json.hosting.redirects.find((r) => r.regex?.startsWith('^/de/'))!.regex!);
  };

  it('301s a draft alias to English and serves its permalink; publishing serves the alias', () => {
    const draft = redirect(readGermanPaths(fixture(ALL_DRAFT)).served);
    for (const alias of ['/de/privacy', '/de/terms', '/de/impressum', '/de/support']) {
      expect(draft.test(alias), alias).toBe(true);
    }
    for (const permalink of [
      '/de/privacy/2026-12-01',
      '/de/terms/2026-11-26',
      '/de/impressum/2026-11-27',
      '/de/support/2026-11-26',
      '/de/about',
      '/de/beta',
    ]) {
      expect(draft.test(permalink), permalink).toBe(false);
    }
    const flipped = redirect(readGermanPaths(fixture({ ...ALL_DRAFT, terms: 'published' })).served);
    expect(flipped.test('/de/terms')).toBe(false);
    expect(flipped.test('/de/privacy')).toBe(true);
  });
});

describe('what links to it', () => {
  it('links no draft: English instead, no "Deutsch" link, content links rewritten', () => {
    const { localePath, pairedLocale, germanHref } = linker(
      new Set(readGermanPaths(fixture(ALL_DRAFT)).published),
    );
    for (const p of ['/privacy', '/terms', '/impressum', '/support', '/privacy/2026-12-01']) {
      expect(localePath('de', p), p).toBe(p);
      expect(pairedLocale('en', p), p).toBeUndefined();
      expect(pairedLocale('de', p), p).toBe('en');
    }
    expect(localePath('de', '/about')).toBe('/de/about');
    expect(germanHref('/de/about#partnerships')).toBe('/de/about#partnerships');
    expect(pairedLocale('en', '/about')).toBe('de');
    expect(localePath('de', '/beta')).toBe('/de/beta');
    expect(pairedLocale('en', '/beta')).toBe('de');
    expect(germanHref('/de/impressum')).toBe('/impressum');
    expect(germanHref('/de/privacy#sec')).toBe('/privacy#sec');
    expect(germanHref('mailto:support@ryftlab.de')).toBe('mailto:support@ryftlab.de');
    expect(germanHref('/de/beta')).toBe('/de/beta');
  });

  it('links a page once its file is published', () => {
    const { localePath, pairedLocale, germanHref } = linker(
      new Set(readGermanPaths(fixture({ ...ALL_DRAFT, impressum: 'published' })).published),
    );
    expect(localePath('de', '/impressum')).toBe('/de/impressum');
    expect(localePath('de', '/impressum/2026-11-27')).toBe('/de/impressum/2026-11-27');
    expect(pairedLocale('en', '/impressum')).toBe('de');
    expect(germanHref('/de/impressum')).toBe('/de/impressum');
    expect(localePath('de', '/support')).toBe('/support');
    expect(pairedLocale('en', '/support')).toBeUndefined();
  });

  it('always serves the German website notice permalink and links both paths once published', () => {
    const { status, version } = frontOf('content/legal/de/website-privacy.mdx');
    const published = status === 'published';
    const alias = '/website-privacy';
    const permalink = `${alias}/${version}`;
    expect(germanServed).toContain(permalink);
    expect(germanServed.includes(alias)).toBe(published);
    for (const path of [alias, permalink]) {
      expect(germanPublished.includes(path), path).toBe(published);
      expect(pairedLocale('en', path), path).toBe(published ? 'de' : undefined);
      expect(localePath('de', path), path).toBe(published ? `/de${path}` : path);
    }
  });

  it('agrees with the content of the repository', () => {
    for (const p of ['/beta', '/privacy', '/terms', '/impressum', '/support', '/privacy/2026-12-01']) {
      expect(localePath('de', p) === `/de${p}`, p).toBe(germanPublished.includes(p));
      expect(pairedLocale('en', p) === 'de', p).toBe(germanPublished.includes(p));
    }
    // Everything published is served, and /beta is both.
    for (const p of germanPublished) expect(germanServed, p).toContain(p);
    expect(germanPublished).toContain('/beta');
  });
});
