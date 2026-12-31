// The privacy policy version: the English policy in force (content/legal/en/privacy/<version>.mdx)
// against PRIVACY_POLICY_VERSION, which consent is recorded against, in
// this repository's deploy/run/config.env (the published version: Cloud Run's api and ingest get
// it from there) and in the local stack's docker-compose.yml, which must agree.
// content/legal/privacy-versions.json lists every version anyone may have consented to, oldest
// first, the current one last: those pages must never disappear.
// Node built-ins only: CI runs the check without `npm ci`.
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { frontOf } from './german-paths.mjs';

export const LOCALES = ['en'];
/** The published version's file, from the repository root. */
export const RUN_CONFIG = 'deploy/run/config.env';
/** The local stack, from the repository root: every PRIVACY_POLICY_VERSION in it must agree. */
export const COMPOSE = 'docker-compose.yml';
const PAGE = /^\d{4}-\d{2}-\d{2}\.mdx$/;

/** Newest published English privacy version, or newest file for other locales. */
export function sitePolicyVersion(root, locale = 'en') {
  const dir = join(root, 'content/legal', locale, 'privacy');
  if (!existsSync(dir)) return null;
  const versions = readdirSync(dir)
    .filter((f) => PAGE.test(f) && (locale !== 'en' || pageStatus(join(dir, f)) === 'published'))
    .map((f) => f.slice(0, -4))
    .sort();
  return versions.at(-1) ?? null;
}

/**
 * PRIVACY_POLICY_VERSION from an env file (deploy/run/config.env: KEY=value, one per line, no
 * quotes, spaces or inline comments). The line has exactly one shape,
 * `PRIVACY_POLICY_VERSION=YYYY-MM-DD`: a quote, a space or an inline comment would be part of the
 * value, so any other line that starts with the key is a problem, not a miss.
 * Lines that start with `#` are comments and never match.
 * @param {string} text
 * @returns {{version: string | null, problem?: string}}
 */
export function versionFromEnvFile(text) {
  const lines = text.split(/\r?\n/).filter((l) => /^\s*PRIVACY_POLICY_VERSION(?!\w)/.test(l));
  if (lines.length === 0) return { version: null };
  if (lines.length > 1) return { version: null, problem: 'PRIVACY_POLICY_VERSION is set more than once' };
  const m = lines[0].match(/^PRIVACY_POLICY_VERSION=(\d{4}-\d{2}-\d{2})$/);
  if (!m) {
    return {
      version: null,
      problem: `"${lines[0]}" is not exactly PRIVACY_POLICY_VERSION=YYYY-MM-DD (no quotes, spaces or comment on the line: they would be part of the value)`,
    };
  }
  if (!isCalendarDate(m[1])) {
    return { version: null, problem: `${m[1]} is not a calendar date (the services refuse it at start-up)` };
  }
  return { version: m[1] };
}

/** YYYY-MM-DD that exists in the calendar (2026-11-31 does not; Go refuses it). */
export function isCalendarDate(v) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(v)) return false;
  const d = new Date(`${v}T00:00:00Z`);
  return !Number.isNaN(d.getTime()) && d.toISOString().slice(0, 10) === v;
}

/**
 * The published platform version: PRIVACY_POLICY_VERSION in deploy/run/config.env of the
 * repository at `repoRoot`, set exactly once. The merge deploys it with the services and the site
 * (deploy.yml); whether a change may go into force is checked elsewhere
 * (scripts/check_policy_in_force.sh).
 * @param {string} repoRoot
 * @returns {{version: string | null, source: string, problem?: string}}
 */
export function platformPolicyVersion(repoRoot) {
  const source = join(repoRoot, RUN_CONFIG);
  if (!existsSync(source)) return { version: null, source, problem: `${RUN_CONFIG}: file not found` };
  const { version, problem } = versionFromEnvFile(readFileSync(source, 'utf8'));
  if (!version) {
    return {
      version: null,
      source,
      problem: `${RUN_CONFIG}: ${problem ?? 'PRIVACY_POLICY_VERSION not found'}`,
    };
  }
  return { version, source };
}

