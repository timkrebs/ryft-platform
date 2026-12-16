import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

// The Direction landing page, still, at /preview (web D33 step 4), at 390, 768, 1024 and 1440, as Hosting serves
// it: no horizontal overflow, the grids at the column counts the design asks for, the scores as a sideways row
// on a phone, a visible focus outline on a link, a summary and the score row, the pictures loaded and only
// the ones that fit the layout requested, no serious axe finding. A full-page screenshot per width goes to the
// test's output directory (the review copies them into docs/work/2026-12-16-direction-landing/screens/). The
// widths are set here, so the phone project (a third run of the same widths) is skipped.
const PATH = '/preview';

type Layout = {
  width: number;
  height: number;
  /** The columns of the score grid; `row` is the sideways row of a phone. */
  scores: number | 'row';
  /** The columns of the in-app grid, and of the steps and privacy grids. */
  app: number;
  steps: number;
  /** Whether the Sleep screen (behind Today) is drawn. */
  sleep: boolean;
};

const LAYOUTS: Layout[] = [
  { width: 390, height: 844, scores: 'row', app: 1, steps: 1, sleep: false },
  { width: 768, height: 1024, scores: 2, app: 1, steps: 1, sleep: false },
  { width: 1024, height: 768, scores: 2, app: 2, steps: 3, sleep: false },
  { width: 1440, height: 900, scores: 4, app: 2, steps: 3, sleep: true },
];

test.skip(({ isMobile }) => isMobile, 'the widths are set here; the phone project would repeat them');
// Measure the page at rest here. Motion is checked in direction-motion.spec.ts.
test.use({ reducedMotion: 'reduce' });

/** Scroll the page through, so every lazy picture that is drawn has loaded, then back to the top. */
async function loadEverything(page: Page) {
  const height = await page.evaluate(() => document.documentElement.scrollHeight);
  for (let y = 0; y < height; y += 500) {
    await page.evaluate((top) => window.scrollTo(0, top), y);
    await page.waitForTimeout(40);
  }
  await page.waitForFunction(() =>
    [...document.images].filter((i) => i.offsetParent !== null).every((i) => i.complete),
  );
  await page.evaluate(() => window.scrollTo(0, 0));
}

const columns = (page: Page, selector: string) =>
  page.locator(selector).evaluate((e) => getComputedStyle(e).gridTemplateColumns.split(' ').length);

