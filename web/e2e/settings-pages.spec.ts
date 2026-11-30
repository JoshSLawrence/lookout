import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeViolations } from "./axe";
import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The Organization settings pages, and the audit log, on the design tokens:
// no WCAG 2.1 AA violations in either theme, dialogs open or not.

// The fake Graph's Contoso connection (docs/setup/entra-connection.md).
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

function pageAxeViolations(page: Page) {
  // The pages, not the shell's sidebar around them, which has tests of its
  // own.
  return axeViolations(page, { exclude: 'nav[aria-label="Main"]' });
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
      expect(await pageAxeViolations(page)).toEqual([]);

      await page.getByRole("button", { name: "Register an Entra tenant" }).click();
      const form = page.getByRole("form", { name: "Register an Entra tenant" });
      await expect(form).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
      await form.getByLabel("Tenant ID").fill(randomUUID());
      await form.getByLabel("Display name").fill(tenant);
      await form.getByLabel("Client ID").fill(fakeContoso.clientId);
      await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
      await form.getByRole("button", { name: "Register" }).click();
      const row = page.getByRole("row", { name: new RegExp(tenant) });
      await expect(row.getByText("Tenant-wide")).toBeVisible({ timeout: 45_000 });
      expect(await pageAxeViolations(page)).toEqual([]);

      const actions = row.getByRole("button", { name: `Actions for ${tenant}` });
      await actions.click();
      await page.getByRole("menuitem", { name: "Remove…" }).click();
      await expect(page.getByRole("form", { name: `Remove ${tenant}` })).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(actions).toBeFocused();
    });

    await test.step("Mail connection", async () => {
      await orgTab(page, "Email").click();
      await expect(page.getByRole("form", { name: "Mail connection" })).toContainText("Not set up");
      expect(await pageAxeViolations(page)).toEqual([]);
      await page.getByLabel("Tenant ID").fill(randomUUID());
      await page.getByLabel("Client ID").fill(randomUUID());
      await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
      await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
      await page
        .getByRole("form", { name: "Mail connection" })
        .getByRole("button", { name: "Save" })
        .click();
      await expect(page.getByRole("button", { name: "Send test email" })).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
    });

    await test.step("Defaults", async () => {
      await orgTab(page, "Defaults").click();
      const defaults = page.getByRole("form", { name: "Organization defaults" });
      await expect(
        defaults.getByRole("textbox", { name: "Rotation threshold (days)" }),
      ).toHaveValue("30");
      expect(await pageAxeViolations(page)).toEqual([]);
      // An error and a change waiting to be saved, with the save bar saying so.
      await page.getByRole("textbox", { name: "Rotation threshold (days)" }).fill("abc");
      await expect(page.getByText("Enter a whole number of days.")).toBeVisible();
      await defaults.getByRole("button", { name: "Save" }).click();
      await expect(
        defaults.getByRole("region", { name: "Unsaved changes" }).getByRole("alert"),
      ).toContainText("1 setting needs fixing before this can save.");
      expect(await pageAxeViolations(page)).toEqual([]);
      // Leaving asks first.
      await orgTab(page, "Audit log").click();
      const leave = page.getByRole("dialog", { name: "Leave without saving?" });
      await expect(leave).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
      await leave.getByRole("button", { name: "Discard changes" }).click();
    });

    await test.step("Audit log", async () => {
      // Left with Discard changes, just now.
      await expect(page.getByRole("heading", { level: 1, name: "Audit log" })).toBeVisible();
      await expect(page.getByRole("row", { name: /Registered the Entra tenant/ })).toBeVisible();
      await page.getByRole("button", { name: "More filters" }).click();
      await page.getByRole("combobox", { name: "Action" }).selectOption("group:connections");
      await expect(page.getByRole("button", { name: /^Remove filter:/ })).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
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
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");

  await page.reload();
  await expect(page.getByRole("combobox", { name: "Orphan handling" })).toHaveValue("report_only");

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Changed the Orphan handling from Delete to Report only/ }),
  ).toBeVisible();
});
