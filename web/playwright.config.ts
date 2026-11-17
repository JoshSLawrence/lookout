import { defineConfig, devices } from "@playwright/test";

// The end-to-end tests run against a running stack, normally the Compose
// stack in fake mode (`mise run test:e2e`). Point them elsewhere with
// LOOKOUT_E2E_BASE_URL.
const baseURL = process.env.LOOKOUT_E2E_BASE_URL ?? "http://localhost:8080";

// The component gallery, /dev/components, exists only in development, so
// its tests run against a Vite dev server of their own on this port. It
// needs no API: the proxy points at a closed port, so start-up renders at
// once.
const galleryPort = Number(process.env.LOOKOUT_E2E_GALLERY_PORT ?? "8095");

export default defineConfig({
  testDir: "e2e",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  // Screenshots are per platform, and only macOS ones are committed so far
  // (#71 adds Linux ones for CI). A missing one is written, not failed on.
  updateSnapshots: "missing",
  snapshotPathTemplate: "{testDir}/__screenshots__/{testFilePath}/{arg}-{platform}{ext}",
  expect: { toHaveScreenshot: { maxDiffPixelRatio: 0.01 } },
  use: {
    baseURL,
    trace: "retain-on-failure",
  },
  projects: [
    {
      name: "chromium",
      testIgnore: "components.spec.ts",
      use: { ...devices["Desktop Chrome"] },
    },
    {
      name: "components",
      testMatch: "components.spec.ts",
      use: { ...devices["Desktop Chrome"], baseURL: `http://localhost:${String(galleryPort)}` },
    },
  ],
  webServer: {
    command: `pnpm exec vite --port ${String(galleryPort)} --strictPort`,
    url: `http://localhost:${String(galleryPort)}/dev/components`,
    env: { LOOKOUT_DEV_API_URL: "http://127.0.0.1:9" },
    reuseExistingServer: false,
    // Its only output is the proxy failing to reach that closed port.
    stdout: "ignore",
    stderr: "ignore",
  },
});
