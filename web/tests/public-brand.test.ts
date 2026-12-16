import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';
import { rootMetadata } from '../src/lib/metadata';
import { SITE_NAME } from '../src/lib/site';

it('uses the lowercase wordmark and the pixel R for browser tabs', () => {
  expect(SITE_NAME).toBe('ryft');
  expect(rootMetadata('en').icons).toHaveProperty('icon.0.url', '/favicon.svg?v=pixel-r');
  expect(readFileSync('public/favicon.svg', 'utf8')).toContain('shape-rendering="crispEdges"');
});
