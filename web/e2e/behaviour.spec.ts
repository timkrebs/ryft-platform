import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import matter from 'gray-matter';

// The background token, and as the browser reports it: "#0a0c0b" → "rgb(10, 12, 11)".
const TOKENS = JSON.parse(readFileSync(join(process.cwd(), 'src', 'styles', 'tokens.json'), 'utf8'));
const BACKGROUND_HEX: string = TOKENS.colors.background.dark;
const channels = [1, 3, 5].map((i) => Number.parseInt(BACKGROUND_HEX.slice(i, i + 2), 16));
const BACKGROUND = `rgb(${channels.join(', ')})`;

// Dark-only, like the app (web D20): a light system setting changes nothing, there is no switch,
// and nothing is stored.
test('the site stays dark under a light system setting, with no switch and nothing stored', async ({
  page,
  context,
}) => {
  await page.emulateMedia({ colorScheme: 'light' });
  await page.goto('/');
  const html = page.locator('html');
  await expect(html).not.toHaveAttribute('data-theme', /./);
  expect(await html.evaluate((e) => getComputedStyle(e).colorScheme)).toBe('dark');
  expect(await page.locator('body').evaluate((e) => getComputedStyle(e).backgroundColor)).toBe(BACKGROUND);
  const themeColor = page.locator('meta[name="theme-color"]');
  await expect(themeColor).toHaveCount(1);
  await expect(themeColor).toHaveAttribute('content', BACKGROUND_HEX);
  await expect(page.locator('[data-theme-switch], [data-theme-option]')).toHaveCount(0);
  await expect(page.locator('script')).toHaveCount(0);
  // The home page draws the app's screens itself (web D26): no capture to pick a dark variant of.
  await expect(page.locator('picture')).toHaveCount(0);
  expect(await page.evaluate(() => localStorage.length)).toBe(0);
  expect(await context.cookies()).toEqual([]);
});

test('the FAQ opens without JavaScript', async ({ browser }) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  await page.goto('/');
  const first = page.locator('#faq details').first();
  await first.locator('summary').click();
  await expect(first).toHaveAttribute('open', '');
  await context.close();
});

test('the site makes no third-party requests', async ({ page }) => {
  const foreign: string[] = [];
  page.on('request', (r) => {
    const url = new URL(r.url());
    if (!['localhost', '127.0.0.1'].includes(url.hostname) && url.protocol !== 'data:') foreign.push(r.url());
  });
  for (const path of ['/', '/science', '/privacy', '/licenses'])
    await page.goto(path, { waitUntil: 'networkidle' });
  expect(foreign).toEqual([]);
});

// Which legal pages are drafts comes from their front matter (`status`), as the site's
// Legal view decides it; a versioned document's root URL shows its newest version.
const LEGAL_DIR = join(process.cwd(), 'content', 'legal'); // Playwright runs from web/
const LEGAL_DOCS = ['privacy', 'terms', 'impressum', 'support'];

function legalStatus(doc: string): 'draft' | 'published' {
  let file = join(LEGAL_DIR, 'en', `${doc}.mdx`);
  if (!existsSync(file)) {
    const versions = readdirSync(join(LEGAL_DIR, 'en', doc)).filter((f) => f.endsWith('.mdx'));
    file = join(LEGAL_DIR, 'en', doc, versions.sort().reverse()[0]!);
  }
  const status = matter(readFileSync(file, 'utf8')).data.status;
  if (status !== 'draft' && status !== 'published') throw new Error(`${file}: bad status`);
  return status;
}

test('the draft banner shows on every legal draft and on no published page', async ({ page }) => {
  for (const doc of LEGAL_DOCS) {
    const status = legalStatus(doc);
    await page.goto(`/${doc}`);
    const text = page.getByText('Draft — not yet in force');
    if (status === 'draft') await expect(text, `${doc} is a draft`).toBeVisible();
    else await expect(text, `${doc} is published`).toHaveCount(0);
  }
  // Whether the site has a draft left does not matter here: the draft rule itself is pinned
  // by fixtures in tests/draft.test.ts.
});

test('the redesigned homepage controls work without JavaScript', async ({ browser, baseURL }, info) => {
  const context = await browser.newContext({
    baseURL,
    javaScriptEnabled: false,
    viewport: info.project.use.viewport,
  });
  const page = await context.newPage();
  try {
    await page.goto('/');
    const nav = page.getByRole('navigation', { name: 'Main', exact: true });
    const menu = page.getByText('Menu', { exact: true });
    if (await menu.isVisible()) {
      await menu.click();
    } else {
      const header = page.getByRole('banner');
      await expect(header.getByRole('link', { name: 'Join the beta' })).toHaveCSS('color', BACKGROUND);
      const brand = await header.getByRole('link', { name: 'RYFT, home' }).boundingBox();
      const scores = await nav.getByRole('link', { name: 'The scores' }).boundingBox();
      expect(brand!.x).toBeLessThan(scores!.x);
    }
    await expect(nav.getByRole('link', { name: 'The scores' })).toHaveAttribute('href', '#scores');
    await nav.getByRole('link', { name: 'The scores' }).click();
    await expect(page).toHaveURL(/#scores$/);

    await expect(page.getByRole('radio', { name: /^Readiness/ })).toBeChecked();
    await page.locator('label[for="score-choice-recovery"]').click();
    await expect(page.getByRole('radio', { name: /^Recovery/ })).toBeChecked();
    await expect(page.getByRole('link', { name: 'Recovery formula' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Readiness formula' })).toHaveCount(0);
    await page.getByRole('link', { name: 'Recovery formula' }).click();
    await expect(page).toHaveURL(/\/science#recovery$/);
    await expect(page.locator('#recovery')).toBeVisible();

    await page.goto('/#how');
    const steps = page.locator('#how details');
    await expect(steps.nth(0)).toHaveAttribute('open', '');
    await steps.nth(1).locator('summary').click();
    await expect(steps.nth(1)).toHaveAttribute('open', '');
    await expect(steps.nth(0)).not.toHaveAttribute('open');
    await expect(page.getByRole('link', { name: 'Join the beta' }).last()).toHaveAttribute('href', '/beta');
  } finally {
    await context.close();
  }
});

test('the Paper hero keeps its textured layers on both screen sizes and honors reduced motion', async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const paper = page.locator('[data-landing-paper]');
  const contours = paper.locator('[data-paper-contours]');
  await expect(contours).toBeVisible();

  const lightStyles = () =>
    paper.evaluate((element) =>
      ['::before', '::after'].map((layer) => {
        const style = getComputedStyle(element, layer);
        return { mask: style.maskImage, animation: style.animationName, transform: style.transform };
      }),
    );

  const still = await lightStyles();
  expect(still.map(({ animation }) => animation)).toEqual(['none', 'none']);
  for (const { mask } of still) expect(mask).toMatch(/#paper-grain/);
  await expect(contours).toHaveCSS('mask-image', /#paper-contours/);
  for (const asset of ['paper-grain', 'paper-contours']) {
    const path = `/art/${asset}.webp`;
    await expect(paper.locator(`mask#${asset} image`)).toHaveAttribute('href', path);
    expect((await page.request.get(path)).ok()).toBe(true);
  }

  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await expect
    .poll(async () => (await lightStyles()).map(({ animation }) => animation))
    .not.toContain('none');
  const animated = await lightStyles();
  expect(animated[0]?.animation).not.toEqual(animated[1]?.animation);
  await expect
    .poll(async () => (await lightStyles()).map(({ transform }) => transform))
    .not.toEqual(animated.map(({ transform }) => transform));
});
