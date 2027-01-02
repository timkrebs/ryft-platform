// Legal documents in content/legal/<locale>/: privacy and terms are versioned
// (<doc>/<version>.mdx, every built version is served at /<doc>/<version>), the other
// documents are single files (<doc>.mdx). A version with `status: review` is not built at all:
// no page, no permalink, not in any list, never the version an alias shows (D478).
import { existsSync } from 'node:fs';
import path from 'node:path';
import { frontOf, isBuilt } from '../../scripts/lib/german-paths.mjs';
import { CONTENT_DIR, listMdx, loadMdx } from './content';
import type { Locale } from './i18n';

export const VERSIONED = ['privacy', 'terms'] as const;
export const SINGLE = ['impressum', 'support', 'website-privacy'] as const;
export type VersionedDoc = (typeof VERSIONED)[number];
export type LegalDoc = VersionedDoc | (typeof SINGLE)[number];

export type LegalFrontMatter = {
  title: string;
  /** The current published privacy version equals the platform's PRIVACY_POLICY_VERSION. */
  version: string;
  /** ISO date the version took effect; null while it's a draft. */
  effective: string | null;
  /**
   * Only the user flips draft → published, after review. `review`: held for counsel and the owner,
   * never built (versioned documents only); only the user moves it to draft or published.
   */
  status: 'draft' | 'published' | 'review';
  /** Text that belongs next to the version (privacy: that the app asks for consent to it). */
  versionNote?: string;
  /** The draft's own note, shown in the banner while status is draft. */
  draftNote?: string;
  /** The platform draft this was ported from; tests compare the text while it is set. */
  portedFrom?: string;
};

/** A page is a draft (banner, noindex) unless the user has set `status: published`. */
export function isDraft(front: Pick<LegalFrontMatter, 'status'>): boolean {
  return front.status !== 'published';
}

export function isVersioned(doc: LegalDoc): doc is VersionedDoc {
  return (VERSIONED as readonly string[]).includes(doc);
}

/** The strict front matter of a legal file: throws on a status outside the closed set. */
function statusOf(rel: string): string {
  return frontOf(path.join(CONTENT_DIR, rel)).status;
}

/** Built versions of a versioned document (draft or published, never review), newest first. */
export async function versionsOf(locale: Locale, doc: VersionedDoc): Promise<string[]> {
  const dir = `legal/${locale}/${doc}`;
  return (await listMdx(dir)).filter((version) => isBuilt({ status: statusOf(`${dir}/${version}.mdx`) }));
}

export async function publishedVersionsOf(locale: Locale, doc: VersionedDoc): Promise<string[]> {
  const versions = await versionsOf(locale, doc);
  return versions.filter((version) => statusOf(`legal/${locale}/${doc}/${version}.mdx`) === 'published');
}

export async function currentVersionOf(locale: Locale, doc: VersionedDoc): Promise<string> {
  const versions =
    locale === 'en' && doc === 'privacy'
      ? await publishedVersionsOf(locale, doc)
      : await versionsOf(locale, doc);
  const current = versions[0];
  if (!current) throw new Error(`legal/${locale}/${doc} has no version for its alias`);
  return current;
}

export async function loadLegal(locale: Locale, doc: LegalDoc, version?: string) {
  if (!isVersioned(doc)) {
    const single = `legal/${locale}/${doc}.mdx`;
    const status = statusOf(single);
    if (!isBuilt({ status })) throw new Error(`${single}: status ${status} is for versioned texts only`);
    const loaded = await loadMdx<LegalFrontMatter>(single);
    // A single document's permalink is its front matter's version (web D27, #312 r1).
    if (version !== undefined && version !== loaded.data.version) {
      throw new Error(`legal/${locale}/${doc}.mdx is version ${loaded.data.version}, not ${version}`);
    }
    return loaded;
  }
  const v = version ?? (await currentVersionOf(locale, doc));
  const rel = `legal/${locale}/${doc}/${v}.mdx`;
  if (!existsSync(path.join(CONTENT_DIR, rel))) throw new Error(`${rel} does not exist`);
  const status = statusOf(rel);
  if (!isBuilt({ status })) throw new Error(`${rel} is held in ${status} and is not built`);
  return loadMdx<LegalFrontMatter>(rel);
}

/** Static params for the versions available in this locale (a single document has its one). */
export async function versionParams(doc: LegalDoc, locale: Locale = 'en') {
  if (!isVersioned(doc)) return [{ version: (await loadLegal(locale, doc)).data.version }];
  return (await versionsOf(locale, doc)).map((version) => ({ version }));
}
