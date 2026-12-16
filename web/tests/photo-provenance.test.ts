import { readdirSync, readFileSync } from 'node:fs';
import { expect, it } from 'vitest';

it('assigns every photo encoding to exactly one of the four originals', () => {
  const originals: Record<string, { files: string[] }> = JSON.parse(
    readFileSync('config/photo-provenance.json', 'utf8'),
  );
  expect(Object.keys(originals).sort()).toEqual(['cyclist', 'journal', 'runner', 'swimmer']);
  // These abstract wave graphics predate the photographs (c1a1a926).
  const graphics = new Set(['hero-drift.webp', 'hero-poster.webp', 'wave.webp']);
  const photos = readdirSync('public/art').filter(
    (name) => /\.(avif|webp|jpe?g|png)$/i.test(name) && !graphics.has(name),
  );
  expect(
    Object.values(originals)
      .flatMap((original) => original.files)
      .sort(),
  ).toEqual(photos.sort());
});
