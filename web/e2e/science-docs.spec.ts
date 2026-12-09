import { expect, test } from '@playwright/test';
import config from '../science-docs/firebase.docs.json' with { type: 'json' };
import { guides } from '../science-docs/topics.mjs';

const baseURL = process.env.DOCS_BASE_URL;
test.skip(!baseURL, 'Run against the docs Hosting emulator');
test.use({ baseURL });

const csp = config.hosting.headers[0].headers.find(({ key }) => key === 'Content-Security-Policy')!.value;
function expectDocsCsp(header: string | undefined) {
  expect(header).toBe(csp);
  const directives = header!.split(';').map((part) => part.trim().split(/\s+/));
  const expected = {
    'default-src': ["'none'"],
    'script-src': ["'none'"],
    'style-src': ["'self'"],
    'img-src': ["'self'"],
    'connect-src': ["'none'"],
    'object-src': ["'none'"],
    'base-uri': ["'none'"],
    'form-action': ["'none'"],
    'frame-ancestors': ["'none'"],
  };
  for (const [required, expectedValues] of Object.entries(expected)) {
    const matches = directives.filter(([name]) => name.toLowerCase() === required);
    expect(
      matches.map(([, ...values]) => values),
      required,
    ).toEqual([expectedValues]);
  }
}

for (const path of ['/', '/overview', '/topics', ...guides.map(({ id }) => '/' + id)]) {
  test(`serves ${path} with the docs headers`, async ({ request }) => {
    const response = await request.get(path, { maxRedirects: 0 });
    expect(response.status()).toBe(200);
    expectDocsCsp(response.headers()['content-security-policy']);
    expect(response.headers()['referrer-policy']).toBe('no-referrer');
    expect(response.headers()['x-content-type-options']).toBe('nosniff');
  });
}

for (const path of ['/no-such-page', '/science/docs/overview']) {
  test(`serves the docs 404 at ${path}`, async ({ page }) => {
    const response = await page.goto(path);
    expect(response?.status()).toBe(404);
    expectDocsCsp(response?.headers()['content-security-policy']);
    await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible();
  });
}

for (const path of ['/overview', '/readiness']) {
  test(`loads ${path} without a CSP violation`, async ({ page }) => {
    const violations: string[] = [];
    page.on('console', (message) => {
      if (/content.security.policy/i.test(message.text())) violations.push(message.text());
    });
    expect((await page.goto(path))?.status()).toBe(200);
    expect(violations).toEqual([]);
  });
}
