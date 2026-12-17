// Render the committed preview cards from the same runner crop (Pexels 33995259) and
// Direction wordmark as the landing. Run npm run og:direction after either changes.
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';
import { WORDMARK_PATHS } from '../src/components/direction/wordmark-paths.ts';
import photos from '../config/direction-landing.json' with { type: 'json' };
import tokens from '../src/styles/tokens.json' with { type: 'json' };

const width = 1440;
if (!photos.stride.widths.includes(width)) throw new Error('Missing 1440px stride derivative');
const runner = readFileSync(`public/studio/stride-${width}.webp`).toString('base64');
const type = readFileSync('src/styles/direction-type.css', 'utf8');
const colors = tokens.direction.colors;
const cards = {
  en: ['Know when', 'to push.', 'Training, sleep and recovery'],
  de: ['Wann gibst', 'du alles?', 'Training, Schlaf und Erholung'],
};
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  for (const [locale, [first, second, caption]] of Object.entries(cards)) {
    await page.setContent(`<!doctype html><html lang="${locale}"><meta charset="utf-8">
 <style>
 ${type}
 body {margin:0;overflow:hidden;background:${colors.carbon};color:${colors.pure};font-family:var(--direction-type-family)}
 main {position:relative;z-index:1;display:flex;flex-direction:column;justify-content:space-between;width:482px;height:514px;margin:58px 64px}
 h1 {margin:0;font-size:96px;font-weight:var(--direction-type-display-weight);line-height:.96;letter-spacing:var(--direction-type-display-tracking);white-space:nowrap}
 p {margin:0;color:${colors.volt};font-size:30px;font-weight:var(--direction-type-button-weight);letter-spacing:var(--direction-type-h2-tracking)}
 /* Fade only the left edge of the photograph. The rear shoe starts at x=555. */
 img {position:absolute;top:0;left:394px;width:1260px;height:auto;mask-image:linear-gradient(90deg,transparent,${colors.carbon} 205px)}
 </style>
 <main>
 <svg viewBox="0 0 88 21" width="148" fill="currentColor">${WORDMARK_PATHS.map((d) => `<path d="${d}"/>`).join('')}</svg>
 <h1>${first}<br>${second}</h1>
 <p>${caption}</p>
 </main>
 <img src="data:image/webp;base64,${runner}" alt=""></html>`);
    await page.locator('img').evaluate((img) => img.decode());
    if (
      await page
        .locator('main')
        .evaluate(
          (el) =>
            el.getBoundingClientRect().right > 550 ||
            Array.from(el.children).some((child) => child.scrollWidth > child.clientWidth),
        )
    )
      throw new Error('Card overflow: ' + locale);
    await page.screenshot({ path: 'public/og/direction-' + locale + '.png' });
  }
} finally {
  await browser.close();
}
