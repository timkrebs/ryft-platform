import sharp from 'sharp';
import { expect, it } from 'vitest';

it('keeps both runners visible and localizes the About cards', async () => {
  const runners = { left: 680, top: 0, width: 420, height: 520 };
  const source = await sharp('public/studio/about-runners-1440.webp')
    .resize(1200, 800)
    .extract(runners)
    .raw()
    .toBuffer();

  const labels = [];
  for (const locale of ['en', 'de']) {
    const card = sharp(`public/og/about-${locale}.png`);
    expect(await card.metadata()).toMatchObject({ format: 'png', width: 1200, height: 630 });

    // Allow Chromium and sharp to resample the unshaded part of the photograph differently.
    const pixels = await card.clone().extract(runners).raw().toBuffer();
    let error = 0;
    for (let i = 0; i < source.length; i++) error += Math.abs(source[i] - pixels[i]);
    expect(error / source.length).toBeLessThan(8);

    labels.push(await card.extract({ left: 48, top: 140, width: 440, height: 160 }).png().toBuffer());
  }
  expect(labels[0].equals(labels[1])).toBe(false);
});
