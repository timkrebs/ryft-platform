import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import matter from 'gray-matter';

test('public pages keep the Direction light palette under a dark system setting without storing a preference', async ({
  page,
  context,
}) => {
  const tokens = JSON.parse(readFileSync(join(process.cwd(), 'src', 'styles', 'tokens.json'), 'utf8'));
  await page.emulateMedia({ colorScheme: 'dark' });
  await page.goto('/science');
  const html = page.locator('html');
  await expect(html).not.toHaveAttribute('data-theme', /./);
  expect(await html.evaluate((e) => getComputedStyle(e).colorScheme)).toBe('light');
  const themeColor = page.locator('meta[name="theme-color"]');
  await expect(themeColor).toHaveCount(1);
  await expect(themeColor).toHaveAttribute('content', tokens.direction.colors.cloud);
  await expect(page.locator('[data-theme-switch], [data-theme-option]')).toHaveCount(0);
  await expect(page.locator('script')).toHaveCount(0);
  expect(await page.evaluate(() => localStorage.length)).toBe(0);
  expect(await context.cookies()).toEqual([]);
});

test('the FAQ opens without JavaScript', async ({ browser }) => {
  // Still: the Direction FAQ items rise in on scroll (dp-rise), so a click mid-entrance can miss.
  const context = await browser.newContext({ javaScriptEnabled: false, reducedMotion: 'reduce' });
  const page = await context.newPage();
  await page.goto('/');
  await page.getByRole('contentinfo').getByRole('link', { name: 'FAQ', exact: true }).click();
  await expect(page).toHaveURL(/\/faq$/);
  // The first answer is open when the page loads; the second opens with a click.
  const second = page.locator('details.dp-faq-item').nth(1);
  await second.locator('summary').click();
  await expect(second).toHaveAttribute('open', '');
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
const LEGAL_DOCS = ['privacy', 'terms', 'impressum', 'support', 'website-privacy'];

// `review`: a versioned text held for counsel and the owner, not built at all (D478).
type Status = 'draft' | 'published' | 'review';

function statusOf(file: string): Status {
  const status = matter(readFileSync(file, 'utf8')).data.status;
  if (status !== 'draft' && status !== 'published' && status !== 'review') {
    throw new Error(`${file}: bad status`);
  }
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
  const built = pages.filter(([, status]) => status !== 'review');
  const published = built.some(([, status]) => status === 'published');
  return [[`/${doc}`, published ? 'published' : built[0]![1]], ...pages];
}

test('the draft banner shows on every legal draft and on no published page', async ({ page }) => {
  for (const doc of LEGAL_DOCS) {
    for (const [path, status] of legalPages(doc)) {
      const res = await page.goto(path);
      if (status === 'review') {
        expect(res?.status(), `${path} is held in review`).toBe(404);
        continue;
      }
      const text = page.getByText('Draft — not yet in force');
      if (status === 'draft') await expect(text, `${path} is a draft`).toBeVisible();
      else await expect(text, `${path} is published`).toHaveCount(0);
    }
  }
  // Whether the site has a draft left does not matter here: the draft rule itself is pinned
  // by fixtures in tests/draft.test.ts.
});
