import { expect, test } from '@playwright/test';

test('front and side bottom corners land on actual floor vertices', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/#atlas');
  const scene = page.locator('.scene:visible');
  const error = await scene.evaluate((svg) => {
    const ground = svg.querySelector<SVGUseElement>('use[href="#atlas-ground"]')!.getScreenCTM()!;
    const vertices = [...document.querySelectorAll<SVGPathElement>('#atlas-ground path')].map((p) =>
      p.getPointAtLength(0).matrixTransform(ground),
    );
    const walls = svg.querySelectorAll<SVGRectElement>('[data-topic="sleep"] .wall > rect:first-child');
    if (walls.length !== 8) throw Error('Expected two walls for each of four blocks');
    return Math.max(
      ...[...walls].flatMap((wall) => {
        const bounds = wall.getBBox();
        return [bounds.x, bounds.x + bounds.width].map((x) => {
          const pt = new DOMPoint(x, bounds.y + bounds.height).matrixTransform(wall.getScreenCTM()!);
          return Math.min(...vertices.map((v) => Math.hypot(v.x - pt.x, v.y - pt.y)));
        });
      }),
    );
  });
  expect(error).toBeLessThan(0.1);
});

test('one block lifts at its bottom edge and settles on pointer exit', async ({ page, isMobile }) => {
  test.skip(isMobile, 'Hover applies to fine pointers.');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/#atlas');
  await page.locator('.motion-topics .theme-sleep').click();
  const scene = page.locator('.scene:visible');
  await scene.evaluate((e) => e.scrollIntoView({ block: 'center', behavior: 'instant' }));
  const faces = scene.locator('[data-topic="sleep"] .carton > g:nth-child(2) .wall > rect:first-child');
  const points = () =>
    faces.evaluateAll((els) =>
      els.map((e) => {
        const pt = new DOMPoint(10, -2).matrixTransform((e as SVGGraphicsElement).getScreenCTM()!);
        return { x: pt.x, y: pt.y };
      }),
    );
  await expect(faces).toHaveCount(4);
  await page.waitForFunction(
    () =>
      !document
        .querySelector('.scene-wide [data-topic="sleep"] .wall')!
        .getAnimations()
        .some((a) => a.playState === 'running'),
  );
  const base = await points();
  const last = base.length - 1;
  await page.mouse.move(base[last].x, base[last].y);
  await expect.poll(async () => base[last].y - (await points())[last].y).toBeGreaterThan(7);
  for (const [i, p] of (await points()).entries())
    if (i !== last) expect(Math.abs(p.y - base[i].y)).toBeLessThan(0.2);
  await page.mouse.move(0, 0);
  await expect.poll(async () => Math.abs(base[last].y - (await points())[last].y)).toBeLessThan(0.2);
});

test('blocks slide along the grid as the atlas enters the viewport', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/');
  const scene = page.locator('.scene:visible');
  const block = scene.locator('.entry-role-0');
  const scrollToEntry = (fraction: number) =>
    scene.evaluate((svg, progress) => {
      const box = svg.getBoundingClientRect();
      scrollTo({ top: scrollY + box.top - innerHeight + progress * box.height, behavior: 'instant' });
    }, fraction);
  const position = () =>
    block.evaluate((e) => {
      const m = new DOMMatrixReadOnly(getComputedStyle(e).transform);
      return { x: m.e, y: m.f };
    });
  await scrollToEntry(0.1);
  await expect.poll(async () => (await position()).x).toBeLessThan(-5);
  const { x, y } = await position();
  expect(y).toBeCloseTo(-0.52 * x, 2);
  await scrollToEntry(1);
  await expect.poll(position).toEqual({ x: 0, y: 0 });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await scrollToEntry(0.1);
  await expect(block).toHaveCSS('animation-name', 'none');
});
