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
  { path: '/website-privacy' },
  { path: '/support' },
  { path: '/faq' },
  { path: '/licenses' },
  { path: '/styleguide' },
  { path: '/open' },
  { path: '/sticker' },
  { path: '/h/3f6c1a52-8a9e-4c1b-9d0e-2b7a4f1e9c33' },
  // The German home ('' = /de, web D38), /beta and every permalink.
  ...germanServed.map((path) => ({ path: `/de${path}` })),
];

export const ALL = PAGES.map((p) => p.path);
