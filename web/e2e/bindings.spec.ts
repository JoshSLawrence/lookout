import { randomUUID } from "node:crypto";

import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant (Tenant-wide), so each run registers an
// Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

test("bind a client secret to Key Vault, see it rotated, and force a rotation", async ({
  page,
}) => {
  // A forced rotation that lands while the previous one is finishing waits
  // for the rotation scheduler, which runs every minute.
  test.setTimeout(150_000);
  const org = unique("E2E Bindings");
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
