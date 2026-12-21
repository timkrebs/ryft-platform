// Render the committed preview cards from the same runner crop (Pexels 10168171) and
// Direction wordmark as the landing. Run npm run og:direction after either changes.
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';
import { WORDMARK_PATHS } from '../src/components/direction/wordmark-paths.ts';
import photos from '../config/direction-landing.json' with { type: 'json' };
import tokens from '../src/styles/tokens.json' with { type: 'json' };

const width = 1440;
if (!photos.dawn.widths.includes(width)) throw new Error('Missing 1440px dawn derivative');
const runner = readFileSync(`public/studio/dawn-${width}.webp`).toString('base64');
const type = readFileSync('src/styles/direction-type.css', 'utf8');
const colors = tokens.direction.colors;
const cards = {
  en: ['How hard', 'today?', 'Training, sleep and recovery'],
  de: ['Wie viel geht', 'heute?', 'Training, Schlaf und Erholung'],
};
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  for (const [locale, [first, second, caption]] of Object.entries(cards)) {
    await page.setContent(`<!doctype html><html lang="${locale}"><meta charset="utf-8">
 <style>
 ${type}
 body {margin:0;overflow:hidden;background:${colors.carbon};color:${colors.pure};font-family:var(--direction-type-family)}
 main {position:relative;z-index:1;display:flex;flex-direction:column;justify-content:space-between;width:544px;height:510px;margin:60px 64px}
 h1 {margin:0;font:600 106px/.98 var(--direction-type-family);letter-spacing:var(--direction-type-display-tracking);white-space:nowrap}
 :lang(de) h1 {font-size:88px}
 em {display:block;font:italic 400 126px/.95 Georgia,'Times New Roman',serif;letter-spacing:-.04em}
 p {margin:0;color:${colors.volt};font-size:26px;font-weight:var(--direction-type-button-weight);letter-spacing:var(--direction-type-h2-tracking)}
 /* Preserve the road texture behind the title and the complete stride at x=58%. */
 img {position:absolute;top:-124px;left:0;width:100%;height:auto}
 body::after {content:"";position:absolute;inset:0;background:linear-gradient(90deg,rgba(0,0,0,.68),rgba(0,0,0,.54) 36%,transparent 55%)}
 </style>
 <main>
 <svg viewBox="0 0 88 21" width="136" fill="currentColor">${WORDMARK_PATHS.map((d) => `<path d="${d}"/>`).join('')}</svg>
 <h1>${first}<em>${second}</em></h1>
 <p>${caption}</p>
 </main>
 <img src="data:image/webp;base64,${runner}" alt=""></html>`);
    await page.locator('img').evaluate((img) => img.decode());
    if (
      await page
        .locator('main')
        .evaluate(
          (el) =>
            el.getBoundingClientRect().right > 610 ||
            Array.from(el.children).some((child) => child.scrollWidth > child.clientWidth),
        )
    )
      throw new Error('Card overflow: ' + locale);
    await page.screenshot({ path: 'public/og/direction-' + locale + '.png' });
  }
} finally {
  await browser.close();
}
