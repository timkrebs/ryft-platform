import { expect, it } from 'vitest';
import record from '../config/app-icon.json';
import { rootMetadata } from '../src/lib/metadata';
import { SITE_NAME } from '../src/lib/site';

// The ?v= is the icon files' hash (config/app-icon.json `version`), so a new icon replaces the cached one.
const version = '?v=' + record.version;
const tabs = [
  ...[16, 32, 48].map((size) => ({
    url: `/favicon-${size}.png${version}`,
    sizes: `${size}x${size}`,
    type: 'image/png',
  })),
  { url: `/favicon.svg${version}`, sizes: 'any', type: 'image/svg+xml' },
];
const touch = '/apple-touch-icon.png' + version;
const manifest = '/site.webmanifest' + version;

it.each(['en', 'de'] as const)('links the tab, touch and install icons in %s metadata', (locale) => {
  expect(SITE_NAME).toBe('ryft');
  const metadata = rootMetadata(locale);
  expect(metadata.icons).toEqual({
    icon: tabs,
    apple: [{ url: touch, sizes: '180x180', type: 'image/png' }],
  });
  expect(metadata.manifest).toBe(manifest);
});
