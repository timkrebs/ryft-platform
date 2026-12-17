// Regenerate committed derivatives from the owner's Pexels folder, outside the build.
// From web/: node scripts/direction-landing.mjs /path/to/ryft-web-bilder
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import sharp from 'sharp';
import photos from '../config/direction-landing.json' with { type: 'json' };

const root = process.argv[2];
if (!root) throw new Error('Supply the local ryft-web-bilder folder');
const output = join(import.meta.dirname, '../public/studio');
await mkdir(output, { recursive: true });
for (const [id, { source, widths, width, height, crop, quality, avifByWidth }] of Object.entries(photos)) {
  if (process.argv.length > 3 && !process.argv.slice(3).includes(id)) continue;
  const sourceImage = sharp(join(root, source)).autoOrient();
  if (crop) sourceImage.extract(crop);
  for (const w of widths) {
    // Same encoders as direction-images.mjs. Sharp strips metadata by default.
    const picture = sourceImage
      .clone()
      .resize(w, Math.round((w * height) / width), { withoutEnlargement: true });
    const base = join(output, id + '-' + w);
    await picture
      .clone()
      .avif({ quality: quality ?? 58, effort: 6, ...avifByWidth?.[w] })
      .toFile(base + '.avif');
    await picture.webp({ quality: quality ? 72 : 80, effort: 6 }).toFile(base + '.webp');
  }
}
