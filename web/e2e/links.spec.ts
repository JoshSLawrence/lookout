import { expect, test } from "@playwright/test";

import { axeViolations } from "./axe";
import { createOrganization, orgTab, signIn, unique } from "./helpers";

// A link in running text is underlined, not told apart by colour alone
// (WCAG 1.4.1). In dark mode --link is close to --fg, so colour alone would
// fail. The Notifications page points an Organization admin, in a
// sentence, to Defaults' Notification timing and to the Email page.
for (const colorScheme of ["light", "dark"] as const) {
  test.describe(`in the ${colorScheme} theme`, () => {
    test.use({ colorScheme });

    test("links in running text are underlined", async ({ page }) => {
      const org = unique("E2E Links");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);

      await orgTab(page, "Notifications").click();
      const link = page.getByRole("link", { name: "Defaults’ Notification timing" });
      await expect(link).toHaveCSS("text-decoration-line", "underline");
      // The rule has the sentence's links to check.
      await expect(link.locator("xpath=..")).toContainText("and how it sends email");
      expect(await axeViolations(page, { rules: ["link-in-text-block"] })).toEqual([]);
    });

    // A name that opens a page is told from one that doesn't before it's
    // hovered, as a phone has no hover.
    test("names in a table are underlined, in the text's own colour", async ({ page }) => {
      const org = unique("E2E Links");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);
      await orgTab(page, "Members").click();
      const link = page.getByRole("cell").getByRole("link", { name: "Avery Operator" });
      await expect(link).toHaveCSS("text-decoration-line", "underline");
      const colour = await page
        .locator("tbody")
        .first()
        .evaluate((el) => getComputedStyle(el).color);
      await expect(link).toHaveCSS("color", colour);
    });
  });
}
