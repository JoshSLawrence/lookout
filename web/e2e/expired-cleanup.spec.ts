import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  createOrganization,
  createTeam,
  orgTab,
  registerFakeContoso,
  signIn,
  unique,
} from "./helpers";

// Cleaning up an app registration's Expired client secrets (#400, slice 1 of
// docs/design/proposals/bulk-actions.md): once a Team has claimed it, a Team
// owner or an Organization admin deletes one from its row, and the worker
// deletes it from Entra and says so in Activity. No Team claims it: the tab
// says to claim it first.

const payroll = "Contoso Payroll API";

/** The app registration's page, open on its Client secrets. */
async function openClientSecrets(page: Page) {
  await orgTab(page, "App registrations").click();
  await page
    .getByRole("row", { name: new RegExp(payroll) })
    .getByRole("link", { name: payroll, exact: true })
    .click();
  await expect(page.getByRole("heading", { name: payroll })).toBeVisible();
  await page.getByRole("tab", { name: /^Client secrets/ }).click();
  return page.getByRole("tabpanel", { name: /^Client secrets/ });
}

/** An Organization with fake Contoso, whose Payroll API has an expired client secret, payroll-old. */
async function setUp(page: Page) {
  const org = unique("E2E Expired cleanup");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await createTeam(page, team);
  await registerFakeContoso(page, { tenantId: randomUUID(), displayName: `Contoso ${org.suffix}` });
  return { org, team };
}

async function claimPayroll(page: Page) {
  await orgTab(page, "App registrations").click();
  const row = page.getByRole("row", { name: new RegExp(payroll) });
  await row.getByRole("button", { name: `Claim ${payroll}` }).click();
  await page
    .getByRole("dialog", { name: `Claim the app registration ${payroll}` })
    .getByRole("button", { name: "Claim for this Team" })
    .click();
  await expect(row).toContainText("Partially managed");
}

test("clean up an expired client secret, once a Team has claimed its app registration", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await setUp(page);

  // No Team claims it: nothing to press, and one line says what to do.
  let secrets = await openClientSecrets(page);
  await expect(secrets.getByRole("row", { name: /payroll-old/ })).toContainText("Expired");
  await expect(secrets).toContainText(
    "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first.",
  );
  await expect(secrets.getByRole("button", { name: /^Clean up/ })).toHaveCount(0);

  await claimPayroll(page);
  secrets = await openClientSecrets(page);
  await expect(secrets).not.toContainText("Claim it first.");
  // One expired: the row's Clean up, and nothing in the header.
  await expect(page.getByRole("button", { name: "Clean up expired…" })).toHaveCount(0);
  const old = secrets.getByRole("row", { name: /payroll-old/ });
  const prod = secrets.getByRole("row", { name: /payroll-prod/ });
  await expect(prod.getByRole("button", { name: /^Clean up/ })).toHaveCount(0);
  await old.getByRole("button", { name: "Clean up the expired client secret payroll-old" }).click();
  const dialog = page.getByRole("dialog", { name: /^Clean up the expired client secret/ });
  await expect(dialog).toContainText(
    `Lookout deletes it from ${payroll} in Entra. It can’t sign in any more, so nothing that works today stops working. This can’t be undone.`,
  );
  await expect(dialog.getByRole("table")).toContainText("payroll-old");
  // Nothing typed, and Enter doesn't delete.
  await expect(dialog.getByRole("button", { name: "Cancel" })).toBeFocused();
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await dialog.getByRole("button", { name: "Delete from Entra" }).click();
  await expect(dialog).toBeHidden();
  await expect(secrets.getByRole("status").first()).toHaveText(
    "Lookout is deleting payroll-old from Entra. Reload the app registration in a minute to see how it went.",
  );
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  // The worker reads Entra, deletes it, and drops it from the mirror.
  await expect(async () => {
    await page.reload();
    await expect(
      page
        .getByRole("tabpanel", { name: /^Client secrets/ })
        .getByRole("row", { name: /payroll-prod/ }),
    ).toBeVisible({ timeout: 2_000 });
    await expect(
      page
        .getByRole("tabpanel", { name: /^Client secrets/ })
        .getByRole("row", { name: /payroll-old/ }),
    ).toHaveCount(0, { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await expect(
    page
      .getByRole("tabpanel", { name: /^Client secrets/ })
      .getByRole("status")
      .first(),
  ).not.toContainText("unmanaged, expired");

  // Activity says who, and which.
  await page.getByRole("tab", { name: "Activity" }).click();
  await expect(page.getByRole("tabpanel", { name: "Activity" })).toContainText(
    /Cleaned up the expired client secret payroll-old of Contoso Payroll API, deleting it from Entra/,
  );
});

test("at phone width, the row's Clean up and its dialog don't scroll sideways", async ({
  page,
}) => {
  test.setTimeout(120_000);
  await setUp(page);
  await claimPayroll(page);
  // Open at desktop width, where the sidebar is, then narrow it.
  const secrets = await openClientSecrets(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  const cleanUp = secrets
    .getByRole("row", { name: /payroll-old/ })
    .getByRole("button", { name: "Clean up the expired client secret payroll-old" });
  await expect(cleanUp).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await cleanUp.click();
  const dialog = page.getByRole("dialog", { name: /^Clean up the expired client secret/ });
  await expect(dialog.getByRole("button", { name: "Delete from Entra" })).toBeVisible();
  expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
});
