import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import { createOrganization, csrf, fakeContoso, inviteMallory, signIn, unique } from "./helpers";

// An Entra tenant's page, /o/<slug>/entra-tenants/<tenant ID>: its Entra
// connection, app registrations, details and Activity, in tabs a link can
// open. The states the fake Graph can't be made to show, an Insufficient
// connection, a failing sync and one never synced, are the API's answers
// patched, as visual.spec.ts does.

/** Registers a copy of fake Contoso through the API, and returns its page. */
async function registerTenant(page: Page, slug: string, displayName: string) {
  const tenantId = randomUUID();
  const res = await page.request.post(`/api/v1/orgs/${slug}/entra-tenants`, {
    headers: await csrf(page),
    data: { tenantId, displayName, ...fakeContoso },
  });
  expect(res.status()).toBe(201);
  return { tenantId, path: `/o/${slug}/entra-tenants/${tenantId}` };
}

/** Waits until the worker has synced the Entra tenant. */
async function waitForSync(page: Page, slug: string, tenantId: string) {
  await expect
    .poll(
      async () => {
        const res = await page.request.get(`/api/v1/orgs/${slug}/entra-tenants/${tenantId}`);
        const body = (await res.json()) as { sync: { lastSucceededAt: string | null } };
        return body.sync.lastSucceededAt;
      },
      { timeout: 45_000 },
    )
    .not.toBeNull();
}

/** Answers the API's GET of the Entra tenant, and its list, with change applied. */
async function patchTenant(page: Page, tenantId: string, change: (t: Tenant) => void) {
  await page.route(`**/api/v1/orgs/*/entra-tenants/${tenantId}`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const body = (await response.json()) as Tenant;
    change(body);
    await route.fulfill({ response, json: body });
  });
}

interface Tenant {
  writeMode: { mode: string | null; grantedPermissions: string[]; checkedAt: string | null };
  sync: {
    inProgress: boolean;
    lastSucceededAt: string | null;
    lastFullSyncAt: string | null;
    lastError: string | null;
    lastErrorAt: string | null;
    failingSince: string | null;
    lagSeconds: number | null;
  };
  appRegistrationCount: number;
}

function header(page: Page) {
  return page.getByRole("main").locator("header").first();
}

