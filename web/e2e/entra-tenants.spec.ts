import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import {
  actAsNewClient,
  createOrganization,
  csrf,
  entraTenantFleet,
  fakeContoso,
  fakeContosoCustomers,
  orgTab,
  unique,
} from "./helpers";

// In fake mode any tenant ID works with fake Contoso's connection
// (fakeContoso), as a copy of the fake Contoso tenant, so each run
// registers an Entra tenant of its own.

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
  const row = page.getByRole("row", { name: new RegExp(name) });
  await expect(row).toBeVisible();
  await expect(row.getByText("Tenant-wide")).toBeVisible({ timeout: 45_000 });
  await expect(row.getByText("Synced", { exact: true })).toBeVisible({ timeout: 45_000 });
  await expect(page.getByRole("status").first()).toHaveText("1 Entra tenant");

  await row.getByRole("button", { name: `Actions for ${name}` }).click();
  await page.getByRole("menuitem", { name: "Test the connection" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: `${name}: The connection works.` }),
  ).toBeVisible();

  // The fake Contoso has approved the fake sign-in app registration, and
  // its page links to the tenant's admin-consent endpoint for it.
  await row.getByRole("link", { name, exact: true }).click();
  await page.getByRole("tab", { name: "Details" }).click();
  const approval = page.getByRole("region", { name: "Sign-in" });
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

  // Removing it from its page goes back to the list, without it.
  await page.getByRole("button", { name: `Remove ${name}` }).click();
  const remove = page.getByRole("dialog").getByRole("form", { name: `Remove ${name}` });
  await remove.getByRole("textbox").fill(name);
  await remove.getByRole("button", { name: "Remove Entra tenant" }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/entra-tenants$`));
  await expect(page.getByText("No Entra tenants yet")).toBeVisible();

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
  await page.getByRole("link", { name, exact: true }).click();
  await page.getByRole("tab", { name: "Details" }).click();
  const approval = page.getByRole("region", { name: "Sign-in" });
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

test("Entra tenants are a table: one, three or ten, those that can't sync first", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Tenant table");
  await signIn(page);
  await createOrganization(page, org);
  const tenantId = randomUUID();
  const res = await page.request.post(`/api/v1/orgs/${org.slug}/entra-tenants`, {
    headers: await csrf(page),
    data: { tenantId, displayName: "Contoso", ...fakeContoso },
  });
  expect(res.status()).toBe(201);
  // The copies below are made from it once it has synced.
  await expect
    .poll(
      async () => {
        const got = await page.request.get(`/api/v1/orgs/${org.slug}/entra-tenants/${tenantId}`);
        return ((await got.json()) as { sync: { lastSucceededAt: string | null } }).sync
          .lastSucceededAt;
      },
      { timeout: 45_000 },
    )
    .not.toBeNull();

  // The fake Graph can't be made to fail, so the list the API answers is
  // made into three or ten, each in a state of its own.
  let n: 1 | 3 | 10 = 1;
  await page.route("**/api/v1/orgs/*/entra-tenants", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as {
      entraTenants: Parameters<typeof entraTenantFleet>[0][];
    };
    const [real] = body.entraTenants;
    if (real) body.entraTenants = entraTenantFleet(real, n);
    await route.fulfill({ response, json: body });
  });
  const names = async () =>
    (await page.getByRole("table", { name: "Entra tenants" }).getByRole("row").all()).length - 1;
  const status = page.getByRole("status").filter({ hasText: /Entra tenants?/ });

  await page.goto(`/o/${org.slug}/entra-tenants`);
  await expect(status).toHaveText("1 Entra tenant");
  expect(await names()).toBe(1);

  n = 3;
  await page.reload();
  await expect(status).toHaveText("3 Entra tenants · 1 can’t sync");
  await expect(
    page.getByRole("table", { name: "Entra tenants" }).getByRole("row").nth(1),
  ).toContainText("Tailspin Toys");
  await expect(page.getByText("1 Entra tenant can’t sync.")).toBeVisible();

  n = 10;
  await page.reload();
  await expect(status).toHaveText("10 Entra tenants · 2 can’t sync · 2 never synced");
  const rows = page.getByRole("table", { name: "Entra tenants" }).getByRole("row");
  await expect(rows.nth(1)).toContainText("Northwind Traders");
  await expect(rows.nth(2)).toContainText("Tailspin Toys");
  await expect(rows.nth(3)).toContainText("Adatum");
  await expect(rows.nth(4)).toContainText("Fabrikam B2C");
  await expect(rows.nth(2)).toContainText("Insufficient");
  await expect(rows.nth(2)).toContainText(/Write mode Insufficient · last synced/);
  await expect(rows.nth(2)).not.toContainText("Last sync failed");
  await expect(rows.nth(4)).toContainText("Never synced");
  // Failing since when, as the Overview says; a sync that failed once
  // isn't counted, and sorts by name.
  await expect(rows.nth(1)).toContainText(/Failing\s*Since/);
  const once = page.getByRole("row", { name: /Contoso B2C/ });
  await expect(once).toContainText("Synced");
  await expect(once).toContainText("Last sync failed");
  await expect(once).not.toContainText("Failing");
  expect(await axeInBothThemes(page)).toEqual([]);

  await page.getByRole("button", { name: "Show only those" }).click();
  await expect(status).toHaveText("2 of 10 Entra tenants · 2 can’t sync · 2 never synced");
  expect(await names()).toBe(2);
  await page.getByRole("button", { name: "Show all" }).click();
  expect(await names()).toBe(10);

  // On a phone, all but the menu go under the name, and nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole("columnheader", { name: "Sync" })).toHaveCount(0);
  await expect(rows.nth(1)).toContainText("41 app registrations");
  await expect(
    rows.nth(1).getByRole("button", { name: "Actions for Northwind Traders" }),
  ).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await axeInBothThemes(page)).toEqual([]);
  // Nor at 320px, the narrowest phone.
  await page.setViewportSize({ width: 320, height: 700 });
  await expect(rows.nth(1)).toContainText("41 app registrations");
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
});

test("an Entra tenant without delta queries has list syncs, and its page says so", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E List sync");
  await signIn(page);
  await createOrganization(page, org);
  const tenantId = randomUUID();
  const name = `Contoso Customers ${org.suffix}`;
  const res = await page.request.post(`/api/v1/orgs/${org.slug}/entra-tenants`, {
    headers: await csrf(page),
    data: { tenantId, displayName: name, ...fakeContosoCustomers },
  });
  expect(res.status()).toBe(201);
  // Its first sync falls back to a list sync, and passes.
  await expect
    .poll(
      async () => {
        const got = await page.request.get(`/api/v1/orgs/${org.slug}/entra-tenants/${tenantId}`);
        return ((await got.json()) as { sync: { mode: string; lastSucceededAt: string | null } })
          .sync;
      },
      { timeout: 45_000 },
    )
    .toMatchObject({ mode: "list", lastSucceededAt: expect.any(String) });

  // The table says so under Synced, with no column or Pill of its own.
  await page.goto(`/o/${org.slug}/entra-tenants`);
  const row = page.getByRole("row", { name: new RegExp(name) });
  await expect(row).toContainText("Synced");
  await expect(row).toContainText(/ago · list sync/);

  // Its page says which sync, how often, why, and how to undo it.
  await row.getByRole("link", { name }).click();
  const access = page.getByRole("tabpanel", { name: "Connection" }).getByRole("region", {
    name: "Access",
  });
  await expect(access).toContainText("List sync, every 5 minutes");
  await expect(access).toContainText(
    "This Entra tenant has no delta queries, so Lookout reads every app registration each time.",
  );
  await expect(access).toContainText(
    "Test the connection, or save it, to try a delta query again.",
  );
  await expect(access).toContainText("Not offered in this Entra tenant");
  await expect(page.locator("body")).not.toContainText("B2C");
  expect(await axeInBothThemes(page)).toEqual([]);

  // Testing the connection tries a delta query again: still refused, it
  // stays on list sync, and the test passes.
  await page.getByRole("button", { name: `Test the connection to ${name}` }).click();
  const result = page.getByRole("status").filter({ hasText: "The connection works." });
  await expect(result).toContainText(
    "Microsoft Graph still refuses delta queries for this Entra tenant, so Lookout keeps a list sync.",
  );
  await expect(access).toContainText("List sync, every 5 minutes");

  // Its Activity says when Lookout switched it.
  await page.getByRole("tab", { name: "Activity" }).click();
  await expect(
    page
      .getByRole("tabpanel", { name: "Activity" })
      .getByText(
        "Switched to list sync: Microsoft Graph refused delta queries for this Entra tenant.",
      ),
  ).toBeVisible();

  // A list sync interval set on the Defaults page is the one it gets.
  await orgTab(page, "Defaults").click();
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("textbox", { name: "List sync interval (seconds)" }).fill("900");
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");
  await page.goto(`/o/${org.slug}/entra-tenants/${tenantId}`);
  await expect(
    page.getByRole("tabpanel", { name: "Connection" }).getByRole("region", { name: "Access" }),
  ).toContainText("List sync, every 15 minutes");
});
