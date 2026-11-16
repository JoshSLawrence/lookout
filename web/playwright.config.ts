import { defineConfig, devices } from "@playwright/test";

// The end-to-end tests run against a running stack, normally the Compose
// stack in fake mode (`mise run test:e2e`). Point them elsewhere with
// LOOKOUT_E2E_BASE_URL.
const baseURL = process.env.LOOKOUT_E2E_BASE_URL ?? "http://localhost:8080";

export default defineConfig({
  testDir: "e2e",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  use: {
    baseURL,
    trace: "retain-on-failure",
  },
  projects: [{ name: "chromium", use: { ...devices["Desktop Chrome"] } }],
});