/** The versions listed in content/legal/privacy-versions.json, or null when it is unusable. */
export function consentedVersions(siteRoot) {
  const path = join(siteRoot, 'content/legal/privacy-versions.json');
  try {
    const list = JSON.parse(readFileSync(path, 'utf8'));
    const ok =
      Array.isArray(list) && list.length > 0 && list.every((v) => typeof v === 'string' && isCalendarDate(v));
    return ok ? list : null;
  } catch {
    return null;
  }
}

/** The `status:` of a legal page's front matter (draft, published or review), or null when it has none valid. */
function pageStatus(file) {
  try {
    return frontOf(file).status;
  } catch {
    return null;
  }
}

/**
 * Everything that has to hold for consent to point at a page that exists.
 * @param {{siteRoot: string, repoRoot: string}} dirs web/ and the repository root
 * @returns {{version: string | null, source: string, problems: string[], warnings: string[]}}
 */
export function checkPolicy({ siteRoot, repoRoot }) {
  const platform = platformPolicyVersion(repoRoot);
  const problems = [];
  const warnings = [];
  if (!platform.version) {
    problems.push(`can't read the platform's version: ${platform.problem} (searched ${platform.source}).`);
    return { version: null, source: platform.source, problems, warnings };
  }
  const version = platform.version;

  const listed = consentedVersions(siteRoot);
  if (!listed) {
    problems.push(
      `content/legal/privacy-versions.json is missing or not a non-empty list of valid YYYY-MM-DD dates (searched ${siteRoot}).`,
    );
  } else if (listed.at(-1) !== version) {
    problems.push(
      `PRIVACY_POLICY_VERSION is ${version}, the last entry of content/legal/privacy-versions.json is ${listed.at(-1)}: add the new version to the list in the same PR.`,
    );
  }

  for (const locale of LOCALES) {
    const dir = join(siteRoot, 'content/legal', locale, 'privacy');
    // Only *.mdx pages count; dotfiles (.DS_Store) and other files are not pages.
    const names = existsSync(dir)
      ? readdirSync(dir).filter((f) => f.endsWith('.mdx') && !f.startsWith('.'))
      : [];
    for (const name of names.filter((f) => !PAGE.test(f))) {
      problems.push(`content/legal/${locale}/privacy/${name}: privacy pages must be named YYYY-MM-DD.mdx.`);
    }
    for (const v of new Set([...(listed ?? []), version])) {
      if (!names.includes(`${v}.mdx`)) {
        const why = v === version ? 'PRIVACY_POLICY_VERSION' : 'a version people may have consented to';
        problems.push(`content/legal/${locale}/privacy/${v}.mdx is missing: ${v} is ${why}.`);
      }
    }
    const newest = sitePolicyVersion(siteRoot, locale);
    if (newest && newest !== version) {
      problems.push(
        `the newest published ${locale} privacy policy is ${newest}, PRIVACY_POLICY_VERSION is ${version}: change both in the same PR.`,
      );
    }
    const page = join(dir, `${version}.mdx`);
    if (existsSync(page) && pageStatus(page) !== 'published') {
      problems.push(`the ${locale} privacy policy ${version} needs status: published to be in force.`);
    }
    // A newer page is not in force: draft (its permalink, noindex) or review (not built, D478). The
    // status set is closed: anything else, or no status, makes pageStatus null.
    for (const name of names) {
      if (PAGE.test(name) && name.slice(0, -4) > version && pageStatus(join(dir, name)) === null) {
        problems.push(`content/legal/${locale}/privacy/${name}: a newer page needs status: draft or review.`);
      }
    }
  }

  // The local stack: when it sets the version (once per service), every one must be this one.
  const compose = join(repoRoot, COMPOSE);
  if (existsSync(compose)) {
    const text = readFileSync(compose, 'utf8');
    const others = [...text.matchAll(/^\s*PRIVACY_POLICY_VERSION:\s*["']?([^"'\s#]+)["']?/gm)]
      .map((m) => m[1])
      .filter((v) => v !== version);
    if (others.length) {
      problems.push(
        `${COMPOSE} (local stack) has PRIVACY_POLICY_VERSION ${others[0]}, ${RUN_CONFIG} ${version}: update it with the version.`,
      );
    }
  }
  return { version, source: platform.source, problems, warnings };
}
