import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeViolations } from "./axe";
import {
  allowUnregisteredVaults,
  createOrganization,
  createTeam,
  fakeContoso,
  orgTab,
  signIn,
  unique,
} from "./helpers";

// Transferring an app registration to another Team (#408): its Rotation
// binding goes with it, and both Teams' Activity says so.

const kvName = "contoso-hr-portal-client-secret";

/**
 * Signs Avery in, creates an Organization with a fake Contoso Entra tenant
 * and two Teams, and claims HR Portal for the first, with a Rotation
 * binding, leaving its page open. Avery, who created both Teams, owns them.
 */
async function hrPortalWithABinding(page: Page) {
  const org = unique("E2E Transfer");
  const from = `Payroll ${org.suffix.slice(-6)}`;
  const to = `Identity ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await allowUnregisteredVaults(page, org.slug);

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();
  await createTeam(page, from);
  await createTeam(page, to);

  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  const claim = page.getByRole("dialog", { name: /Claim the app registration/ });
  await claim.getByRole("combobox", { name: "Team" }).fill(from);
  await page.getByRole("option", { name: from }).click();
  await claim.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(
    page.getByRole("main").locator("header").getByRole("link", { name: from }),
  ).toBeVisible();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await page.getByRole("button", { name: "Create a Rotation binding" }).click();
  const form = page.getByRole("form", { name: "Create a Rotation binding" });
  await form.getByLabel("Vault URI").fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
  await form.getByRole("button", { name: "Create and rotate" }).click();
  await expect(page.getByRole("status").filter({ hasText: /^Created / })).toBeVisible();
  return { org, from, to };
}

/** Opens the Transfer dialog and chooses the Team to give it to. */
async function openTransfer(page: Page, to: string) {
  await page.getByRole("button", { name: "Transfer Contoso HR Portal" }).click();
  const dialog = page.getByRole("dialog", { name: /Transfer the app registration/ });
  await expect(dialog.getByRole("button", { name: "Transfer", exact: true })).toBeDisabled();
  await dialog.getByRole("combobox", { name: "Team" }).fill(to);
  await page.getByRole("option", { name: to }).click();
  await expect(dialog.getByRole("table", { name: "Rotation bindings that move" })).toBeVisible();
  return dialog;
}

test("transfer an app registration to another Team, with its Rotation binding, at desktop and phone width", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { from, to } = await hrPortalWithABinding(page);

  const appUrl = page.url();
  const dialog = await openTransfer(page, to);
  await expect(dialog).toContainText(
    `Transfer it from the ${from} Team to the ${to} Team? Its 1 Rotation binding and its Notes go with it`,
  );
  await expect(dialog.getByRole("row", { name: new RegExp(kvName) })).toContainText("No change.");
  expect(await axeViolations(page)).toEqual([]);
  await dialog.getByRole("button", { name: "Transfer", exact: true }).click();
  // The toast, in the Notifications region.
  const toasts = page.getByRole("region", { name: "Notifications" });
  await expect(toasts).toContainText(`Transferred Contoso HR Portal to the ${to} Team.`);
  await expect(toasts).toContainText("Its Rotation binding went with it.");
  await expect(dialog).toHaveCount(0);
  const header = page.getByRole("main").locator("header").first();
  await expect(header.getByRole("link", { name: to })).toBeVisible();
  // The binding stayed.
  await expect(page.getByRole("tab", { name: /^Rotation bindings, 1$/ })).toBeVisible();

  // Its entry is in the giving Team's Activity too.
  await orgTab(page, "Teams").click();
  await page.getByRole("link", { name: from, exact: true }).click();
  await page.getByRole("tab", { name: "Activity" }).click();
  await expect(
    page.getByRole("row").filter({
      hasText: `Transferred Contoso HR Portal from ${from} to ${to}, with 1 Rotation binding`,
    }),
  ).toBeVisible();

  // On a phone, the dialog fits, its rows blocks, and nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(appUrl);
  await expect(page.getByRole("heading", { level: 1, name: "Contoso HR Portal" })).toBeVisible();
  const back = await openTransfer(page, from);
  const box = await back.boundingBox();
  expect(box?.width).toBeLessThanOrEqual(390);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  expect(await axeViolations(page)).toEqual([]);
  await back.getByRole("button", { name: "Transfer", exact: true }).click();
  await expect(header.getByRole("link", { name: from })).toBeVisible();
});
