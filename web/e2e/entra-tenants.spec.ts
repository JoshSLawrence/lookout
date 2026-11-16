import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { actAsNewClient } from "./helpers";

// The fake Graph's Contoso connection (docs/setup/entra-connection.md). In
// fake mode any tenant ID works with it, as a copy of the fake Contoso
// tenant, so each run registers an Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

async function signIn(page: Page) {
  await actAsNewClient(page);
  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await page.getByRole("link", { name: /Avery Operator/ }).click();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
}

test("an Organization admin registers an Entra tenant, which syncs", async ({ page }) => {
  const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
  const org = { name: `E2E Entra ${suffix}`, slug: `e2e-entra-${suffix}` };
  const tenantId = randomUUID();
  const name = `Contoso ${suffix}`;

  await signIn(page);
  await page.goto("/platform");
  await page.getByRole("textbox", { name: "Name" }).fill(org.name);
  await page.getByRole("button", { name: "Create Organization" }).click();
  await page
    .getByRole("row", { name: new RegExp(org.name) })
    .getByRole("link", { name: `Open ${org.name}` })
    .click();
  await page
    .getByRole("navigation", { name: "Organization" })
    .getByRole("link", { name: "Entra tenants" })
    .click();

  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(tenantId);
  await form.getByLabel("Display name").fill(name);
  await form.getByLabel("Client ID").fill(fakeContoso.clientId);
  await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();

  // The worker syncs it within seconds, and the page refreshes itself.
  const card = page.getByRole("region", { name });
  await expect(card).toBeVisible();
  await expect(card.getByText("Tenant-wide")).toBeVisible({ timeout: 45_000 });
  await expect(card.getByText(/ago\)/)).toBeVisible({ timeout: 45_000 });

  await card.getByRole("button", { name: `Test the connection to ${name}` }).click();
  await expect(card.getByRole("status")).toContainText("Connection works.");

  await card.getByRole("button", { name: `Remove ${name}` }).click();
  const remove = card.getByRole("form", { name: `Remove ${name}` });
  await remove.getByRole("textbox").fill(name);
  await remove.getByRole("button", { name: "Remove Entra tenant" }).click();
  await expect(page.getByRole("region", { name })).toHaveCount(0);

  await page
    .getByRole("navigation", { name: "Organization" })
    .getByRole("link", { name: "Audit log" })
    .click();
  await expect(page.getByRole("row", { name: /Removed the Entra tenant/ })).toBeVisible();
  await expect(page.getByRole("row", { name: /Registered the Entra tenant/ })).toBeVisible();
});
