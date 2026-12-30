import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testMatch: 'flow.spec.ts',
  // Both tests use the same app and database.
  workers: 1,
  // A test that only passes the second time has found something.
  retries: 0,
  forbidOnly: true,
  reporter: 'list',
  // scripts/test.sh copies this folder out of the container when a test fails.
  outputDir: '/tmp/results',
  // Long enough for a slow, busy computer. Nothing waits longer than it has to.
  timeout: 10 * 60_000,
  expect: { timeout: 60_000 },
  use: {
    ...devices['Desktop Chrome'],
    // The name of the service: no port is published.
    baseURL: 'http://api:8080',
    locale: 'tr-TR',
    actionTimeout: 60_000,
    navigationTimeout: 60_000,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
})
