// From web/, run node scripts/about-og.mjs with Playwright's Chromium installed.
import { readFileSync } from 'node:fs';
import { chromium } from '@playwright/test';
import { WORDMARK_PATHS, WORDMARK_VIEWBOX } from '../src/components/direction/wordmark-paths.ts';
import tokens from '../src/styles/tokens.json' with { type: 'json' };

const runners = readFileSync('public/studio/about-runners-1440.webp').toString('base64');
const type = readFileSync('src/styles/direction-type.css', 'utf8');
const { carbon, pure, volt } = tokens.direction.colors;
const { width, height } = WORDMARK_VIEWBOX;
const paths = WORDMARK_PATHS.map((d) => `<path d="${d}"/>`).join('');

const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 1200, height: 630 }, offline: true });
  for (const [locale, label] of Object.entries({ en: 'About', de: 'Über' })) {
    await page.setContent(`<!doctype html><html lang="${locale}"><meta charset="utf-8">
      <style>
        ${type}
        body {margin:0;background:${carbon};color:${pure};overflow:hidden}
        /* Align the top edge of the About photo to keep both strides and their shadows. */
        img {position:absolute;inset:0;width:100%;height:auto}
        main {position:relative;display:grid;align-content:center;height:100vh;padding-left:76px;
              background:linear-gradient(90deg,rgba(0,0,0,.78),rgba(0,0,0,.56) 32%,transparent 56%)}
        h1 {margin:0;color:${volt};font:italic 400 94px/1 Georgia,'Times New Roman',serif;
            letter-spacing:var(--direction-type-display-tracking)}
        svg {display:block;margin-top:22px;color:${pure}}
      </style>
      <img src="data:image/webp;base64,${runners}" alt="">
      <main>
        <h1>${label} <svg viewBox="0 0 ${width} ${height}" width="396" fill="currentColor"
          aria-label="RYFT">${paths}</svg></h1>
      </main></html>`);
    await page.locator('img').evaluate((img) => img.decode());
    await page.screenshot({ path: `public/og/about-${locale}.png` });
  }
} finally {
  await browser.close();
}
