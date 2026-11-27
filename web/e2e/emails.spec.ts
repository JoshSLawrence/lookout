import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";

import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

// The email samples, as `mise run test:emails` renders them with the real
// templates (server/internal/notify/samples_test.go) into the directory
// LOOKOUT_EMAIL_SAMPLES names: axe's checks on every one, in light and dark,
// and, for the samples in screenshotted, screenshots at a desktop and a
// phone width, in light and dark, against the baselines in
// __screenshots__/emails.spec.ts. No server: each is loaded with
// setContent. Its browser is the pinned Playwright container's
// (playwright.config.ts), so the baselines match on every machine.

const dir = process.env.LOOKOUT_EMAIL_SAMPLES ?? "";

/** The samples' names: one per <name>.subject.txt the generator wrote. */
function sampleNames(): string[] {
  if (dir === "") return [];
  return readdirSync(dir)
    .filter((f) => f.endsWith(".subject.txt"))
    .map((f) => f.slice(0, -".subject.txt".length))
    .sort();
}

// The brand mark is an inline (CID) part, which a browser can't load, so it
// would show a broken-image icon over its fallback tile. Mail clients show
// the mark, so the screenshots do too.
const mark = `data:image/png;base64,${readFileSync(
  join(import.meta.dirname, "../../server/internal/notify/templates/mark-56.png"),
).toString("base64")}`;

/** A sample's HTML, with its mark as a mail client shows it. */
function sampleHTML(name: string) {
  const html = readFileSync(join(dir, `${name}.html`), "utf8");
  expect(html).toContain('src="cid:lookout-mark"');
  return html.replace('src="cid:lookout-mark"', `src="${mark}"`);
}

// The rules each sample must pass (issue #119). Any rule relaxed for a
// sample would be listed here with its reason; none is.
const axeRules = [
  "color-contrast",
  "heading-order",
  "link-name",
  "image-alt",
  "html-has-lang",
  "document-title",
  "td-has-header",
];

// The samples whose screenshots are compared: between them, every tone of
// pill and callout, every component and the frame, plus the edge cases
// most likely to break a layout. The baselines stay in git for good, so the
// rest, whose templates differ only in words, rely on the Go golden files.
const screenshotted = [
  "heads_up", // info pill, definition table, h2, button
  "rotation_failed", // danger pill and callout
  "deleted_in_entra", // danger callout without an error, a row per Rotation binding
  "expiry_warning_soon", // the expiry pill under 7 days
  "connection_expiry_unknown", // warning pill and callout
  "orphan_reported", // a command as a mono line in a callout
  "check_failing_connection", // every row of a failing check's table, a long callout
  "check_recovered_connection", // success pill, Working again's table and What happens next
  "claim_request_submitted_long", // accent pill, a long neutral callout
  "membership_request_denied", // neutral pill and callout
  "invitation_long_name", // long names in the header, title and table
  "hostile_names", // names HTML must escape
  "team_digest_busy", // the worst-case digest: more needing attention than it lists, big counts, skipped
  "team_digest_all_clear", // nothing needs attention
  "organization_digest", // another time zone, Teams named per item
];

const widths = [600, 375] as const;
const schemes = ["light", "dark"] as const;

test.describe("email samples", () => {
  const names = sampleNames();

  test.beforeEach(() => {
    expect(
      process.env.LOOKOUT_E2E_BROWSER_WS,
      "The email screenshots render in the pinned Playwright container: run them with 'mise run test:emails'.",
    ).toBeTruthy();
  });

  test("the sample directory has samples", () => {
    expect(dir, "Set LOOKOUT_EMAIL_SAMPLES: run these with 'mise run test:emails'.").not.toBe("");
    // One per Kind and variant: TestSamplesCoverEveryKind keeps it so.
    expect(names.length).toBeGreaterThan(20);
    for (const name of screenshotted) expect(names, "a screenshotted sample").toContain(name);
  });

  for (const name of names) {
    test(name, async ({ page }) => {
      const html = sampleHTML(name);
      for (const scheme of schemes) {
        await page.emulateMedia({ colorScheme: scheme });
        for (const width of widths) {
          await page.setViewportSize({ width, height: 800 });
          await page.setContent(html, { waitUntil: "load" });
          if (screenshotted.includes(name)) {
            await expect(page).toHaveScreenshot(`${name}-${String(width)}-${scheme}.png`, {
              fullPage: true,
            });
          }
        }
        const { violations } = await new AxeBuilder({ page }).withRules(axeRules).analyze();
        expect(
          violations.map((v) => ({ rule: v.id, nodes: v.nodes.map((n) => n.target.join(" ")) })),
          `axe in ${scheme}`,
        ).toEqual([]);
      }
    });
  }
});
