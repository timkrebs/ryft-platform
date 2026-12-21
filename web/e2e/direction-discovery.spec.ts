import { expect, test } from '@playwright/test';
import { WAITLIST_OPEN } from '../src/lib/site';

/** The beta page of a home: `/beta` for `/`, `/de/beta` for `/de`. */
const betaOf = (home: string) => (home === '/' ? '/beta' : `${home}/beta`);

for (const [path, alternate] of [
  ['/', '/de'],
  ['/de', '/'],
]) {
  test(`switch languages and reach beta without scripts at ${path}`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto(path);
    await page.keyboard.press('Tab');
    await expect(page.locator('.dx-skip')).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('main')).toBeFocused();
    await page.locator('#navigation').click();
    const language = page.locator('.dx-nav a[hreflang]');
    await expect(language).toBeInViewport({ ratio: 1 });
    await expect(language).toHaveAttribute('href', alternate);
    await expect(language).toHaveAccessibleName(alternate === '/de' ? 'DE – Deutsch' : 'EN – English');
    await language.click();
    await expect(page.locator('.dx-nav-home')).toHaveAttribute('href', alternate);
    const beta = page.locator('.dx-nav .dx-button');
    await expect(beta).toBeInViewport({ ratio: 1 });
    await beta.click();
    await expect(page).toHaveURL(betaOf(alternate) + (WAITLIST_OPEN ? '#waitlist' : ''));
    await expect(page.locator('.dx-nav a[hreflang]')).toHaveAttribute('href', betaOf(path));
  });
}

