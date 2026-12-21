// The Content-Security-Policies for the site, from the inline scripts of the built pages.
// Separate policies, never combined in one response (two CSP headers intersect, and the marketing
// policy's connect-src 'none' would then win): the marketing one (optional beta form, D45) and the
// admin page's own (web D15). Served by Firebase Hosting through firebase.json (./hosting.mjs, web
// D19), the only place they are written (web D25).
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { cspHash, inlineScripts } from './html.mjs';

/** The admin page of the export: its script is hashed into its own policy only. */
export const ADMIN_PAGE = 'admin.html';

/**
 * The inline-script hashes of a built export (`out`): `hashes` from every page except the admin
 * page (the marketing policy, so the admin hash never enters it), `adminHashes` from the admin page
 * alone, and the counts the build logs. scripts/firebase-json.mjs takes them from here, and
 * tests/output.test.ts checks the built firebase.json against them.
 */
export function builtHashes(out) {
  const files = [...walk(out)].filter((f) => f.endsWith('.html'));
  const bodies = (list) => list.flatMap((f) => inlineScripts(readFileSync(f, 'utf8')).map((s) => s.body));
  const pages = files.filter((f) => relative(out, f) !== ADMIN_PAGE);
  const admin = files.filter((f) => relative(out, f) === ADMIN_PAGE);
  return {
    pages: pages.length,
    scripts: bodies(pages).length,
    hashes: hashesOf(bodies(pages)),
    adminPages: admin.length,
    adminHashes: hashesOf(bodies(admin)),
  };
}

function* walk(dir) {
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, e.name);
    if (e.isDirectory()) yield* walk(p);
    else yield p;
  }
}

export const SUBSCRIBE = 'https://api.ryftlab.de/waitlist/subscribe';

// Marketing remains script-free. Only the two collecting beta pages can POST (web D45).
export function policy(hashes, waitlist = false) {
  return [
    "default-src 'none'",
    `script-src ${hashes.length ? hashes.join(' ') : "'none'"}`,
    "style-src 'self'",
    "img-src 'self'",
    "font-src 'self'",
    "manifest-src 'self'",
    "connect-src 'none'",
    "base-uri 'none'",
    waitlist ? `form-action ${SUBSCRIBE}` : "form-action 'none'",
    "frame-ancestors 'none'",
    "require-trusted-types-for 'script'",
    'upgrade-insecure-requests',
  ].join('; ');
}

/** An https origin (scheme and host, optional port) and nothing else; returns it normalised. */
export function httpsOrigin(value, what) {
  if (/[*\s]/.test(value))
    throw new Error(`${what}: ${JSON.stringify(value)} must not contain wildcards or spaces`);
  let u;
  try {
    u = new URL(value);
  } catch {
    throw new Error(`${what}: ${JSON.stringify(value)} is not a URL`);
  }
  if (u.protocol !== 'https:' || u.origin !== value || u.username || u.password) {
    throw new Error(
      `${what}: ${JSON.stringify(value)} must be a bare https origin (no path, no trailing slash)`,
    );
  }
  return u.origin;
}

/**
 * The admin page's policy. Like the marketing one, but: connect-src is path-scoped to what the
 * page uses: the project's Auth API (`<supabase>/auth/v1/`) and the api's admin routes
 * (`<api>/v1/admin/`), so no PostgREST, no storage, no realtime and no user route (`/v1/me`)
 * is reachable from it; no 'self', no wss:. A source path ending in "/" is a prefix match.
 * img-src gains data: for the TOTP QR code (an SVG in an <img> runs no script), and Trusted
 * Types is 'none' (the page has no HTML sink). `config` is config/admin.json, the same file
 * the bundle is built from.
 */
export function adminPolicy(hashes, config) {
  const api = httpsOrigin(config.apiUrl, 'config/admin.json apiUrl');
  const supabase = httpsOrigin(config.supabaseUrl, 'config/admin.json supabaseUrl');
  return [
    "default-src 'none'",
    `script-src ${hashes.length ? hashes.join(' ') : "'none'"}`,
    "style-src 'self'",
    "img-src 'self' data:",
    "font-src 'self'",
    `connect-src ${supabase}/auth/v1/ ${api}/v1/admin/`,
    "base-uri 'none'",
    "form-action 'none'",
    "frame-ancestors 'none'",
    "require-trusted-types-for 'script'",
    "trusted-types 'none'",
    'upgrade-insecure-requests',
  ].join('; ');
}

/** Sorted, unique hashes of the inline script bodies across pages. */
export function hashesOf(bodies) {
  return [...new Set(bodies.map(cspHash))].sort();
}