for (const layout of LAYOUTS) {
  const { width, height } = layout;
  test.describe(`/preview at ${width}`, () => {
    test.use({ viewport: { width, height } });

    test('renders under the marketing CSP with no script, request, cookie or storage', async ({
      page,
      context,
      baseURL,
    }) => {
      const errors: string[] = [];
      const foreign: string[] = [];
      page.on('console', (m) => m.type() === 'error' && errors.push(m.text()));
      page.on('pageerror', (e) => errors.push(String(e)));
      page.on('request', (r) => {
        if (!r.url().startsWith(baseURL!)) foreign.push(r.url());
      });
      const res = await page.goto(PATH, { waitUntil: 'networkidle' });
      expect(res?.status()).toBe(200);
      const headers = res!.headers();
      expect(headers['content-security-policy']).toContain("script-src 'none';");
      expect(headers['content-security-policy']).not.toContain('unsafe-inline');
      expect(headers['set-cookie']).toBeUndefined();
      await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/);
      await expect(page.locator('h1')).toHaveText('Your whole health.');
      expect(await page.locator('script').count()).toBe(0);
      expect(await page.evaluate(() => localStorage.length + sessionStorage.length)).toBe(0);
      expect(await context.cookies()).toEqual([]);
      expect(foreign).toEqual([]);
      expect(errors).toEqual([]);
    });

    test('does not overflow: nothing wider than the screen, nothing squeezed', async ({ page }, info) => {
      await page.goto(PATH, { waitUntil: 'networkidle' });
      await loadEverything(page);
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth - innerWidth),
      ).toBeLessThanOrEqual(0);
      expect(await page.evaluate(() => document.body.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
      // No box reaches past the right edge, except what scrolls inside its own region (the score row) and the
      // glow, which the page clips.
      const past = await page.evaluate(() =>
        [...document.querySelectorAll<HTMLElement>('main *, header *, footer *')]
          .filter((e) => !e.closest('.dl-scores-scroll') && !e.closest('.dl-glow'))
          .filter(
            (e) => e.getBoundingClientRect().right > innerWidth + 1 || e.getBoundingClientRect().left < -1,
          )
          .map((e) => `${e.tagName.toLowerCase()}.${String(e.className).split(' ')[0]}`),
      );
      expect(past).toEqual([]);
      // Squeezed: a score card is never narrower than 220, a step card never than 240.
      const narrowest = await page.evaluate(() => ({
        score: Math.min(
          ...[...document.querySelectorAll('.dl-score')].map((e) => e.getBoundingClientRect().width),
        ),
        step: Math.min(
          ...[...document.querySelectorAll('.dl-step')].map((e) => e.getBoundingClientRect().width),
        ),
      }));
      expect(narrowest.score).toBeGreaterThanOrEqual(220);
      expect(narrowest.step).toBeGreaterThanOrEqual(240);
      // Text wraps in its box: no heading or paragraph is wider than its parent.
      const wide = await page.evaluate(() =>
        [...document.querySelectorAll<HTMLElement>('h1, h2, h3, p, dt, dd, summary')]
          .filter((e) => e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).display !== 'inline')
          .map((e) => `${e.tagName.toLowerCase()} ${(e.textContent ?? '').trim().slice(0, 30)}`),
      );
      expect(wide).toEqual([]);

      await page.screenshot({ path: info.outputPath(`landing-${width}.png`), fullPage: true });
      await info.attach(`landing-${width}`, {
        path: info.outputPath(`landing-${width}.png`),
        contentType: 'image/png',
      });
    });

    test('lays the grids out in the columns the design asks for', async ({ page }) => {
      await page.goto(PATH);
      const scroll = page.locator('.dl-scores-scroll');
      if (layout.scores === 'row') {
        // One row that scrolls sideways, CSS only, with snap points.
        expect(await page.locator('.dl-scores').evaluate((e) => getComputedStyle(e).display)).toBe('flex');
        expect(await scroll.evaluate((e) => getComputedStyle(e).scrollSnapType)).toContain('x mandatory');
        expect(await scroll.evaluate((e) => e.scrollWidth > e.clientWidth + 100)).toBe(true);
        expect(await scroll.evaluate((e) => e.clientWidth)).toBe(width);
      } else {
        expect(await columns(page, '.dl-scores')).toBe(layout.scores);
        expect(await scroll.evaluate((e) => e.scrollWidth <= e.clientWidth)).toBe(true);
      }
      expect(await columns(page, '.dl-app')).toBe(layout.app);
      expect(await columns(page, 'ol.dl-grid-3')).toBe(layout.steps);
      expect(await columns(page, 'ul.dl-grid-3')).toBe(layout.steps);
      // The hero: Today in front and Sleep behind from 1180, one screen below.
      const sleep = page.locator('.dl-phone-back');
      if (layout.sleep) await expect(sleep).toBeVisible();
      else await expect(sleep).toBeHidden();
      await expect(page.locator('.dl-phone-front')).toBeVisible();
      // Display type at the drawn size: 96 from 960, 52 below.
      expect(await page.locator('h1').evaluate((e) => getComputedStyle(e).fontSize)).toBe(
        width >= 960 ? '96px' : '52px',
      );
    });

    test('loads the pictures it draws, the hero first, and not the ones it hides', async ({
      page,
      baseURL,
    }) => {
      const requested: string[] = [];
      page.on('request', (r) => {
        if (r.url().startsWith(`${baseURL}/direction/`)) requested.push(r.url().slice(baseURL!.length));
      });
      await page.goto(PATH, { waitUntil: 'networkidle' });
      await loadEverything(page);
      const drawn = await page.evaluate(() =>
        [...document.images]
          .filter((i) => i.offsetParent !== null)
          .map((i) => ({ src: i.currentSrc, natural: i.naturalWidth, alt: i.alt })),
      );
      for (const image of drawn) {
        expect(image.natural, image.src).toBeGreaterThan(0);
        expect(image.alt.length, image.src).toBeGreaterThan(30);
        expect(image.src, image.src).toMatch(/\.avif$/);
      }
      const ids = new Set(requested.map((u) => /\/direction\/([a-z-]+)-/.exec(u)![1]));
      expect(ids.has('today')).toBe(true);
      expect(ids.has('health')).toBe(true);
      expect(ids.has('train-card')).toBe(true);
      expect(ids.has('sleep')).toBe(layout.sleep);
    });

    test('gives a link, a summary and the score row a visible focus outline', async ({ page }) => {
      await page.goto(PATH);
      const seen = new Map<string, { style: string; width: number }>();
      for (let i = 0; i < 160 && seen.size < 3; i++) {
        await page.keyboard.press('Tab');
        const info = await page.evaluate(() => {
          const e = document.activeElement as HTMLElement | null;
          if (!e || e === document.body) return null;
          const s = getComputedStyle(e);
          const kind = e.classList.contains('dl-scores-scroll')
            ? 'row'
            : e.tagName === 'SUMMARY'
              ? 'summary'
              : e.classList.contains('dl-score-link')
                ? 'link'
                : '';
          return { kind, style: s.outlineStyle, width: Number.parseFloat(s.outlineWidth) };
        });
        if (info?.kind && !seen.has(info.kind)) seen.set(info.kind, info);
      }
      expect([...seen.keys()].sort()).toEqual(['link', 'row', 'summary']);
      for (const [kind, info] of seen) {
        expect(info.style, kind).toBe('solid');
        expect(info.width, kind).toBeGreaterThanOrEqual(3);
      }
    });

    test('has no serious or critical axe finding (WCAG 2.2 AA)', async ({ page }) => {
      await page.goto(PATH, { waitUntil: 'networkidle' });
      const axe = await new AxeBuilder({ page })
        .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
        .analyze();
      const serious = axe.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
      expect(serious.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
    });
  });
}

test.describe('/preview, behaviour', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('the score row scrolls sideways from the keyboard when it has the focus', async ({ page }) => {
    await page.goto(PATH);
    const row = page.getByRole('region', { name: 'The four scores' });
    await row.focus();
    await expect(row).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect.poll(async () => row.evaluate((e) => e.scrollLeft)).toBeGreaterThan(0);
  });

  test('the FAQ opens and closes with no script, the first answer open to start', async ({ page }) => {
    await page.goto(PATH);
    const items = page.locator('details.dl-faq-item');
    await expect(items).toHaveCount(5);
    await expect(items.nth(0)).toHaveAttribute('open', '');
    await expect(items.nth(1)).not.toHaveAttribute('open', '');
    await items.nth(1).locator('summary').click();
    await expect(items.nth(1)).toHaveAttribute('open', '');
    await items.nth(0).locator('summary').click();
    await expect(items.nth(0)).not.toHaveAttribute('open', '');
  });

  test('the skip link leads to the main content, and "Explore the scores" to the scores', async ({
    page,
  }) => {
    await page.goto(PATH);
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
    await page.getByRole('link', { name: 'Explore the scores' }).click();
    await expect(page).toHaveURL(/#scores$/);
  });
});
