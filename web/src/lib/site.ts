// Site-wide constants. Values from the environment are read at build time and baked
// into the static HTML (docs/README → "Build-time settings").

export const SITE_URL = 'https://legal.ryftlab.de';
export const PUBLISHER_ID = absoluteUrl('/about#company');
export const SITE_NAME = 'ryft';

/** The public TestFlight link. While unset, every "Open in TestFlight" button is hidden. */
export const TESTFLIGHT_URL = clean(process.env.NEXT_PUBLIC_TESTFLIGHT_URL);

/**
 * Whether the beta pages show the launch content (join steps, Apple Health steps, consent, the
 * TestFlight button) instead of the pre-launch text: only when the switch is exactly "1" AND a
 * TestFlight link is set (web D27, #312 r1). Either alone keeps the pre-launch page.
 */
export function isBetaOpen(
  open: string | null | undefined,
  testflightUrl: string | null | undefined,
): boolean {
  return open === '1' && Boolean(testflightUrl);
}

/** The repository variable `BETA_OPEN` and `TESTFLIGHT_URL`, as built. */
export const BETA_OPEN = isBetaOpen(process.env.NEXT_PUBLIC_BETA_OPEN, TESTFLIGHT_URL);

// The separate launch notice stays off by default. A live beta always takes precedence.
export const WAITLIST_OPEN = process.env.NEXT_PUBLIC_WAITLIST_OPEN === '1' && !BETA_OPEN;

/**
 * The build-time support address for contact links. The beta pages use the address
 * from the legal content when it is unset.
 */
export const SUPPORT_EMAIL = clean(process.env.NEXT_PUBLIC_SUPPORT_EMAIL);

/** The year in the footer: the build's year. */
export const BUILD_YEAR = new Date().getUTCFullYear();

function clean(value: string | undefined): string | null {
  const v = value?.trim();
  return v ? v : null;
}

/** `https://legal.ryftlab.de/…` for a site path; the home page keeps its slash. */
export function absoluteUrl(path: string): string {
  return path === '/' ? `${SITE_URL}/` : `${SITE_URL}${path}`;
}
