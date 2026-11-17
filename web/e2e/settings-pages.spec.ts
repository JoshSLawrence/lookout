import { randomUUID } from "node:crypto";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The Organization settings pages, and the audit log, on the design tokens:
// no WCAG 2.1 AA violations in either theme, dialogs open or not.

const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

// The fake Graph's Contoso connection (docs/setup/entra-connection.md).
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

async function axeViolations(page: Page) {
  // Mid-animation, a fading-in dialog's text has too little contrast. The
  // spinners and skeletons loop for good, so they're left out.
  await page.waitForFunction(() =>
    document
      .getAnimations()
      .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
  );
  // The pages, not the shell's sidebar around them, which has tests of its
  // own.
  const { violations } = await new AxeBuilder({ page })
    .withTags(wcag)
    .exclude('nav[aria-label="Main"]')
    .analyze();
  return violations.map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) }));
}

for (const theme of ["light", "dark"] as const) {
  test(`the settings pages and audit log have no accessibility violations in the ${theme} theme`, async ({
    page,
  }) => {
    test.setTimeout(90_000);
    await page.emulateMedia({ colorScheme: theme });
    const org = unique(`E2E Axe ${theme}`);
    const tenant = `Contoso ${org.suffix}`;
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);

    await test.step("Entra tenants", async () => {
      await orgTab(page, "Entra tenants").click();
      await expect(page.getByText("No Entra tenants yet")).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);

      await page.getByRole("button", { name: "Register an Entra tenant" }).click();
      const form = page.getByRole("form", { name: "Register an Entra tenant" });
      await expect(form).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await form.getByLabel("Tenant ID").fill(randomUUID());
      await form.getByLabel("Display name").fill(tenant);
      await form.getByLabel("Client ID").fill(fakeContoso.clientId);
      await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
      await form.getByRole("button", { name: "Register" }).click();
      const card = page.getByRole("region", { name: tenant });
      await expect(card.getByText("Tenant-wide")).toBeVisible({ timeout: 45_000 });
      expect(await axeViolations(page)).toEqual([]);

      await card.getByRole("button", { name: `Remove ${tenant}` }).click();
      await expect(page.getByRole("form", { name: `Remove ${tenant}` })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(card.getByRole("button", { name: `Remove ${tenant}` })).toBeFocused();
    });

    await test.step("Mail connection", async () => {
      await orgTab(page, "Mail connection").click();
      await expect(page.getByRole("button", { name: "Set up Mail connection" })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await page.getByLabel("Tenant ID").fill(randomUUID());
      await page.getByLabel("Client ID").fill(randomUUID());
      await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
      await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
      await page.getByRole("button", { name: "Set up Mail connection" }).click();
      await expect(page.getByRole("button", { name: "Send test email" })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
    });

    await test.step("Defaults", async () => {
      await orgTab(page, "Defaults").click();
      await expect(page.getByRole("button", { name: "Save defaults" })).toBeVisible();
      // An error and a change waiting to be saved.
      await page.getByRole("textbox", { name: "Rotation threshold (days)" }).fill("abc");
      await expect(page.getByText("Enter a whole number of days.")).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
    });

    await test.step("Audit log", async () => {
      await orgTab(page, "Audit log").click();
      await expect(page.getByRole("row", { name: /Registered the Entra tenant/ })).toBeVisible();
      await page.getByRole("button", { name: "More filters" }).click();
      await page.getByRole("combobox", { name: "Action" }).selectOption("group:connections");
      await expect(page.getByRole("button", { name: /^Remove filter:/ })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
    });
  });
}

test("an Organization admin sets Orphan handling to Report only, and the audit log records it", async ({
  page,
}) => {
  const org = unique("E2E Orphans");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await orgTab(page, "Defaults").click();
  const handling = page.getByRole("combobox", { name: "Orphan handling" });
  await expect(handling).toHaveValue("delete");
  await handling.selectOption("report_only");
  await page.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");

  await page.reload();
  await expect(page.getByRole("combobox", { name: "Orphan handling" })).toHaveValue("report_only");

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Changed the Orphan handling from Delete to Report only/ }),
  ).toBeVisible();
});
