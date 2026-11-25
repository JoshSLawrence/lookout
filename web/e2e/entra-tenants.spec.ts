import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { actAsNewClient, createOrganization, orgTab, unique } from "./helpers";

// The fake Graph's Contoso connection (docs/setup/entra-connection.md). In
// fake mode any tenant ID works with it, as a copy of the fake Contoso
// tenant, so each run registers an Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

// The fake Tailspin Toys connection, whose tenant hasn't approved the fake
// sign-in app registration.
const fakeTailspin = {
  clientId: "7d2e3f40-5162-4c73-8d84-e9f0a1b2c3d4",
  clientSecret: "fake-tailspin-connection-secret",
};

// The fake sign-in app registration's client ID (config.FakeSignInClientID).
const fakeSignInClientId = "6f1d3a0e-7c2b-4e8a-9d55-0c4b7e2f9a13";

async function signIn(page: Page) {
  await actAsNewClient(page);
  await page.goto("/");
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
  await expect(card.getByRole("status")).toHaveText(/^The connection works\. /);

  // The fake Contoso has approved the fake sign-in app registration, and
  // the card links to the tenant's admin-consent endpoint for it.
  const approval = card.getByRole("group", { name: `Sign-in approval of ${name}` });
  await expect(approval.getByText("Sign-in approved")).toBeVisible();
  await expect(approval).toContainText(
    "People from this tenant may need an admin to approve Lookout’s sign-in first.",
  );
  const link = approval.getByRole("link", { name: /adminconsent/ });
  const href = new URL((await link.getAttribute("href")) ?? "");
  expect(href.origin + href.pathname).toBe(
    `https://login.microsoftonline.com/${tenantId}/v2.0/adminconsent`,
  );
  expect(href.searchParams.get("client_id")).toBe(fakeSignInClientId);
  expect(href.searchParams.get("redirect_uri")).toMatch(/\/api\/v1\/auth\/callback$/);
  expect(href.searchParams.get("scope")).toBe("openid profile email");

  await card.getByRole("button", { name: `Remove ${name}` }).click();
  // It asks in a dialog, outside the card.
  const remove = page.getByRole("dialog").getByRole("form", { name: `Remove ${name}` });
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

test("an Entra tenant that hasn't approved Lookout's sign-in says so", async ({ page }) => {
  const org = unique("E2E Approval");
  const name = `Tailspin ${org.suffix}`;

  await signIn(page);
  await createOrganization(page, org);
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(randomUUID());
  await form.getByLabel("Display name").fill(name);
  await form.getByLabel("Client ID").fill(fakeTailspin.clientId);
  await form.getByLabel("Client secret").fill(fakeTailspin.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();

  // Unknown until the worker checks, within seconds.
  const approval = page
    .getByRole("region", { name })
    .getByRole("group", { name: `Sign-in approval of ${name}` });
  await expect(approval.getByText("Not yet approved")).toBeVisible({ timeout: 45_000 });
  await expect(approval).toContainText("Need admin approval");
  await expect(approval.getByRole("button", { name: /Copy the admin-consent link/ })).toBeVisible();
});

test("Entra's return from an admin-consent link says the approval went through", async ({
  page,
}) => {
  await page.goto(`/api/v1/auth/callback?admin_consent=True&tenant=${randomUUID()}`);
  await expect(page).toHaveURL(/\/sign-in\?notice=sign_in_approved$/);
  await expect(page.getByRole("status")).toContainText(
    "Lookout’s sign-in is approved for your organization",
  );
  await expect(page.getByRole("link", { name: "Sign in with Microsoft" })).toBeVisible();
});
