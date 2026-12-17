import { expect, test } from '@playwright/test';

test('daily scores have distinct face colours and illustrations', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/#scores');
  const colours = new Set<string>();
  const illustrations = new Set<string>();
  for (const name of ['Readiness', 'Recovery', 'Strain', 'Sleep']) {
    await page.locator('.score-switch label').filter({ hasText: name }).click();
    const panel = page.locator('.score-panel:visible');
    await expect(panel.getByRole('heading', { name, exact: true })).toBeVisible();
    const solids = page.locator('.score-solids:visible');
    await expect(solids).toHaveCount(1);
    colours.add(
      await solids
        .locator('.box-role-0 .wall')
        .nth(1)
        .locator(':scope > rect')
        .first()
        .evaluate((e) => getComputedStyle(e).fill),
    );
    illustrations.add(
      await solids
        .locator('.chart-face')
        .evaluate((e) => document.querySelector(e.getAttribute('href')!)!.innerHTML),
    );
  }
  expect(colours.size).toBe(4);
  expect(illustrations.size).toBe(4);
});

test('the previous score sinks before the selected one rises', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.goto('/#scores');
  const frames = await page.locator('.explorer').evaluate(async (explorer) => {
    const groups = explorer.querySelectorAll<SVGGElement>('.score-solids');
    const heights = (index: number) => {
      const group = groups[index]!;
      // Both layouts place role 1 on the left, role 0 in the centre and role 2 on the right.
      return [1, 0, 2].map((role) => {
        if (getComputedStyle(group).visibility === 'hidden') return 0;
        const wall = group.querySelector(`.box-role-${role} .wall`)!;
        const matrix = getComputedStyle(wall).transform;
        return matrix === 'none' ? 1 : new DOMMatrixReadOnly(matrix).d;
      });
    };
    explorer.querySelector<HTMLLabelElement>('label[for="score-choice-recovery"]')!.click();
    const samples = [];
    const start = performance.now();
    do {
      await new Promise(requestAnimationFrame);
      samples.push({ outgoing: heights(0), incoming: heights(1) });
    } while (performance.now() - start < 1000);
    return samples;
  });
  expect(
    frames.some(({ outgoing: [left, centre, right] }) => left + 0.02 < centre && centre + 0.02 < right),
  ).toBe(true);
  expect(
    frames.some(({ incoming: [left, centre, right] }) => left > centre + 0.02 && centre > right + 0.02),
  ).toBe(true);
  expect(
    frames.every(({ outgoing, incoming }) => Math.max(...outgoing) === 0 || Math.max(...incoming) === 0),
  ).toBe(true);
  expect(frames.at(-1)).toEqual({ outgoing: [0, 0, 0], incoming: [1, 1, 1] });
  await page
    .getByRole('radio', { name: 'Recovery', exact: true })
    .filter({ visible: true })
    .last()
    .press('ArrowRight');
  await page.keyboard.press('ArrowRight');
  await expect(page.locator('.score-panel:visible h3')).toHaveText('Sleep');
  await expect(page.locator('.score-solids:visible')).toHaveCount(1);
  await expect(page.locator('.score-solids:visible .box-heading')).toHaveText('Sleep');
});

test('each score block lifts independently and settles when the pointer leaves', async ({
  page,
  isMobile,
}) => {
  test.skip(isMobile, 'Hover requires a fine pointer.');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  // No fragment: '/#scores' starts the page's smooth scroll, which is still running when goto
  // returns and moves the art after the instant scroll below.
  await page.goto('/');
  const layer = page.locator('.score-solids').first();
  const blocks = layer.locator('.hover-block');
  const corners = () =>
    layer.locator('.carton').evaluateAll((cartons) =>
      cartons.map((block) => {
        const wall = block.querySelectorAll<SVGGraphicsElement>('.wall')[1]!;
        const p = new DOMPoint(8, -2).matrixTransform(wall.getScreenCTM()!);
        return { x: p.x, y: p.y };
      }),
    );
  const twoFrames = () =>
    page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));
  // Each corner must stay put for two frames and hit its own block. Content under the sticky
  // opening band at the top of the viewport is covered, and the pointer would hover the band.
  const resting = async () => {
    const before = await corners();
    await twoFrames();
    const after = await corners();
    const hits = await blocks.evaluateAll(
      (groups, at) => groups.map((g, i) => g.contains(document.elementFromPoint(at[i]!.x, at[i]!.y))),
      after,
    );
    return after.map((p, i) => p.x === before[i]!.x && p.y === before[i]!.y && hits[i]);
  };
  await page
    .locator('.feature-art')
    .evaluate((e) => e.scrollIntoView({ block: 'center', behavior: 'instant' }));
  await page.mouse.move(0, 0);
  await expect.poll(resting, { message: 'each corner rests on its own block' }).toEqual([true, true, true]);
  const rest = await corners();
  for (const [index, corner] of rest.entries()) {
    await page.mouse.move(corner.x, corner.y);
    const hovered = () => blocks.nth(index).evaluate((g) => g.matches(':hover'));
    await expect.poll(hovered, { message: `block ${index} is hovered` }).toBe(true);
    await expect.poll(async () => corner.y - (await corners())[index].y).toBeGreaterThan(5);
    for (const [i, p] of (await corners()).entries())
      if (i !== index) expect(Math.abs(p.y - rest[i].y)).toBeLessThan(0.5);
    await page.mouse.move(0, 0);
    await expect.poll(async () => Math.abs(corner.y - (await corners())[index].y)).toBeLessThan(0.5);
  }
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.mouse.move(rest[0].x, rest[0].y);
  await expect(layer.locator('.block-lift').first()).toHaveCSS('transform', 'none');
});