test("an Entra tenant's page opens on its connection, and a link opens each tab", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Tenant page");
  const name = `Contoso ${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const { tenantId, path } = await registerTenant(page, org.slug, name);
  await waitForSync(page, org.slug, tenantId);

  // The list links each Entra tenant's name to its page.
  await page.goto(`/o/${org.slug}/entra-tenants`);
  await page.getByRole("link", { name, exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });
  await expect(crumbs.getByRole("link", { name: "Entra tenants" })).toBeVisible();
  await expect(crumbs.getByText(name)).toHaveAttribute("aria-current", "page");
  await expect(header(page).getByText("Tenant-wide")).toBeVisible();
  await expect(header(page)).toContainText(tenantId);

  const tabs = page.getByRole("tablist", { name });
  await expect(tabs.getByRole("tab")).toHaveText([
    "Connection",
    /^App registrations\s*6$/,
    "Details",
    "Activity",
  ]);
  const connection = page.getByRole("tabpanel", { name: "Connection" });
  await expect(connection.getByRole("region", { name: "Client secret" })).toBeVisible();
  await expect(connection.getByRole("region", { name: "Access" })).toContainText(
    "Application.ReadWrite.All",
  );
  expect(await axeInBothThemes(page)).toEqual([]);

  await page.getByRole("button", { name: `Test the connection to ${name}` }).click();
  await expect(page.getByRole("status").filter({ hasText: "The connection works" })).toBeVisible();

  // Each tab is in the URL, so a reload, or a link, opens it.
  await tabs.getByRole("tab", { name: "Details" }).click();
  await expect(page).toHaveURL(new RegExp(`${path}\\?tab=details$`));
  await page.reload();
  const details = page.getByRole("tabpanel", { name: "Details" });
  await expect(details.getByRole("region", { name: "Sign-in" })).toContainText("Sign-in approved");
  await expect(details).toContainText(fakeContoso.clientId);
  expect(await axeInBothThemes(page)).toEqual([]);

  await page.goto(`${path}?tab=app-registrations`);
  const apps = page.getByRole("tabpanel", { name: /App registrations/ });
  await expect(apps.getByRole("status")).toHaveText("6 app registrations");
  await expect(apps.getByRole("link", { name: "Contoso Payroll API", exact: true })).toBeVisible();

  await page.goto(`${path}?tab=activity`);
  const activity = page.getByRole("tabpanel", { name: "Activity" });
  await expect(activity.getByRole("row", { name: /Registered the Entra tenant/ })).toBeVisible();

  await page.goto(`${path}?tab=nonsense`);
  await expect(tabs.getByRole("tab", { name: "Connection" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

test("the Overview and the audit log open an Entra tenant's page", async ({ page }) => {
  const org = unique("E2E Tenant links");
  const name = `Contoso ${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const { tenantId, path } = await registerTenant(page, org.slug, name);

  await test.step("the audit log names it, a link to its page", async () => {
    await page.goto(`/o/${org.slug}/audit`);
    const row = page.getByRole("row", { name: `Registered the Entra tenant ${name}` });
    // A screen reader hears its kind after its name.
    await row.getByRole("link", { name: `${name}, Entra tenant`, exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  });

  await test.step("the Overview's Callout opens it when its Entra connection has a problem", async () => {
    // The fake Graph can't make a sync fail, so the summary is patched.
    await page.route(
      (url) =>
        url.pathname.endsWith("/app-registration-summary") &&
        url.searchParams.get("includeConnections") === "true",
      async (route) => {
        const response = await route.fetch();
        const summary = (await response.json()) as Record<string, unknown>;
        const problem = {
          connection: "entra",
          name,
          tenantId,
          problem: "sync_failed",
          at: new Date().toISOString(),
        };
        summary.connections = {
          total: 1,
          withProblems: 1,
          mailHasProblems: false,
          keyVaultWithProblems: 0,
          vaultsWithProblems: 0,
          first: problem,
          objects: [problem],
        };
        await route.fulfill({ response, json: summary });
      },
    );
    await page.goto(`/o/${org.slug}`);
    await page
      .getByRole("alert")
      .getByRole("link", { name: `Open ${name}` })
      .click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
  });
});

test("an Entra tenant's page says what stops its sync", async ({ page }) => {
  test.setTimeout(120_000);
  const org = unique("E2E Tenant states");
  const name = `Contoso ${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const { tenantId, path } = await registerTenant(page, org.slug, name);
  await waitForSync(page, org.slug, tenantId);

  await test.step("an Insufficient connection", async () => {
    // As the server records it: a sync it stops keeps its error and counts no
    // failure; failingSince stays as it was.
    await patchTenant(page, tenantId, (t) => {
      t.writeMode = { mode: "insufficient", grantedPermissions: [], checkedAt: t.sync.lastErrorAt };
      t.sync.lastError =
        "Microsoft Graph refused the request (403). Grant the connection Application.Read.All.";
      t.sync.lastErrorAt = new Date().toISOString();
      t.sync.failingSince = null;
    });
    await page.goto(path);
    await expect(header(page).getByText("Insufficient", { exact: true })).toBeVisible();
    await expect(header(page).getByText("Can’t sync")).toBeVisible();
    await expect(header(page)).toContainText("· stopped: write mode Insufficient");
    await expect(header(page).getByText("Last sync failed")).toHaveCount(0);
    await expect(page.getByRole("tabpanel", { name: "Connection" })).toContainText(
      "The connection can’t read every app registration. Grant it Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy, then Test the connection.",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.unrouteAll();
  });

  await test.step("a sync that failed once", async () => {
    const message = "Microsoft Graph throttled the request. Lookout tries again.";
    await patchTenant(page, tenantId, (t) => {
      t.sync.lastError = message;
      t.sync.lastErrorAt = new Date().toISOString();
    });
    await page.goto(path);
    await expect(page.getByText(/^The last sync failed at/).locator("..")).toContainText(message);
    // It isn't failing yet, as the Overview counts it.
    await expect(header(page).getByText("Can’t sync")).toHaveCount(0);
    await expect(header(page)).toContainText("· last sync failed");
    await page.unrouteAll();
  });

  await test.step("a failing sync", async () => {
    const message = "Entra rejected the client secret. Enter a new one with Edit.";
    await patchTenant(page, tenantId, (t) => {
      t.sync.lastError = message;
      t.sync.lastErrorAt = new Date().toISOString();
      t.sync.failingSince = new Date(Date.now() - 20 * 60_000).toISOString();
    });
    await page.goto(`${path}?tab=details`);
    await expect(header(page).getByText("Can’t sync")).toBeVisible();
    await expect(header(page)).toContainText(/failing since/);
    // Between the header and the tabs, whichever is open.
    const notice = page.getByText(/^The last sync failed at/).locator("..");
    await expect(notice).toContainText(message);
    const above = await notice.evaluate((el) => {
      const tabs = document.querySelector('[role="tablist"]');
      return (
        tabs !== null && (tabs.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_PRECEDING) !== 0
      );
    });
    expect(above).toBe(true);
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.unrouteAll();
  });

  await test.step("never synced", async () => {
    await patchTenant(page, tenantId, (t) => {
      t.writeMode = { mode: null, grantedPermissions: [], checkedAt: null };
      t.sync = {
        inProgress: false,
        lastSucceededAt: null,
        lastFullSyncAt: null,
        lastError: null,
        lastErrorAt: null,
        failingSince: null,
        lagSeconds: null,
      };
      t.appRegistrationCount = 0;
    });
    await page.route(
      (url) =>
        url.pathname.startsWith("/api/v1/orgs/") && url.pathname.endsWith("/app-registrations"),
      (route) => route.fulfill({ json: { appRegistrations: [], nextCursor: null, total: 0 } }),
    );
    await page.goto(`${path}?tab=app-registrations`);
    await expect(header(page)).toContainText("· never synced");
    // No count before it has synced.
    await expect(header(page)).not.toContainText("app registrations");
    await expect(header(page).getByText("Write mode not checked yet")).toBeVisible();
    await expect(header(page).getByText("Can’t sync")).toHaveCount(0);
    const apps = page.getByRole("tabpanel", { name: /App registrations/ });
    await expect(apps.getByText("Nothing synced yet")).toBeVisible();
    await expect(apps).toContainText("Lookout syncs within a minute of registering.");
    await page.unrouteAll();
  });
});

test("an Entra tenant that isn't the Organization's has no page", async ({ page }) => {
  const org = unique("E2E Tenant missing");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await page.goto(`/o/${org.slug}/entra-tenants/${randomUUID()}`);
  await expect(
    page.getByRole("heading", { name: "Entra tenant not found", level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("alert")).toBeVisible();
  expect(await axeInBothThemes(page)).toEqual([]);
});

test("only Organization admins see Entra tenants and their pages", async ({ page, browser }) => {
  test.setTimeout(120_000);
  const org = unique("E2E Tenant admins");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const { path } = await registerTenant(page, org.slug, `Contoso ${org.suffix}`);
  const mallory = await inviteMallory(page, browser, org);
  await mallory.goto(path);
  await expect(mallory.getByText(/^Only Organization admins can see/)).toBeVisible();
  await expect(mallory.getByRole("tablist")).toHaveCount(0);
  expect(await axeInBothThemes(mallory)).toEqual([]);
  // Nor the list of them.
  await mallory.goto(`/o/${org.slug}/entra-tenants`);
  await expect(mallory.getByText(/^Only Organization admins can see/)).toBeVisible();
  await expect(mallory.getByRole("table")).toHaveCount(0);
  await mallory.context().close();
});

test("on a phone, an Entra tenant's actions go under its name", async ({ page }) => {
  const org = unique("E2E Tenant phone");
  const name = `Contoso ${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const { path } = await registerTenant(page, org.slug, name);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(path);

  const title = page.getByRole("heading", { name, level: 1 });
  const testButton = page.getByRole("button", { name: `Test the connection to ${name}` });
  const remove = page.getByRole("button", { name: `Remove ${name}` });
  await expect(remove).toBeVisible();
  const [t, b] = [await title.boundingBox(), await testButton.boundingBox()];
  expect(t && b && b.y >= t.y + t.height).toBe(true);
  // Nothing past the window's edge, and the tabs are there to scroll.
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await expect(page.getByRole("tab", { name: "Activity" })).toBeAttached();
  expect(await axeInBothThemes(page)).toEqual([]);

  // Nor at 320px, the narrowest phone, on each tab.
  await page.setViewportSize({ width: 320, height: 700 });
  for (const tab of ["", "?tab=details", "?tab=app-registrations", "?tab=activity"]) {
    await page.goto(`${path}${tab}`);
    await expect(title).toBeVisible();
    await expect(page.getByRole("tabpanel")).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth), tab).toBe(320);
  }
});
