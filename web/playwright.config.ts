import { defineConfig, devices } from "@playwright/test";

// The end-to-end tests run against a running stack, normally the Compose
// stack in fake mode (`mise run test:e2e`). Point them elsewhere with
// LOOKOUT_E2E_BASE_URL.
const baseURL = process.env.LOOKOUT_E2E_BASE_URL ?? "http://localhost:8080";

// The component gallery, /dev/components, exists only in development, so
// the components projects run against a Vite dev server of their own. Its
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

// The screenshot tests, tagged @visual, run in the visual projects, whose
// browser is in the pinned Playwright container that `mise run test:e2e`
// starts (mise-tasks/.lib/lookout.sh). So their baselines match on every
// machine and in CI. The browser reaches the stack and the gallery on this
// machine's localhost through the connection. Without the container those
// tests fail, and say how to run them (e2e/helpers.ts).
const screenshotBrowser = process.env.LOOKOUT_E2E_BROWSER_WS;
const visual = {
  ...devices["Desktop Chrome"],
  connectOptions: screenshotBrowser
    ? { wsEndpoint: screenshotBrowser, exposeNetwork: "<loopback>" }
    : undefined,
  locale: "en-US",
  timezoneId: "UTC",
};
// No platform in the name: every baseline comes from the container.
const visualSnapshots = "{testDir}/__screenshots__/{testFilePath}/{arg}{ext}";

/**
 * Whether this run includes a components project: with no --project, or
 * with one naming one.
 */
function runsComponents(argv: string[]) {
  const projects = argv.flatMap((arg, i) => {
    if (arg.startsWith("--project=")) return [arg.slice("--project=".length)];
    if (arg === "--project") return argv[i + 1] === undefined ? [] : [argv[i + 1]];
    return [];
  });
  return (
    projects.length === 0 ||
    projects.includes("components") ||
    projects.includes("components-2x") ||
    projects.includes("components-1.1x") ||
    projects.includes("engines-webkit") ||
    projects.includes("engines-firefox") ||
    projects.includes("components-visual")
  );
}

export default defineConfig({
  testDir: "e2e",
  // Tests in one file run side by side too, unless their project says not
  // to: each makes the Organizations and addresses it uses.
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  // GitHub's runners have 2 cores, of which Playwright would use half.
  // Elsewhere, half of the cores.
  workers: process.env.CI ? 2 : undefined,
  reporter: process.env.CI ? [["list"], ["html", { open: "never" }]] : "list",
  // The baselines render in the same pinned container they're compared in,
  // so the comparison can be strict: Playwright's default per-pixel
  // threshold, 0.2, lets a darker or lighter accent through unseen. A small
  // change to every colour still stays inside 0.1, so components.spec.ts
  // checks the components' colours exactly, and after a deliberate change
  // to the tokens `mise run test:e2e --update-snapshots --all` rewrites
  // every baseline.
  expect: { toHaveScreenshot: { threshold: 0.1, maxDiffPixels: 50 } },
  use: {
    baseURL,
    trace: "retain-on-failure",
  },
  projects: [
    // First, as its tests take longest one after another, and the rest can
    // run beside them.
    {
      name: "visual",
      testIgnore: "components.spec.ts",
      grep: /@visual/,
      // The key pages' tests share an Organization, whose Entra tenant, with
      // its fixed ID, can only be registered once.
      fullyParallel: false,
      snapshotPathTemplate: visualSnapshots,
      use: visual,
    },
    // The scale test measures the layout of every page with long names. A
    // row's height depends on the fonts, and the mono font is the system's,
    // so it runs in the pinned container's browser too, and measures the
    // same on every machine and in CI. No screenshots.
    {
      name: "scale",
      testMatch: "scale.spec.ts",
      use: visual,
    },
    {
      name: "chromium",
      testIgnore: [
        "components.spec.ts",
        "name-ellipsis.spec.ts",
        "emails.spec.ts",
        "scale.spec.ts",
      ],
      grepInvert: /@visual/,
      use: { ...devices["Desktop Chrome"] },
    },
    {
      name: "components",
      testMatch: ["components.spec.ts", "name-ellipsis.spec.ts"],
      grepInvert: /@visual|@engines/,
      use: { ...devices["Desktop Chrome"], baseURL: `http://localhost:${String(galleryPort)}` },
    },
    // name-ellipsis.spec.ts's tests tagged @density, also on a display of
    // twice the density, and at 1.1, as a browser zoomed to 110%. The
    // browser has to start at that density, which a page's
    // deviceScaleFactor doesn't do: the text is laid out in device pixels
    // only then. So it's a browser launched here, not the pinned
    // container's, which is started elsewhere; its tests compare the page
    // with itself, not with baselines.
    ...(
      [
        ["components-2x", "2"],
        ["components-1.1x", "1.1"],
      ] as const
    ).map(([name, density]) => ({
      name,
      testMatch: "name-ellipsis.spec.ts",
      grep: /@density/,
      use: {
        ...devices["Desktop Chrome"],
        viewport: null,
        deviceScaleFactor: undefined,
        launchOptions: { args: [`--force-device-scale-factor=${density}`] },
        baseURL: `http://localhost:${String(galleryPort)}`,
      },
    })),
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
    // name-ellipsis.spec.ts's tests tagged @engines, in WebKit and
    // Firefox, from the pinned container too, which has their browsers: a
    // name's ellipsis in the browsers that aren't Chromium.
    ...(["webkit", "firefox"] as const).map((browserName) => ({
      name: `engines-${browserName}`,
      testMatch: "name-ellipsis.spec.ts",
      grep: /@engines/,
      use: {
        ...devices[browserName === "webkit" ? "Desktop Safari" : "Desktop Firefox"],
        connectOptions: visual.connectOptions,
        locale: "en-US",
        timezoneId: "UTC",
        baseURL: `http://localhost:${String(galleryPort)}`,
      },
    })),
    {
      name: "components-visual",
      testMatch: "components.spec.ts",
      grep: /@visual/,
      snapshotPathTemplate: visualSnapshots,
      use: { ...visual, baseURL: `http://localhost:${String(galleryPort)}` },
    },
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
