import { expect, test } from '@playwright/test';
import en from '../messages/en.json' with { type: 'json' };

test.use({ javaScriptEnabled: false, reducedMotion: 'reduce' });

test('all five health topics can be selected without a script', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Read the shape of your day.' })).toBeVisible();
  await expect(page.getByRole('radio', { name: 'Rotate through all topics' })).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Pause topic rotation' })).toHaveCount(0);
  await expect(
    page.locator('.atlas-controls').getByRole('radio', { name: 'Sleep', exact: true }),
  ).toBeChecked();
  await expect(page.locator('.atlas-caption:visible strong')).toHaveText('Sleep');
  await expect(page.locator('.atlas-caption').first()).toHaveCSS('animation-name', 'none');
  for (const topic of ['Sleep', 'Recovery', 'Strain', 'Workouts', 'Nutrition']) {
    await page
      .locator('.topic-key')
      .filter({ has: page.getByRole('radio', { name: topic, exact: true }) })
      .click();
    await expect(
      page.locator('.atlas-controls').getByRole('radio', { name: topic, exact: true }),
    ).toBeChecked();
    await expect(page.locator('.atlas-caption:visible strong')).toHaveText(topic);
  }
});

for (const viewport of [
  { width: 1280, height: 800 },
  { width: 390, height: 844 },
]) {
  test(`all visible home controls meet D30 target sizes at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await page.goto('/');
    // Open disclosures so the mobile menu and the links inside FAQ answers are measured too.
    await page.evaluate(() => {
      for (const details of document.querySelectorAll('details')) details.open = true;
    });
    const controls = page.locator('a[href], button, summary, input, select, textarea, [tabindex]');
    const visible = controls.filter({ visible: true });
    expect(await visible.count()).toBeGreaterThan(0);
    for (const control of await visible.all()) {
      await expect(control).toHaveAccessibleName(/\S/);
      const { width, height, name } = await control.evaluate((element) => {
        const label = element instanceof HTMLInputElement ? element.labels?.[0] : null;
        const target = label && getComputedStyle(element).opacity === '0' ? label : element;
        const { width, height } = target.getBoundingClientRect();
        return {
          width,
          height,
          name: element.getAttribute('aria-label') || target.textContent?.trim() || element.outerHTML,
        };
      });
      expect(width, `${name} width`).toBeGreaterThanOrEqual(24);
      expect(height, `${name} height`).toBeGreaterThanOrEqual(24);
    }
  });

  test(`.choice-list label is at least 44 by 44 at ${viewport.width}px`, async ({ page }) => {
    await page.setViewportSize(viewport);
    await page.goto('/');
    const choices = page.locator('.choice-list label:visible');
    expect(await choices.count()).toBeGreaterThan(0);
    for (const choice of await choices.all()) {
      const box = await choice.boundingBox();
      expect(box!.width).toBeGreaterThanOrEqual(44);
      expect(box!.height).toBeGreaterThanOrEqual(44);
    }
  });
}

test('rotation can resume after pausing and choosing a topic', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const scene = page.locator('.atlas-caption').first();
  await expect(scene).toHaveCSS('animation-name', 'topic-window');
  await page.locator('.pause-choice').click();
  await expect(scene).toHaveCSS('animation-play-state', 'paused');
  await page.locator('.motion-topics .topic-key.theme-strain').click();
  await expect(page.locator('.atlas-caption:visible strong')).toHaveText('Strain');
  await page.locator('.motion-topics .auto-choice').click();
  await expect(scene).toHaveCSS('animation-name', 'topic-window');
  await expect(scene).toHaveCSS('animation-play-state', 'paused');
  await page.getByRole('checkbox', { name: 'Pause topic rotation' }).uncheck();
  await expect(scene).toHaveCSS('animation-play-state', 'running');
});

test('the privacy fragment reaches the consent, analytics and website disclosures', async ({ page }) => {
  await page.goto('/#privacy');
  const summary = page.locator('#privacy');
  await expect(summary).toBeInViewport();
  await expect(summary.getByRole('heading', { name: en.home.privacy.title })).toBeVisible();
  for (const { body } of en.home.privacy.items) await expect(summary).toContainText(body);
  await expect(summary.getByRole('link', { name: en.home.privacy.link })).toHaveAttribute('href', '/privacy');
});

for (const path of ['/', '/faq']) {
  test(`deletion and withdrawal answers link to retention periods on ${path}`, async ({ page }) => {
    await page.goto(path);
    if (path === '/') {
      const nav = page.locator('header .nav');
      if (!(await nav.isVisible())) await page.getByLabel('Navigation menu').click();
      await page.locator('header nav:visible').getByRole('link', { name: 'FAQ', exact: true }).click();
      await expect(page).toHaveURL(/#faq$/);
      await expect(page.locator('main #faq h2')).toBeInViewport();
      await expect(page.locator('main #faq summary:visible')).toHaveCount(en.home.faq.items.length);
    }
    for (const question of ['How do I delete my data?', 'What happens if I withdraw my consent?']) {
      const summary = page.getByText(question, { exact: true });
      await summary.click();
      const link = summary.locator('xpath=parent::details').getByRole('link', { name: /retention periods/i });
      await expect(link).toBeVisible();
      await expect(link).toHaveAttribute('href', '/privacy');
    }
  });
}

function luminance(color: string) {
  const match = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(color);
  if (!match) throw new Error(`Expected an opaque RGB color, got ${color}`);
  const [r, g, b] = match.slice(1).map((channel) => {
    const s = Number(channel) / 255;
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

for (const path of ['/', '/faq']) {
  test(`footer keyboard focus has at least 3:1 contrast on ${path}`, async ({ page }) => {
    await page.goto(path);
    const footer = page.getByRole('contentinfo');
    const focused = footer.locator('a:focus-visible');
    const stops = await page.locator('a[href], button, input, summary').count();
    for (let i = 0; i < stops && !(await focused.count()); i++) await page.keyboard.press('Tab');
    await expect(focused).toBeFocused();
    const outline = await focused.evaluate((a) => getComputedStyle(a).outlineColor);
    await expect(focused).toHaveCSS('outline-style', 'solid');
    const background = await footer.evaluate((f) => getComputedStyle(f).backgroundColor);
    const [dark, light] = [luminance(outline), luminance(background)].sort((a, b) => a - b);
    expect((light + 0.05) / (dark + 0.05)).toBeGreaterThanOrEqual(3);
  });
}
