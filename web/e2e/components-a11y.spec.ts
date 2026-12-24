import { expect, test, type Page } from "@playwright/test";

import { defaultPalette, palettes } from "../src/palettes";
import { axeViolations } from "./axe";
import { openGallery } from "./gallery";

// axe's checks of the component gallery, /dev/components, on the Vite dev
// server (see the components project in playwright.config.ts). They're apart
// from components.spec.ts, which has the gallery's other tests, so that CI's
// shards, which run a file whole, can run the two at once.

/** Opens the list of the gallery's choose-one Combobox, and returns its input. */
async function openTeams(page: Page) {
  const teams = page.getByRole("combobox", { name: "Choose one" });
  await teams.focus();
  await page.keyboard.press("ArrowDown");
  await expect(page.getByRole("listbox", { name: "Choose one" })).toBeVisible();
  return teams;
}

for (const palette of palettes) {
  for (const theme of ["light", "dark"] as const) {
    test.describe(`in ${palette.name}, in the ${theme} theme`, () => {
      test.use({ colorScheme: theme });

      // The whole gallery, with each overlay open in a test of its own:
      // axe over the whole gallery takes seconds on a slow runner, so one
      // test of every state could run out of time (#354).
      test.describe("has no accessibility violations", () => {
        test.beforeEach(async ({ page }) => {
          await openGallery(page, palette);
        });

        test("with nothing open", async ({ page }) => {
          expect(await axeViolations(page)).toEqual([]);
        });

        // Each overlay open, in the default scheme only, in both themes: a
        // scheme changes only colours, and contrast.test.ts checks each
        // scheme on every pair of tokens the overlays draw (#433).
        if (palette.id !== defaultPalette) return;

        test("with a dialog open", async ({ page }) => {
          await page.getByRole("button", { name: "Claim…" }).click();
          await expect(
            page.getByRole("dialog", { name: "Claim the app registration Payroll API" }),
          ).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a count's list open in a dialog", async ({ page }) => {
          await page.getByRole("button", { name: "12 Teams" }).click();
          const dialog = page.getByRole("dialog", { name: "Teams that set their own Lifetime" });
          await expect(dialog.getByRole("status")).toHaveText("12 Teams · 2 Locked");
          expect(await axeViolations(page)).toEqual([]);
          await dialog.getByRole("searchbox", { name: "Search Teams" }).fill("commerce");
          await expect(dialog.getByRole("status")).toHaveText("2 of 12 Teams · “commerce”");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a Combobox's list open", async ({ page }) => {
          await openTeams(page);
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a Combobox saying nothing matches", async ({ page }) => {
          const teams = await openTeams(page);
          await teams.fill("zebra");
          await expect(page.getByText("No Teams match “zebra”.").first()).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open", async ({ page }) => {
          await page.getByRole("button", { name: "Leave without saving?…" }).click();
          await expect(page.getByRole("dialog", { name: "Leave without saving?" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open, while a save runs", async ({ page }) => {
          await page
            .getByRole("button", { name: "Leave without saving, while a save runs?…" })
            .click();
          await expect(
            page.getByRole("dialog", { name: "Leave without saving?" }).getByRole("status"),
          ).toHaveText("Saving your change…");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the question on leaving open, after a save failed", async ({ page }) => {
          await page
            .getByRole("button", { name: "Leave without saving, after a save failed?…" })
            .click();
          await expect(
            page.getByRole("dialog", { name: "Leave without saving?" }).getByRole("status"),
          ).toContainText("didn’t save");
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with the working form's save bar showing", async ({ page }) => {
          const form = page.getByRole("form", { name: "Sample settings" });
          await form.getByRole("textbox", { name: "Team name" }).fill("Payments platform");
          await expect(form.getByRole("region", { name: "Unsaved changes" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a menu open", async ({ page }) => {
          await page.getByRole("button", { name: "Account" }).click();
          await expect(page.getByRole("menu")).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        // External links with a description, and a line of text.
        test("with the Help menu open", async ({ page }) => {
          await page.getByRole("button", { name: "Help" }).click();
          await expect(page.getByRole("menu", { name: "Help" })).toBeVisible();
          expect(await axeViolations(page)).toEqual([]);
        });

        test("with a toast showing", async ({ page }) => {
          await page.getByRole("button", { name: "Toast: danger" }).click();
          await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
            "A danger toast.",
          );
          expect(await axeViolations(page, { withToasts: true })).toEqual([]);
        });

        // An info toast with an action, which stays until it's dismissed.
        test("with the notice that a list has changed showing", async ({ page }) => {
          await page.getByRole("button", { name: "Toast: a list has changed" }).click();
          const notice = page.getByRole("region", { name: "Notifications" });
          await expect(notice).toContainText("This list has changed since it loaded.");
          await expect(notice.getByRole("button", { name: "Refresh list" })).toBeVisible();
          expect(await axeViolations(page, { withToasts: true })).toEqual([]);
        });
      });
    });
  }
}
