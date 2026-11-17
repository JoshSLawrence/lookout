import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant (Tenant-wide), so each run registers an
// Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/**
 * Signs Avery in, creates an Organization with a fake Contoso Entra tenant
 * and a Team, claims HR Portal for it, and binds its one client secret,
 * hr-portal, to a Key Vault secret. It waits until the worker has rotated
 * it, so hr-portal is superseded, and returns the binding's card and its
 * list of superseded client secrets.
 */
async function bindHrPortal(page: Page, prefix: string) {
  const org = unique(prefix);
  const team = `Payroll ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();

  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();

  // The worker syncs the Entra tenant; Avery, an Organization admin,
  // claims HR Portal for the Team.
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations.", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(page.getByRole("link", { name: team })).toBeVisible();

  // She binds its one client secret, hr-portal, to a Key Vault secret, and
  // Lookout rotates it at once.
  await page.getByRole("button", { name: "Create a Rotation binding" }).click();
  const form = page.getByRole("form", { name: "Create a Rotation binding" });
  await expect(form.getByLabel("Key Vault secret name")).toHaveValue(
    "contoso-hr-portal-client-secret",
  );
  await form.getByLabel("Vault URI").fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
  await form.getByRole("button", { name: "Create and rotate" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "Created contoso-hr-portal-client-secret." }),
  ).toBeVisible();

  // The worker rotates it: a new current client secret, and hr-portal
  // superseded.
  const card = page.getByRole("listitem", {
    name: "Rotation binding contoso-hr-portal-client-secret",
  });
  const superseded = card.getByRole("list", {
    name: "Superseded client secrets of contoso-hr-portal-client-secret",
  });
  await expect(async () => {
    await page.reload();
    await expect(superseded).toContainText("hr-portal", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  return { card, superseded };
}

test("bind a client secret to Key Vault, see it rotated, and force a rotation", async ({
  page,
}) => {
  // A forced rotation that lands while the previous one is finishing waits
  // for the rotation scheduler, which runs every minute.
  test.setTimeout(150_000);
  const { card, superseded } = await bindHrPortal(page, "E2E Bindings");
  await expect(card).toContainText(/Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);
  await expect(card).not.toContainText("Rotation queued");
  await expect(card).toContainText("Active");
  // Both are managed now.
  await expect(page.getByText("Unmanaged", { exact: true })).toHaveCount(0);

  // A forced rotation supersedes that one too.
  await card
    .getByRole("button", { name: "Force rotation of contoso-hr-portal-client-secret" })
    .click();
  await expect(card.getByRole("status")).toContainText("Rotation queued.");
  await expect(async () => {
    await page.reload();
    await expect(superseded.getByRole("listitem")).toHaveCount(2, { timeout: 2_000 });
  }).toPass({ timeout: 90_000 });

  // Each step is audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    /Bound Contoso HR Portal to the Key Vault secret contoso-hr-portal-client-secret/,
    /Forced a rotation of Contoso HR Portal/,
  ]) {
    await expect(page.getByRole("row", { name: entry })).toBeVisible();
  }
  await expect(
    page.getByRole("row", { name: /Rotated Contoso HR Portal’s client secret/ }),
  ).toHaveCount(2);
});

test("force the cleanup of a superseded client secret, typing the app registration's name", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { card, superseded } = await bindHrPortal(page, "E2E Cleanup");

  // Only the superseded client secret offers it, never the current one.
  await expect(card.getByRole("button", { name: /^Clean up/ })).toHaveCount(1);
  await card.getByRole("button", { name: "Clean up hr-portal" }).click();
  const dialog = card.getByRole("form", {
    name: "Delete the superseded client secret hr-portal",
  });
  // It shows what it deletes: display name, key ID, hint and expiry.
  await expect(dialog).toContainText("Display namehr-portal");
  await expect(dialog).toContainText(/Key ID[0-9a-f-]{36}/);
  await expect(dialog).toContainText(/Hint\w+…/);
  await expect(dialog).toContainText(/Expiry.*Expires in/);

  // Deleting needs the app registration's name, exactly.
  const confirm = dialog.getByLabel("App registration name");
  const remove = dialog.getByRole("button", { name: "Delete from Entra" });
  await expect(remove).toBeDisabled();
  await confirm.fill("contoso hr portal");
  await expect(remove).toBeDisabled();
  await confirm.fill("Contoso HR Portal");
  await expect(remove).toBeEnabled();
  await remove.click();
  await expect(card.getByRole("status")).toContainText(
    "Cleanup queued. Lookout deletes hr-portal from Entra within a minute",
  );

  // The worker deletes it from Entra: the binding no longer tracks it, and
  // the app registration no longer has it.
  await expect(async () => {
    await page.reload();
    await expect(superseded).toHaveCount(0, { timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  await expect(card).toContainText("Active");
  await expect(card).toContainText(/Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);

  // Both steps are audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    /Forced the cleanup of the superseded client secret hr-portal of Contoso HR Portal/,
    /Deleted the superseded client secret hr-portal of Contoso HR Portal from Entra, as forced/,
  ]) {
    await expect(page.getByRole("row", { name: entry })).toBeVisible();
  }
});
