import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";

import { createOrganization, signIn, unique } from "./helpers";

// A link in running text is underlined, not told apart by colour alone
// (WCAG 1.4.1). In dark mode --link is close to --fg, so colour alone would
// fail. The Account page lists the Account's Organizations as such links.
for (const colorScheme of ["light", "dark"] as const) {
  test.describe(`in the ${colorScheme} theme`, () => {
    test.use({ colorScheme });

    test("links in running text are underlined", async ({ page }) => {
      const org = unique("E2E Links");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);

      await page.goto("/account");
      const link = page.getByRole("link", { name: org.name, exact: true });
      await expect(link).toHaveCSS("text-decoration-line", "underline");
      const { violations } = await new AxeBuilder({ page })
        .withRules(["link-in-text-block"])
        .analyze();
      expect(violations.map((v) => v.nodes.map((n) => n.target.join(" ")))).toEqual([]);
    });
  });
}
