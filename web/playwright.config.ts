import { defineConfig, devices } from "@playwright/test"

// Browser tests of the web UI against a scratch Legato that e2e/global-setup.ts
// builds and starts (docs/agents/scratch-instance.md), and global-teardown.ts
// stops and removes. Run with pnpm run test:e2e.
export default defineConfig({
  testDir: "./e2e",
  globalSetup: "./e2e/global-setup.ts",
  globalTeardown: "./e2e/global-teardown.ts",
  // One scratch Legato serves every test.
  workers: 1,
  fullyParallel: false,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: [["list"]],
  use: {
    ...devices["Desktop Chrome"],
    // The PWA's service worker has nothing to do with these tests.
    serviceWorkers: "block",
    trace: "retain-on-failure",
  },
})
