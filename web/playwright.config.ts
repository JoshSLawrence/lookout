import { defineConfig, devices } from "@playwright/test";

// The end-to-end tests run against a running stack, normally the Compose
// stack in fake mode (`mise run test:e2e`). Point them elsewhere with
// LOOKOUT_E2E_BASE_URL.
const baseURL = process.env.LOOKOUT_E2E_BASE_URL ?? "http://localhost:8080";

// The component gallery, /dev/components, exists only in development, so
// the components project runs against a Vite dev server of its own. Its
// port follows the stack's web port, so parallel worktrees, which each have
// their own, don't collide.
const galleryPort = Number(
  process.env.LOOKOUT_E2E_GALLERY_PORT ?? Number(process.env.LOOKOUT_WEB_PORT ?? "8080") + 15,
);

// The email samples' project, emails, runs only when `mise run test:emails`
// has rendered the samples into LOOKOUT_EMAIL_SAMPLES; it needs no server.
// Its browser is in the pinned Playwright container that task starts
// (start_screenshot_browser in mise-tasks/.lib/lookout.sh), so its
// baselines match on every machine and in CI. They render in the same
// container they're compared in, so the comparison is strict: Playwright's
// default per-pixel threshold, 0.2, lets a darker or lighter accent through
// unseen.
const emailSamples = process.env.LOOKOUT_EMAIL_SAMPLES;
const screenshotBrowser = process.env.LOOKOUT_E2E_BROWSER_WS;

/**
 * Whether this run includes the components project: with no --project, or
 * with one naming it.
 */
function runsComponents(argv: string[]) {
  const projects = argv.flatMap((arg, i) => {
    if (arg.startsWith("--project=")) return [arg.slice("--project=".length)];
    if (arg === "--project") return argv[i + 1] === undefined ? [] : [argv[i + 1]];
    return [];
  });
  return projects.length === 0 || projects.includes("components");
}

export default defineConfig({
  testDir: "e2e",
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  snapshotPathTemplate: "{testDir}/__screenshots__/{testFilePath}/{arg}-{platform}{ext}",
  expect: { toHaveScreenshot: { maxDiffPixelRatio: 0.01 } },
  use: {
    baseURL,
    trace: "retain-on-failure",
  },
  projects: [
    {
      name: "chromium",
      testIgnore: ["components.spec.ts", "emails.spec.ts"],
      use: { ...devices["Desktop Chrome"] },
    },
    {
      name: "components",
      testMatch: "components.spec.ts",
      use: { ...devices["Desktop Chrome"], baseURL: `http://localhost:${String(galleryPort)}` },
    },
    ...(emailSamples
      ? [
          {
            name: "emails",
            testMatch: "emails.spec.ts",
            // No platform in the name: every baseline comes from the container.
            snapshotPathTemplate: "{testDir}/__screenshots__/{testFilePath}/{arg}{ext}",
            expect: { toHaveScreenshot: { threshold: 0.1, maxDiffPixels: 50 } },
            use: {
              ...devices["Desktop Chrome"],
              connectOptions: screenshotBrowser ? { wsEndpoint: screenshotBrowser } : undefined,
              locale: "en-US",
              timezoneId: "UTC",
            },
          },
        ]
      : []),
  ],
  webServer: runsComponents(process.argv)
    ? {
        command: `pnpm exec vite --port ${String(galleryPort)} --strictPort`,
        url: `http://localhost:${String(galleryPort)}/dev/components`,
        // The gallery needs no API: the proxy points at a closed port, so
        // start-up renders at once.
        env: { LOOKOUT_DEV_API_URL: "http://127.0.0.1:9" },
        // Never another worktree's server: a taken port fails the run.
        reuseExistingServer: false,
        // Its only output is the proxy failing to reach that closed port.
        stdout: "ignore",
        stderr: "ignore",
      }
    : undefined,
});
