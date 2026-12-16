import { expect, test } from '@playwright/test';

test.use({ javaScriptEnabled: false });

const samples = [
  '.statement p',
  '#scores-title',
  '.explorer',
  '#app-title',
  '.app-cards:visible .gallery-frame',
  '.app-cards:visible .app-copy',
  '.reading-grid a',
  '#start-title',
  '.steps li',
  '#privacy-title',
  '.privacy-items > div',
  '.footer-grid h3',
];

test('homepage headings, cards and media slide up and settle as they enter', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  for (const selector of samples) {
    const item = page.locator(selector).first();
    const start = await item.evaluate((el) => {
      const css = getComputedStyle(el);
      const offset = css.translate === 'none' ? 0 : parseFloat(css.translate.split(' ')[1] || '0');
      return scrollY + el.getBoundingClientRect().top - offset - innerHeight;
    });
    const incoming = () =>
      item.evaluate((el) => {
        const css = getComputedStyle(el);
        return css.translate !== 'none' && parseFloat(css.translate.split(' ')[1]) > 4;
      });
    await page.evaluate((top) => scrollTo({ top, behavior: 'instant' }), start + 8);
    await expect.poll(incoming, { message: selector }).toBe(true);
    await page.evaluate((top) => scrollTo({ top, behavior: 'instant' }), start + 250);
    await expect(item).toHaveCSS('opacity', '1');
    await expect.poll(incoming).toBe(false);
  }
});

test('reduced motion presents each section fully visible', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  for (const selector of samples) {
    const item = page.locator(selector).first();
    await expect(item).toHaveCSS('animation-name', 'none');
    await expect(item).toHaveCSS('opacity', '1');
  }
});

test('section headings and score choices stay fully opaque throughout their entrances', async ({ page }) => {
  // One rendered frame per sampled scroll position; CI's software renderer is slow.
  test.setTimeout(120_000);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const items = page.locator('main :is(h1, h2):visible, .score-switch label, .score-card:visible h3');
  await expect(page.locator('#scores-title')).toBeVisible();
  await expect(page.locator('.score-switch label:visible')).toHaveCount(4);
  await expect(page.locator('.score-card:visible h3')).not.toHaveCount(0);

  const positions = await items.evaluateAll((elements) => {
    const positions = new Set<number>();
    for (const el of elements) {
      // The score choices and card enter with the explorer. Measure its untranslated top.
      const group = el.closest('.scroll-in, .scroll-sequence > *') ?? el;
      const shift = parseFloat(getComputedStyle(group).translate.split(' ')[1] || '0');
      const rect = group.getBoundingClientRect();
      const start = scrollY + rect.top - shift - innerHeight;
      const offsets = [16, 48, 96];
      if (el.closest('.score-card')) {
        // The card also slides in from 20% to 85% of the explorer's entry.
        const entry = Math.min(rect.height, innerHeight);
        offsets.push(entry * 0.35, entry * 0.5, entry * 0.7);
      }
      for (const offset of offsets) positions.add(Math.max(0, Math.round(start + offset)));
    }
    return [...positions].sort((a, b) => a - b);
  });
  for (const top of positions) {
    const previousFrame = await page.evaluate((top) => {
      const frame = Number(document.timeline.currentTime);
      scrollTo({ top, behavior: 'instant' });
      return frame;
    }, top);
    await expect
      .poll(
        () =>
          items.evaluateAll((elements, frame) => {
            if (Number(document.timeline.currentTime) <= frame) return 'Waiting for the scroll to render';
            for (const el of elements) {
              for (let node: Element | null = el; node; node = node.parentElement) {
                const opacity = getComputedStyle(node).opacity;
                if (opacity !== '1') return { text: el.textContent, ancestor: node.tagName, opacity };
              }
            }
            return null;
          }, previousFrame),
        { message: `Opacity at scroll position ${top}`, intervals: [16, 32, 50] },
      )
      .toBeNull();
  }
});

test('hero title and actions stay fully opaque mid-entrance', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const { titleAnimated, actionsAnimated, result } = await page.evaluate(() => {
    // Restart the cover's CSS animations even if the page took longer to load than the entrance.
    const cover = document.querySelector<HTMLElement>('.opening .cover')!;
    cover.style.display = 'none';
    void cover.offsetHeight;
    cover.style.removeProperty('display');

    const targets = document.querySelectorAll(
      '.cover h1 span, .opening .cover .actions, .opening .cover .actions > *',
    );
    const nodes = new Set<Element>();
    for (const target of targets) {
      for (let node: Element | null = target; node; node = node.parentElement) nodes.add(node);
    }
    let titleAnimated = false;
    let actionsAnimated = false;
    for (const node of nodes) {
      for (const animation of node.getAnimations()) {
        titleAnimated ||= node.matches('.cover h1 span');
        actionsAnimated ||= node.matches('.opening .cover .actions');
        animation.pause();
        if (animation.timeline instanceof DocumentTimeline) {
          const timing = animation.effect!.getComputedTiming();
          animation.currentTime = Number(timing.delay) + 0.4 * Number(timing.activeDuration);
        } else {
          animation.currentTime = CSS.percent(40);
        }
      }
    }
    for (const node of nodes) {
      const opacity = getComputedStyle(node).opacity;
      if (Number(opacity) < 1) {
        return {
          titleAnimated,
          actionsAnimated,
          result: { element: [node.tagName, ...node.classList].join('.'), opacity },
        };
      }
    }
    return { titleAnimated, actionsAnimated, result: null };
  });
  expect(titleAnimated, 'title span animation').toBe(true);
  expect(actionsAnimated, 'actions animation').toBe(true);
  expect(result).toBeNull();
});
