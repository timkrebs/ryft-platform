import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import matter from 'gray-matter';

test('public pages keep the paper palette under a dark system setting without storing a preference', async ({
  page,
  context,
}) => {
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.goto('/science');
  const html = page.locator('html');
  await expect(html).not.toHaveAttribute('data-theme', /./);
  expect(await html.evaluate((e) => getComputedStyle(e).colorScheme)).toBe('light');
  await expect(page.locator('main')).toHaveCSS('background-color', 'rgb(255, 255, 255)');
  const themeColor = page.locator('meta[name="theme-color"]');
  await expect(themeColor).toHaveCount(1);
  await expect(themeColor).toHaveAttribute('content', 'white');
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
  await page.getByRole('contentinfo').getByRole('link', { name: 'FAQ', exact: true }).click();
  await expect(page).toHaveURL(/\/faq$/);
  const first = page.locator('.question-list details').first();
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
// Legal view decides it. A versioned document's root URL shows its newest published version, or its
// newest version while none is published (web D29); every version keeps its permalink.
const LEGAL_DIR = join(process.cwd(), 'content', 'legal'); // Playwright runs from web/
const LEGAL_DOCS = ['privacy', 'terms', 'impressum', 'support'];

type Status = 'draft' | 'published';

function statusOf(file: string): Status {
  const status = matter(readFileSync(file, 'utf8')).data.status;
  if (status !== 'draft' && status !== 'published') throw new Error(`${file}: bad status`);
  return status;
}

/** Each URL of a legal document with its status: the root URL, then every version permalink. */
function legalPages(doc: string): [string, Status][] {
  const single = join(LEGAL_DIR, 'en', `${doc}.mdx`);
  if (existsSync(single)) return [[`/${doc}`, statusOf(single)]];
  const files = readdirSync(join(LEGAL_DIR, 'en', doc)).filter((f) => f.endsWith('.mdx'));
  const versions = files.sort().reverse();
  const pages = versions.map((f): [string, Status] => {
    const path = `/${doc}/${f.replace(/\.mdx$/, '')}`;
    return [path, statusOf(join(LEGAL_DIR, 'en', doc, f))];
  });
  const published = pages.some(([, status]) => status === 'published');
  return [[`/${doc}`, published ? 'published' : pages[0]![1]], ...pages];
}

test('the draft banner shows on every legal draft and on no published page', async ({ page }) => {
  for (const doc of LEGAL_DOCS) {
    for (const [path, status] of legalPages(doc)) {
      await page.goto(path);
      const text = page.getByText('Draft — not yet in force');
      if (status === 'draft') await expect(text, `${path} is a draft`).toBeVisible();
      else await expect(text, `${path} is published`).toHaveCount(0);
    }
  }
  // Whether the site has a draft left does not matter here: the draft rule itself is pinned
  // by fixtures in tests/draft.test.ts.
});

test('landing navigation, score formulas and setup disclosures work without scripts', async ({
  browser,
  baseURL,
}, info) => {
  const context = await browser.newContext({
    baseURL,
    javaScriptEnabled: false,
    viewport: info.project.use.viewport,
  });
  try {
    const page = await context.newPage();
    await page.goto('/');
    const menu = page.getByLabel('Navigation menu', { exact: true });
    if (await menu.isVisible()) await menu.click();
    await page.locator('header a[href="#scores"]:visible').click();
    await expect(page).toHaveURL(/#scores$/);
    const score = page.getByRole('group', { name: 'Choose a daily score' });
    await score.getByRole('radio', { name: 'Recovery', exact: true }).check();
    await page.getByRole('link', { name: 'See the formula for Recovery' }).click();
    await expect(page.locator('#recovery')).toBeVisible();
    await page.goto('/#how');
    const steps = page.locator('#how details');
    await steps.nth(0).locator('summary').click();
    await expect(steps.nth(0)).toHaveAttribute('open', '');
    await steps.nth(1).locator('summary').click();
    await expect(steps.nth(0)).not.toHaveAttribute('open', '');
    await expect(steps.nth(1)).toHaveAttribute('open', '');
  } finally {
    await context.close();
  }
});
