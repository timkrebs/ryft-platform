import { germanServed } from '../scripts/lib/hosting.mjs';

// Every page of the site.
export const PAGES: { path: string }[] = [
  { path: '/' },
  { path: '/science' },
  { path: '/beta' },
  { path: '/privacy' },
  { path: '/privacy/2026-10-20' },
  { path: '/terms' },
  { path: '/terms/2026-10-20' },
  { path: '/impressum' },
  { path: '/support' },
  { path: '/licenses' },
  { path: '/styleguide' },
  { path: '/open' },
  ...germanServed.map((path) => ({ path: `/de${path}` })),
];

export const ALL = PAGES.map((p) => p.path);
