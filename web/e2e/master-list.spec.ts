import { randomUUID } from "node:crypto";

import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection. In fake mode any tenant ID works with
// it, as a copy of the fake Contoso tenant, so each run registers an Entra
// tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

test("filter the master list, open an app registration, edit its Note and refresh it", async ({
  page,
}) => {
  const org = unique("E2E Master");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(randomUUID());
  await form.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await form.getByLabel("Client ID").fill(fakeContoso.clientId);
  await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();

  // The worker syncs it within seconds.
  await orgTab(page, "App registrations").click();
  const status = page.getByRole("status");
  await expect(async () => {
    await page.reload();
    await expect(status).toHaveText("6 app registrations.", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });

  // Filter: only the payroll API has an expired client secret.
  await page.getByRole("combobox", { name: "Expired client secrets" }).selectOption("yes");
  await expect(status).toHaveText("1 app registration matches these filters.");
  await expect(page).toHaveURL(/hasExpiredClientSecrets=true/);
  const row = page.getByRole("row", { name: /Contoso Payroll API/ });
  await expect(row).toContainText("Unclaimed");
  await row.getByRole("button", { name: "Show the client secrets of Contoso Payroll API" }).click();
  await expect(page.getByRole("cell", { name: "payroll-old", exact: true })).toBeVisible();

  // The filter survives a reload, so it can be shared.
  await page.reload();
  await expect(status).toHaveText("1 app registration matches these filters.");

  // Open it and write its Note.
  await row.getByRole("link", { name: "Contoso Payroll API" }).click();
  await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
  await page.getByRole("button", { name: "Edit the Note on Contoso Payroll API" }).click();
  const editor = page.getByRole("form", { name: "Edit the Note on Contoso Payroll API" });
  await editor.getByRole("textbox").fill("Ask **the payroll team** first. <b>not bold</b>");
  await editor.getByRole("button", { name: "Save Note" }).click();
  const note = page.getByRole("region", { name: "Note on Contoso Payroll API" });
  await expect(note.locator("strong")).toHaveText("the payroll team");
  await expect(note.locator("b")).toHaveCount(0);
  await expect(note).toContainText("by Avery Operator");

  // Refresh it from Entra, once.
  await page.getByRole("button", { name: "Refresh from Entra" }).click();
  await expect(page.getByText("Refreshed from Entra.")).toBeVisible();
  await expect(page.getByText("Last refreshed")).toBeVisible();
  await page.getByRole("button", { name: "Refresh from Entra" }).click();
  await expect(page.getByText(/at most once every 10 seconds/)).toBeVisible();

  // The edit is audited.
  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Edited the Note on Contoso Payroll API/ }),
  ).toBeVisible();
});
