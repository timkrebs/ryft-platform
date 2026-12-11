import { expect, test } from '@playwright/test';
import { openHome } from './atlas-home';

for (const mode of ['rotation', 'manual'] as const) {
  test(`atlas staggers all four blocks during ${mode} topic changes`, async ({
    page,
    isMobile,
    baseURL,
    browserName,
  }) => {
    await page.emulateMedia({ reducedMotion: 'no-preference' });
    await openHome(page, baseURL, browserName);
    await page.locator('#atlas').scrollIntoViewIfNeeded();
    const scene = page.locator(isMobile ? '.scene-mobile' : '.scene-wide');
    await expect(scene).toBeVisible();
    if (mode === 'manual') await page.locator('.motion-topics .theme-sleep').click();
    await expect
      .poll(() =>
        scene.locator('[data-topic="sleep"] .wall').evaluateAll((walls) =>
          walls.every((wall) => {
            const t = getComputedStyle(wall).transform;
            return t === 'none' || new DOMMatrixReadOnly(t).d === 1;
          }),
        ),
      )
      .toBe(true);
    const frames = await scene.evaluate(async (svg, mode) => {
      const field = svg.closest('.hero-field')!;
      const faces = (topic: string) =>
        [1, 0, 2, 3].map((role) => svg.querySelector(`.entry-role-${role} [data-topic="${topic}"] .wall`)!);
      const old = faces('sleep'),
        next = faces('recovery');
      const height = (wall: Element) => {
        const css = getComputedStyle(wall);
        return css.visibility === 'hidden'
          ? 0
          : css.transform === 'none'
            ? 1
            : new DOMMatrixReadOnly(css.transform).d;
      };
      if (mode === 'manual') field.querySelector<HTMLLabelElement>('.motion-topics .theme-recovery')!.click();
      else
        for (const a of field.getAnimations({ subtree: true })) {
          if (a instanceof CSSAnimation && a.animationName.endsWith('-window')) a.currentTime = 5400;
        }
      const result = [];
      const start = performance.now();
      do {
        await new Promise(requestAnimationFrame);
        result.push({ out: old.map(height), into: next.map(height) });
      } while (performance.now() - start < 1700);
      return result;
    }, mode);
    expect(frames.some(({ out: [a, b, c, d] }) => a + 0.01 < b && b + 0.01 < c && c + 0.01 < d)).toBe(true);
    expect(frames.some(({ into: [a, b, c, d] }) => a > b + 0.01 && b > c + 0.01 && c > d + 0.01)).toBe(true);
    expect(frames.every(({ out, into }) => Math.max(...out) === 0 || Math.max(...into) === 0)).toBe(true);
    expect(frames.at(-1)).toEqual({ out: [0, 0, 0, 0], into: [1, 1, 1, 1] });
  });
}
