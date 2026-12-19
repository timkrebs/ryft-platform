import { expect, it } from 'vitest';
import record from '../config/app-icon.json';
import { rootMetadata } from '../src/lib/metadata';
import { SITE_NAME } from '../src/lib/site';

const version = '?v=' + record.sha256.slice(0, 12);
const tabs = [16, 32, 48].map((size) => ({
  url: `/favicon-${size}.png${version}`,
  sizes: `${size}x${size}`,
  type: 'image/png',
}));
const touch = '/apple-touch-icon.png' + version;
const manifest = '/site.webmanifest' + version;

it.each(['en', 'de'] as const)('uses the app icon in %s browser and install metadata', (locale) => {
  expect(SITE_NAME).toBe('ryft');
  const metadata = rootMetadata(locale);
  expect(metadata.icons).toEqual({
    icon: tabs,
    apple: [{ url: touch, sizes: '180x180', type: 'image/png' }],
  });
  expect(metadata.manifest).toBe(manifest);
});