for (const path of ['/', '/de']) {
  for (const width of [320, 390, 402, 412, 430, 759, 760, 768, 959, 960, 1024, 1440]) {
    test(`sticky photo navigation at ${path}, ${width}px`, async ({ page, isMobile }, info) => {
      test.skip(isMobile, 'Explicit sizes cover narrow and wide layouts.');
      await page.setViewportSize({ width, height: 844 });
      await page.emulateMedia({ reducedMotion: 'reduce' });
      await page.goto(path);
      const header = page.locator('.dx-nav-wrap');
      const nav = page.locator('.dx-nav');
      const hero = page.locator('.dl-hero');
      const home = nav.locator('.dx-nav-home');
      const beta = nav.locator('.dx-button');
      const language = nav.locator('[hreflang]');
      const links = nav.locator('.dx-nav-links a');
      await expect(header).toHaveCSS('position', 'sticky');
      const mobile = width < 960;
      const blur = await nav.evaluate(
        (el, narrow) => getComputedStyle(el, narrow ? '::before' : null).backdropFilter,
        mobile,
      );
      expect(blur).toContain('blur');
      const glass = await nav.evaluate((el) => {
        const tint = getComputedStyle(el, '::before');
        const edge = getComputedStyle(el, '::after');
        return [tint.backgroundColor, tint.opacity, edge.borderTopStyle, edge.borderTopColor];
      });
      expect(glass).toEqual(['rgb(21, 21, 21)', mobile ? '0.95' : '0.8', 'solid', 'rgb(255, 255, 255)']);
      await expect(links).toHaveText(
        path === '/'
          ? ['How it works', 'Science', 'FAQ', 'About']
          : ["So funktioniert's", 'Wissenschaft', 'FAQ', 'Über uns'],
      );
      const about = path === '/' ? '/about' : '/de/about';
      await expect(links.last()).toHaveAttribute('href', about);
      await expect(page.locator('footer a[href="' + about + '"]')).toHaveText(
        path === '/' ? 'About' : 'Über uns',
      );
      await expect(links.nth(1)).toHaveAttribute('href', '/science');
      expect(await header.evaluate((el) => el.getAnimations({ subtree: true }).length)).toBe(0);
      const bounds = (await hero.boundingBox())!;
      expect(bounds.x).toBe(0);
      expect(bounds.y).toBe(0);
      expect(bounds.width).toBe(width);
      const bar = (await nav.boundingBox())!;
      expect(bar.x).toBeGreaterThanOrEqual(12);
      expect(bar.x + bar.width / 2).toBeCloseTo(width / 2, 0);
      expect(bar.y).toBe(width < 960 ? 12 : 20);
      expect(bar.height).toBe(mobile ? 56 : 68);
      const bottom = bar.y + bar.height;
      // The Today heading sits about one fifth down the supplied device composite.
      // Check the screen itself, since the top bezel alone can enter the viewport.
      if (width <= 412) {
        const phone = hero.locator('.dl-device img');
        await phone.evaluate((img: HTMLImageElement) => img.decode());
        await expect(phone).toBeInViewport({ ratio: 0.21 });
        expect(
          await phone.evaluate((img) => {
            const box = img.getBoundingClientRect();
            return document.elementFromPoint(box.x + box.width * 0.25, box.y + box.height * 0.2) === img;
          }),
        ).toBe(true);
      }
      const logoBox = (await home.boundingBox())!;
      const betaBox = (await beta.boundingBox())!;
      const toggle = nav.locator('#navigation');
      const panel = nav.locator('#menu');
      if (mobile) {
        await expect(toggle).toHaveAccessibleName(path === '/' ? 'Menu' : 'Menü');
        await expect(panel).toBeHidden();
        const button = (await toggle.boundingBox())!;
        expect(button.width).toBeGreaterThanOrEqual(44);
        expect(logoBox.x + logoBox.width).toBeLessThan(betaBox.x);
        expect(betaBox.x + betaBox.width).toBeLessThan(button.x);
        expect((await hero.locator('.dl-intro').boundingBox())!.y).toBeGreaterThan(bottom);
        if (width <= 412) expect((await hero.locator('.dl-device img').boundingBox())!.y).toBeLessThan(658);
      } else {
        await expect(toggle).toBeHidden();
        const langBox = (await language.boundingBox())!;
        const first = (await links.first().boundingBox())!;
        const last = (await links.last().boundingBox())!;
        expect((first.x + last.x + last.width) / 2).toBeCloseTo(width / 2, 0);
        expect(langBox.x + langBox.width).toBeLessThan(betaBox.x);
        expect(first.x).toBeGreaterThan(logoBox.x + logoBox.width);
        expect(last.x + last.width).toBeLessThan(langBox.x);
      }
      for (const link of await nav.locator('a:visible').all()) {
        await expect(link).toBeInViewport({ ratio: 1 });
        const rect = (await link.boundingBox())!;
        expect(rect.x).toBeGreaterThan(bar.x);
        expect(rect.x + rect.width).toBeLessThan(bar.x + bar.width);
        expect(rect.height).toBeGreaterThanOrEqual(44);
        expect(rect.y + rect.height).toBeLessThan(bottom);
      }
      for (const link of mobile ? [home, toggle] : [home, language, ...(await links.all())]) {
        await expect(link).toHaveCSS('color', 'rgb(255, 255, 255)');
      }
      await expect(beta).toHaveCSS('background-color', 'rgb(209, 250, 56)');
      await page.screenshot({ path: info.outputPath('navigation.png') });
      await page.keyboard.press('Tab');
      await expect(page.locator('.dx-skip')).toBeFocused();
      for (const link of await nav.locator('a:visible').all()) {
        await page.keyboard.press('Tab');
        await expect(link).toBeFocused();
        await expect(link).toHaveCSS('outline-style', 'solid');
        await expect(link).toHaveCSS('outline-color', 'rgb(255, 255, 255)');
        await expect(link).toBeInViewport({ ratio: 1 });
      }
      // A solid outline alone can still disappear on Carbon if the shared
      // :is(..., [tabindex]) rule wins the cascade. Check the rendered colors.
      await page.keyboard.press('Tab');
      const action = hero.locator('.dl-intro a[href="#scores"]');
      await expect(action).toBeFocused();
      await expect(action).toHaveCSS('outline-style', 'solid');
      await expect(action).toHaveCSS('outline-color', 'rgb(255, 255, 255)');
      expect((await action.boundingBox())!.y).toBeGreaterThan(bottom);
      const chapters = hero.locator('.dl-track a');
      await expect(chapters).toHaveCount(4);
      const stops = [
        ['07:10', '#how'],
        ['12:30', '#journal'],
        ['18:00', '#workout'],
        ['23:38', '#night'],
      ];
      for (const [index, [time, href]] of stops.entries()) {
        await page.keyboard.press('Tab');
        const chapter = chapters.nth(index);
        await expect(chapter).toBeFocused();
        await expect(chapter).toHaveAttribute('href', href);
        await expect(chapter.locator('time')).toHaveText(time);
        await expect(chapter).toHaveCSS('outline-style', 'solid');
        await expect(chapter).toHaveCSS('outline-color', 'rgb(255, 255, 255)');
        await expect(chapter).toBeInViewport({ ratio: 1 });
        expect((await chapter.boundingBox())!.y).toBeGreaterThan(bottom);
      }
      await page.keyboard.press('Tab');
      await expect(page.getByRole('radio').first()).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(page.locator('.dl-score-panel:visible a')).toBeFocused();
      await page.keyboard.press('Tab');
      const science = page.locator('.dl-science a');
      await expect(science).toBeFocused();
      await expect(science).toHaveCSS('outline-style', 'solid');
      // Science now sits on the light page, outside the two photographic sections.
      await expect(science).toHaveCSS('outline-color', 'rgb(21, 21, 21)');
      expect((await science.boundingBox())!.y).toBeGreaterThan(bottom);
      // A fragment updates the URL before smooth scrolling reaches its target.
      const smooth = width === 390 || width === 1440;
      if (smooth) await page.emulateMedia({ reducedMotion: 'no-preference' });
      await expect(page.locator('html')).toHaveCSS('scroll-behavior', smooth ? 'smooth' : 'auto');
      for (const id of ['faq', 'how']) {
        if (mobile) {
          await toggle.click();
          await expect(panel).toBeVisible();
          for (const link of [language, ...(await links.all())]) {
            await expect(link).toHaveCSS('color', 'rgb(255, 255, 255)');
            expect((await link.boundingBox())!.height).toBeGreaterThanOrEqual(44);
          }
        }
        await nav.locator(`[href="#${id}"]`).click();
        if (mobile) await expect(panel).toBeHidden();
        await expect(page).toHaveURL(path + '#' + id);
        const section = page.locator('#' + id);
        // With the morning stage pinned (motion on) #how lands on the finished morning: the end of the pin,
        // as far above the viewport as the runner is taller than it.
        const runner = (await page.locator('.dl-runner').boundingBox())!.height;
        const travel = id === 'how' && smooth ? Math.max(0, runner - page.viewportSize()!.height) : 0;
        await expect
          .poll(async () => Math.abs((await section.boundingBox())!.y - (travel ? -travel : bottom + 16)))
          .toBeLessThan(1);
        expect(await nav.boundingBox()).toEqual(bar);
        await page.screenshot({ path: info.outputPath(id + '-navigation.png') });
      }
      if (smooth) await page.emulateMedia({ reducedMotion: 'reduce' });
      const training = page.locator('.dl-training');
      const photo = training.locator('.dl-photo img');
      const bench = training.locator('.dl-bench');
      await training.scrollIntoViewIfNeeded();
      for (const image of [photo, bench]) await image.evaluate((img: HTMLImageElement) => img.decode());
      const strength = await photo.boundingBox();
      expect(strength!.height).toBeGreaterThan(180);
      expect(strength!.width).toBeGreaterThan(180);

      // Neither the journal nor the workout imagery may overlap a selected score.
      for (const label of await page.locator('.dl-options label').all()) {
        await label.click();
        const score = (await page.locator('#scores').boundingBox())!;
        for (const image of [page.locator('#journal .dl-photo'), photo, bench]) {
          const rect = (await image.boundingBox())!;
          expect(rect.y).toBeGreaterThanOrEqual(score.y + score.height);
        }
        const panel = page.locator('.dl-score-panel:visible');
        for (const el of [panel.locator('.dl-art'), panel.locator('a'), page.locator('#scores small')]) {
          const clear = await el.evaluate((node) => {
            node.scrollIntoView({ block: 'center' });
            const r = node.getBoundingClientRect();
            return node.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
          });
          expect(clear).toBe(true);
        }
      }
      await training.scrollIntoViewIfNeeded();
      await page.screenshot({ path: info.outputPath('training.png') });
    });
  }
}

