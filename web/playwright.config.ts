import { defineConfig, devices } from '@playwright/test';

// End-to-end tests against the Firebase Hosting emulator with the generated firebase.json
// (npm run e2e:hosting starts it around them, web D19), so routes, headers, CSP and the
// app-link fallback are tested as Hosting serves them. BASE_URL points them elsewhere.
export default defineConfig({
  testDir: 'e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: process.env.BASE_URL ?? 'http://localhost:8080',
    trace: 'retain-on-failure',
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 900 } } },
    {
      name: 'webkit',
      testMatch: ['**/atlas-keyboard.spec.ts', '**/atlas-topic-motion.spec.ts'],
      use: { ...devices['Desktop Safari'] },
    },
    { name: 'phone', use: { ...devices['Pixel 7'] } },
  ],
});