test.describe('mobile home navigation', () => {
  test.use({ hasTouch: true, reducedMotion: 'reduce' });

  for (const path of ['/', '/de']) {
    test(`outside taps dismiss the menu and the bar links stay tappable at ${path}`, async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await page.goto(path);
      const nav = page.locator('.dx-nav');
      const menu = nav.locator('#menu');
      const toggle = nav.locator('#navigation');
      await toggle.tap();
      await expect(menu).toBeVisible();
      for (const link of [
        nav.locator('.dx-nav-home'),
        nav.locator('.dx-button'),
        nav.locator('.dx-menu-close'),
        menu.locator('a').first(),
      ]) {
        const hit = await link.evaluate((el) => {
          const { x, y, width, height } = el.getBoundingClientRect();
          return el.contains(document.elementFromPoint(x + width / 2, y + height / 2));
        });
        expect(hit, link.toString()).toBe(true);
      }
      await page.touchscreen.tap(2, 30);
      await expect(menu).toBeHidden();
      await toggle.tap();
      await expect(menu).toBeVisible();
      await page.touchscreen.tap(195, 4);
      await expect(menu).toBeHidden();
      await toggle.tap();
      await expect(menu).toBeVisible();
      await page.touchscreen.tap(195, 800);
      await expect(menu).toBeHidden();
    });

    test(`the beta label fits between the wordmark and menu control at ${path}`, async ({ page }) => {
      await page.goto(path);
      const nav = page.locator('.dx-nav');
      const current = await nav.locator('.dx-button').innerText();
      // The link token is in px, so also enlarge the text itself and apply custom spacing.
      for (const rule of [
        ':root { font-size: 100% !important }',
        ':root { font-size: 125% !important }',
        '.dx-nav .dx-button { font-size: 1rem !important; letter-spacing: .12em; word-spacing: .16em }',
      ]) {
        await page.evaluate((css) => {
          const sheet = document.styleSheets[0];
          sheet.insertRule(css, sheet.cssRules.length);
        }, rule);
        for (const width of [320, 360, 390, 430]) {
          await page.setViewportSize({ width, height: 844 });
          for (const label of [current, 'Beta beitreten', 'Zur Warteliste']) {
            const boxes = await nav.evaluate((bar, text) => {
              const beta = bar.querySelector('.dx-button')!;
              beta.textContent = text;
              const home = bar.querySelector('.dx-nav-home')!.getBoundingClientRect();
              const cta = beta.getBoundingClientRect();
              const toggle = bar.querySelector('#navigation')!.getBoundingClientRect();
              // The laid-out text in fractional pixels: scrollWidth rounds, Linux rounds glyph advances.
              const range = document.createRange();
              range.selectNodeContents(beta);
              const ink = range.getBoundingClientRect();
              const r = (n: number) => Math.round(n * 10) / 10;
              return {
                wordmarkGap: cta.left - home.right,
                toggleGap: toggle.left - cta.right,
                text: [r(ink.left - cta.left), r(cta.right - ink.right), r(toggle.left - ink.right)],
                width: toggle.width,
                height: toggle.height,
                inside:
                  toggle.left >= 0 &&
                  toggle.top >= 0 &&
                  toggle.right <= innerWidth &&
                  toggle.bottom <= innerHeight,
                overflow: document.documentElement.scrollWidth - innerWidth,
              };
            }, label);
            const context = `${width}px, ${label}, text insets and toggle gap ${boxes.text}, ${rule}`;
            expect(boxes.wordmarkGap, context).toBeGreaterThanOrEqual(0);
            expect(boxes.toggleGap, context).toBeGreaterThanOrEqual(0);
            // The text stays inside the button (1px for rounding) and clear of the menu control.
            expect(Math.min(boxes.text[0], boxes.text[1]), context).toBeGreaterThanOrEqual(-1);
            expect(boxes.text[2], context).toBeGreaterThan(0);
            expect(boxes, context).toMatchObject({ width: 44, height: 44, inside: true });
            expect(boxes.overflow, context).toBeLessThanOrEqual(0);
          }
        }
      }
    });
  }
});

for (const path of ['/de', '/de/about', '/de/beta']) {
  test(
    'German navigation stays inside the bar with larger text and custom spacing at ' + path,
    async ({ page }) => {
      await page.goto(path);
      const nav = page.locator('.dx-nav');

      const spacing =
        'letter-spacing: .12em !important; word-spacing: .16em !important; line-height: 1.5 !important';
      for (const open of [false, true]) {
        await nav.evaluate((bar, active) => {
          bar.toggleAttribute('data-beta-open', active);
          bar.querySelector('.dx-button')!.textContent = active ? 'Beta beitreten' : 'Beta-Infos';
        }, open);
        for (const width of [
          320, 360, 390, 402, 760, 800, 860, 959, 960, 961, 1024, 1120, 1199, 1200, 1440,
        ]) {
          await page.setViewportSize({ width, height: 812 });
          const destinations = nav.locator('.dx-nav-links a');
          const count = path === '/de/beta' ? 3 : 4;
          await expect(destinations).toHaveCount(count);
          await expect(nav.locator('a:visible,button:visible')).toHaveCount(width < 960 ? 3 : count + 3);
          if (width >= 960) {
            const color = path === '/de/beta' ? 'rgb(21, 21, 21)' : 'rgb(255, 255, 255)';
            for (const link of await nav.locator('.dx-nav-panel a').all())
              await expect(link).toHaveCSS('color', color);
          }
          for (const rule of [
            '.dx-nav {}',
            `.dx-nav * { ${spacing} }`,
            '.dx-nav a { font-size: 125% !important }',
            '.dx-nav a { font-size: 125% !important; font-family: Verdana, sans-serif !important }',
            `.dx-nav * { font-family: Verdana, sans-serif !important; ${spacing} }`,
            `.dx-nav * { font-family: Verdana, sans-serif !important; font-size-adjust: .6 !important; ${spacing} }`,
          ]) {
            const result = await nav.evaluate((bar, css) => {
              const sheet = document.styleSheets[0];
              const index = sheet.insertRule(css, sheet.cssRules.length);
              try {
                const bounds = bar.getBoundingClientRect();
                const boxes = Array.from(bar.querySelectorAll('a,button'), (link) =>
                  link.getBoundingClientRect(),
                ).filter((box) => box.width);
                const inside = boxes.every(
                  (box) =>
                    box.left >= bounds.left &&
                    box.right <= bounds.right &&
                    box.top >= bounds.top &&
                    box.bottom <= bounds.bottom,
                );
                const overlap = boxes.some((a, i) =>
                  boxes
                    .slice(i + 1)
                    .some(
                      (b) => a.right > b.left && b.right > a.left && a.bottom > b.top && b.bottom > a.top,
                    ),
                );
                // A wrapped label can overflow its link even when the hit boxes fit.
                const labelsFit = Array.from(bar.querySelectorAll('.dx-nav-links a')).every(
                  (link) => link.scrollWidth <= link.clientWidth && link.scrollHeight <= link.clientHeight,
                );
                const language = bar.querySelector('.dx-language')!;
                const rect = language.getBoundingClientRect();
                const languageHit =
                  !rect.width ||
                  [0.1, 0.5, 0.9].every((fraction) =>
                    language.contains(
                      document.elementFromPoint(
                        rect.left + rect.width * fraction,
                        rect.top + rect.height / 2,
                      ),
                    ),
                  );
                const centered =
                  boxes.length === 3 ||
                  Math.abs((boxes[1].left + boxes[boxes.length - 3].right) / 2 - innerWidth / 2) < 0.5;
                return {
                  inside,
                  overlap,
                  centered,
                  labelsFit,
                  languageHit,
                  overflow: document.documentElement.scrollWidth - innerWidth,
                };
              } finally {
                sheet.deleteRule(index);
              }
            }, rule);
            expect(result, `beta open=${open}, ${width}px, ${rule}`).toEqual({
              inside: true,
              overlap: false,
              centered: true,
              labelsFit: true,
              languageHit: true,
              overflow: 0,
            });
          }
        }
      }
    },
  );
}

test('home menu closes by link or outside tap, with keyboard access in landscape', async ({ page }) => {
  await page.setViewportSize({ width: 568, height: 260 });
  await page.goto('/');
  const toggle = page.locator('#navigation');
  const menu = page.locator('#menu');
  await toggle.focus();
  await page.keyboard.press('Enter');
  await expect(menu).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(menu.locator('a').first()).toBeFocused();
  await menu.locator('[hreflang]').scrollIntoViewIfNeeded();
  await expect(menu.locator('[hreflang]')).toBeInViewport({ ratio: 1 });
  await page.getByRole('link', { name: 'Close menu' }).click();
  await expect(menu).toBeHidden();
  await toggle.click();
  await page.mouse.click(2, 150);
  await expect(menu).toBeHidden();
});
