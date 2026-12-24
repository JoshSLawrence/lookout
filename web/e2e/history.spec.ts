import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import {
  builtInSchedule,
  allowUnregisteredVaults,
  createOrganization,
  csrf,
  entraTenantFleet,
  fakeContoso,
  inviteMallory,
  orgTab,
  signIn,
  unique,
} from "./helpers";

// The browser's own Back and Forward return a person to where they were
// (docs/design/direction.md §3, Back and Forward): what they're reading is
// in the URL, a tab opens a history entry, and a filter, search or sort
// changes the one they're on. Each test sets a view, leaves it, and goes
// Back and Forward with page.goBack() and page.goForward(), as the browser's
// buttons do.

interface AppRegistrations {
  appRegistrations: {
    id: string;
    displayName: string;
    clientSecrets: { id: string; keyId: string }[];
  }[];
}

/**
 * Signs in as an Organization admin of a new Organization, with a Team,
 * Payments, and, with tenant, a synced copy of fake Contoso whose Contoso
 * Payroll API Payments has claimed. Set up through the API.
 */
async function setUp(page: Page, { tenant = false } = {}) {
  const org = unique("E2E History");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const api = `/api/v1/orgs/${org.slug}`;
  const headers = await csrf(page);
  const team = await page.request.post(`${api}/teams`, { headers, data: { name: "Payments" } });
  expect(team.status()).toBe(201);
  const { id: teamId } = (await team.json()) as { id: string };
  const o = `/o/${org.slug}`;
  const paths = { org, api, o, team: `${o}/teams/${teamId}` };
  if (!tenant) return { ...paths, tenant: undefined };

  const tenantId = randomUUID();
  const registered = await page.request.post(`${api}/entra-tenants`, {
    headers,
    data: { tenantId, displayName: "Contoso", ...fakeContoso },
  });
  expect(registered.status()).toBe(201);
  const list = async () =>
    ((await (await page.request.get(`${api}/app-registrations`)).json()) as AppRegistrations)
      .appRegistrations;
  // The worker syncs it within seconds.
  await expect.poll(async () => (await list()).length, { timeout: 45_000 }).toBe(6);
  const payroll = (await list()).find((a) => a.displayName === "Contoso Payroll API");
  if (!payroll) throw new Error("Fake Contoso has no Contoso Payroll API");
  const claimed = await page.request.post(`${api}/app-registrations/${payroll.id}/claim`, {
    headers,
    data: { teamId },
  });
  expect(claimed.status()).toBe(200);
  return {
    ...paths,
    tenant: {
      path: `${o}/entra-tenants/${tenantId}`,
      payroll: { ...payroll, path: `${o}/app-registrations/${payroll.id}` },
    },
  };
}

/** Opens the Organization's Overview, the page every test starts from. */
async function openOverview(page: Page, org: { name: string; slug: string }) {
  await page.goto(`/o/${org.slug}`);
  await expect(page.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
}

/** A URL that is path, with search exactly, or none. */
function at(path: string, search = "") {
  const escape = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return new RegExp(`${escape(path)}${escape(search)}$`);
}

async function back(page: Page, url: RegExp) {
  await page.goBack();
  await expect(page).toHaveURL(url);
}

async function forward(page: Page, url: RegExp) {
  await page.goForward();
  await expect(page).toHaveURL(url);
}

/** Expects the tab whose name starts with name to be the open one. */
async function expectTab(page: Page, name: string) {
  await expect(page.getByRole("tab", { name: new RegExp(`^${name}`) })).toHaveAttribute(
    "aria-selected",
    "true",
  );
}

async function openTab(page: Page, name: string) {
  await page.getByRole("tab", { name: new RegExp(`^${name}`) }).click();
  await expectTab(page, name);
}

/** The heading of the page open, such as an app registration's name. */
function heading(page: Page, name: string) {
  return page.getByRole("heading", { level: 1, name });
}

test.describe("a Team's page", () => {
  test("Back returns to its tab from the app registration it opened (#300)", async ({ page }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    if (!payroll) throw new Error("No tenant");
    await openOverview(page, p.org);
    await orgTab(page, "Teams").click();
    await page.getByRole("main").getByRole("link", { name: "Payments" }).click();
    await expect(heading(page, "Payments")).toBeVisible();
    await expect(page).toHaveURL(at(p.team));
    await expectTab(page, "Members");

    await openTab(page, "App registrations");
    await expect(page).toHaveURL(at(p.team, "?tab=app-registrations"));
    await page
      .getByRole("tabpanel")
      .getByRole("link", { name: "Contoso Payroll API", exact: true })
      .click();
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();

    await back(page, at(p.team, "?tab=app-registrations"));
    await expectTab(page, "App registrations");
    await expect(
      page.getByRole("tabpanel").getByRole("link", { name: "Contoso Payroll API", exact: true }),
    ).toBeVisible();
    await forward(page, at(payroll.path));
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();
    await back(page, at(p.team, "?tab=app-registrations"));
    await expectTab(page, "App registrations");

    // A tab opened its own entry, and the first tab, which the page opened
    // on, has no parameter and no entry of its own: one Back is the Teams
    // page it was opened from.
    await back(page, at(p.team));
    await expectTab(page, "Members");
    await back(page, at(`${p.o}/teams`));
    await expect(heading(page, "Teams")).toBeVisible();
  });

  test("Back returns to its filtered Activity from another page, then to the tab before", async ({
    page,
  }) => {
    const p = await setUp(page);
    await openOverview(page, p.org);
    await orgTab(page, "Teams").click();
    await page.getByRole("main").getByRole("link", { name: "Payments" }).click();
    await expect(heading(page, "Payments")).toBeVisible();

    await openTab(page, "Activity");
    await expect(page).toHaveURL(at(p.team, "?tab=activity"));
    const action = page
      .getByRole("search", { name: "Filter the Activity of Payments" })
      .getByRole("combobox", { name: "Action" });
    // A filter changes the entry it's on, and opens none.
    await action.selectOption("group:teams");
    await expect(page).toHaveURL(at(p.team, "?tab=activity&group=teams"));
    await expect(page.getByText(/^Created the Team Payments/)).toBeVisible();

    await orgTab(page, "App registrations").click();
    await expect(heading(page, "App registrations")).toBeVisible();
    await back(page, at(p.team, "?tab=activity&group=teams"));
    await expectTab(page, "Activity");
    await expect(action).toHaveValue("group:teams");
    await expect(page.getByText(/^Created the Team Payments/)).toBeVisible();

    // Another tab leaves the filters behind, with the entry they're in.
    await openTab(page, "Notifications");
    await expect(page).toHaveURL(at(p.team, "?tab=notifications"));
    await back(page, at(p.team, "?tab=activity&group=teams"));
    await expect(action).toHaveValue("group:teams");
    await back(page, at(p.team));
    await expectTab(page, "Members");
    // Opening Notifications replaced what was after it: App registrations.
    await forward(page, at(p.team, "?tab=activity&group=teams"));
    await forward(page, at(p.team, "?tab=notifications"));
    await expectTab(page, "Notifications");
  });

  test("a link to a tab opens it, and a tab chosen there opens an entry after it", async ({
    page,
  }) => {
    const p = await setUp(page);
    await openOverview(page, p.org);
    await page.goto(`${p.team}?tab=defaults`);
    await expectTab(page, "Defaults");
    await openTab(page, "Members");
    await expect(page).toHaveURL(at(p.team));
    await back(page, at(p.team, "?tab=defaults"));
    await expectTab(page, "Defaults");
    await back(page, at(p.o));
  });
});

test("the master list's filters and sort change the entry they're on, and come back with it", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  await openOverview(page, p.org);
  await orgTab(page, "App registrations").click();
  const status = page.getByRole("status");
  await expect(status).toHaveText("6 app registrations");

  await page.getByRole("button", { name: "More filters" }).click();
  await page.getByRole("combobox", { name: "Expired client secrets" }).selectOption("yes");
  await expect(status).toHaveText("1 app registration · matching these filters");
  await page.getByLabel("Sort").selectOption("name:desc");
  await expect(page).toHaveURL(/hasExpiredClientSecrets=true/);
  await expect(page).toHaveURL(/order=desc/);
  await page
    .getByRole("row", { name: /Contoso Payroll API/ })
    .getByRole("link", { name: "Contoso Payroll API", exact: true })
    .click();
  await expect(heading(page, "Contoso Payroll API")).toBeVisible();

  await back(page, /\/app-registrations\?.*hasExpiredClientSecrets=true/);
  await expect(status).toHaveText("1 app registration · matching these filters");
  await expect(page.getByLabel("Sort")).toHaveValue("name:desc");
  // The filter set is in More filters, which opens to show it.
  await expect(page.getByRole("button", { name: "More filters" })).toHaveAttribute(
    "aria-expanded",
    "true",
  );
  // The filters and sort opened no entries: Back leaves the list.
  await back(page, at(p.o));
  await forward(page, /hasExpiredClientSecrets=true/);
  await expect(status).toHaveText("1 app registration · matching these filters");
});

test("the Teams page's search and Your Teams change the entry they're on, and come back with it", async ({
  page,
}) => {
  const p = await setUp(page);
  await openOverview(page, p.org);
  await orgTab(page, "Teams").click();
  const main = page.getByRole("main");
  const search = main.getByRole("searchbox", { name: "Search Teams" });
  const status = main.getByRole("status");
  await search.fill("PAY");
  await expect(page).toHaveURL(/[?&]q=PAY/);
  await main
    .getByRole("group", { name: "Which Teams" })
    .getByRole("button", { name: /^Your Teams/ })
    .click();
  await expect(page).toHaveURL(/[?&]mine=true/);
  await expect(status).toHaveText("1 of 1 Team · Your Teams · “PAY”");
  await main.getByRole("link", { name: "Payments" }).click();
  await expect(heading(page, "Payments")).toBeVisible();

  await back(page, /\/teams\?.*mine=true/);
  await expect(status).toHaveText("1 of 1 Team · Your Teams · “PAY”");
  await expect(search).toHaveValue("PAY");
  await back(page, at(p.o));
});

test("the Requests page's tabs open entries, and its filters change the one they're on", async ({
  page,
}) => {
  const p = await setUp(page);
  await openOverview(page, p.org);
  await orgTab(page, "Requests").click();
  await expect(page).toHaveURL(at(`${p.o}/requests`));
  await expectTab(page, "To decide");

  await openTab(page, "Yours");
  await expect(page).toHaveURL(at(`${p.o}/requests`, "?tab=yours"));
  await page
    .getByRole("group", { name: "Kind" })
    .getByRole("button", { name: "Claim requests" })
    .click();
  await expect(page).toHaveURL(at(`${p.o}/requests`, "?tab=yours&kind=claim"));

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, at(`${p.o}/requests`, "?tab=yours&kind=claim"));
  await expectTab(page, "Yours");
  await expect(
    page.getByRole("group", { name: "Kind" }).getByRole("button", { name: "Claim requests" }),
  ).toHaveAttribute("aria-pressed", "true");
  await back(page, at(`${p.o}/requests`));
  await expectTab(page, "To decide");
  await back(page, at(p.o));
});

test("the audit log's filters change the entry they're on, and come back with it", async ({
  page,
}) => {
  const p = await setUp(page);
  await openOverview(page, p.org);
  await orgTab(page, "Audit log").click();
  const action = page
    .getByRole("search", { name: "Filter the audit log" })
    .getByRole("combobox", { name: "Action" });
  await action.selectOption("group:teams");
  await expect(page).toHaveURL(at(`${p.o}/audit`, "?group=teams"));
  await expect(page.getByRole("status")).toHaveText("1 entry · matching these filters");

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, at(`${p.o}/audit`, "?group=teams"));
  await expect(action).toHaveValue("group:teams");
  await expect(page.getByRole("status")).toHaveText("1 entry · matching these filters");
  await back(page, at(p.o));
});

test("routed tabs, on the Key Vaults, Email and Platform pages, each open an entry", async ({
  page,
}) => {
  const p = await setUp(page);
  for (const { page: name, path, first, second, secondPath } of [
    {
      page: "Key Vaults",
      path: `${p.o}/key-vaults`,
      first: "Vaults",
      second: "Connections",
      secondPath: `${p.o}/key-vaults/connections`,
    },
    {
      page: "Email",
      path: `${p.o}/email`,
      first: "Mail connection",
      second: "Deliveries",
      secondPath: `${p.o}/email/deliveries`,
    },
  ]) {
    await test.step(name, async () => {
      await openOverview(page, p.org);
      await orgTab(page, name).click();
      await expect(page).toHaveURL(at(path));
      const tabs = page.getByRole("navigation", { name });
      await expect(tabs.getByRole("link", { name: first })).toHaveAttribute("aria-current", "page");
      await tabs.getByRole("link", { name: second }).click();
      await expect(page).toHaveURL(at(secondPath));
      await orgTab(page, "Teams").click();
      await expect(heading(page, "Teams")).toBeVisible();
      await back(page, at(secondPath));
      await expect(tabs.getByRole("link", { name: second })).toHaveAttribute(
        "aria-current",
        "page",
      );
      await back(page, at(path));
      await back(page, at(p.o));
    });
  }

  await test.step("Platform", async () => {
    await openOverview(page, p.org);
    await page.goto("/platform");
    const tabs = page.getByRole("navigation", { name: "Platform" });
    await tabs.getByRole("link", { name: "Platform operators" }).click();
    await expect(page).toHaveURL(/\/platform\/operators$/);
    await back(page, /\/platform$/);
    await expect(tabs.getByRole("link", { name: "Organizations" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await forward(page, /\/platform\/operators$/);
  });
});

test("redirects and the Organization switcher neither add an entry nor take one away", async ({
  page,
}) => {
  const p = await setUp(page);
  const teams = `${p.o}/teams`;

  await test.step("an old address, and the home page, replace themselves", async () => {
    for (const [from, to] of [
      [`${p.o}/invitations`, at(`${p.o}/members`, "?tab=invitations")],
      [`${p.o}/mail`, at(`${p.o}/email`)],
      [`${p.o}/deliveries`, at(`${p.o}/email/deliveries`)],
      [`${p.o}/subscriptions`, at(`${p.o}/notifications`)],
      // To the signed-in Account's Default Organization, whichever it is.
      ["/", /\/o\/[^/]+$/],
    ] as const) {
      await page.goto(teams);
      await expect(heading(page, "Teams")).toBeVisible();
      await page.goto(from);
      await expect(page).toHaveURL(to);
      await back(page, at(teams));
      await forward(page, to);
    }
  });

  await test.step("switching Organization opens an entry, as a link does", async () => {
    const other = unique("E2E History B");
    await createOrganization(page, other);
    await page.goto(teams);
    await expect(heading(page, "Teams")).toBeVisible();
    await page.getByRole("button", { name: /\. Switch Organization$/ }).click();
    await page
      .getByRole("menu", { name: "Organizations" })
      .getByRole("menuitem", { name: other.name })
      .click();
    await expect(page).toHaveURL(at(`/o/${other.slug}`));
    await back(page, at(teams));
    await expect(heading(page, "Teams")).toBeVisible();
    await forward(page, at(`/o/${other.slug}`));
  });
});

test.describe("tabs that open entries", () => {
  test("an app registration's: Back and Forward step through them, and return to one from another page", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    if (!payroll) throw new Error("No tenant");
    await openOverview(page, p.org);
    await orgTab(page, "App registrations").click();
    await page.getByRole("link", { name: "Contoso Payroll API", exact: true }).click();
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();
    await expect(page).toHaveURL(at(payroll.path));
    await expectTab(page, "Rotation bindings");

    await openTab(page, "Client secrets");
    await expect(page).toHaveURL(at(payroll.path, "?tab=client-secrets"));
    await openTab(page, "Details");
    await expect(page).toHaveURL(at(payroll.path, "?tab=details"));
    await back(page, at(payroll.path, "?tab=client-secrets"));
    await expectTab(page, "Client secrets");
    await back(page, at(payroll.path));
    await expectTab(page, "Rotation bindings");
    await forward(page, at(payroll.path, "?tab=client-secrets"));
    await forward(page, at(payroll.path, "?tab=details"));
    await expectTab(page, "Details");

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await back(page, at(payroll.path, "?tab=details"));
    await expectTab(page, "Details");
  });

  test("an app registration's link to a Rotation binding is read once, and opens no entry", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    const secret = payroll?.clientSecrets[0];
    if (!payroll || !secret) throw new Error("No client secret to bind");
    await allowUnregisteredVaults(page, p.org.slug);
    const bound = await page.request.post(`${p.api}/app-registrations/${payroll.id}/bindings`, {
      headers: await csrf(page),
      data: {
        clientSecretId: secret.id,
        vaultUri: `https://kv-h-${p.org.suffix}.vault.azure.net/`.replace(/-+\./, "."),
        keyVaultSecretName: "contoso-payroll",
        schedule: builtInSchedule,
        adoptCurrentValue: true,
      },
    });
    expect(bound.status()).toBe(201);
    const { id: bindingId } = (await bound.json()) as { id: string };

    await page.goto(p.team);
    await expect(heading(page, "Payments")).toBeVisible();
    await page.goto(`${payroll.path}?tab=details&binding=${bindingId}`);
    // The link opens Rotation bindings, and leaves the URL.
    await expect(page).toHaveURL(at(payroll.path));
    await expectTab(page, "Rotation bindings");
    await back(page, at(p.team));
  });

  test("an app registration's link to a client secret is read once, and Back doesn't mark it again", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    const secret = payroll?.clientSecrets[0];
    if (!payroll || !secret) throw new Error("No client secret to link");
    const marked = page.locator('tr[aria-current="true"]');

    await page.goto(p.team);
    await expect(heading(page, "Payments")).toBeVisible();
    await page.goto(`${payroll.path}?tab=client-secrets&clientSecret=${secret.keyId}`);
    // The link opens Client secrets, marks the row, and leaves the URL in
    // place of its entry.
    await expect(page).toHaveURL(at(payroll.path, "?tab=client-secrets"));
    await expectTab(page, "Client secrets");
    await expect(marked).toContainText(secret.keyId);
    await openTab(page, "Details");
    await back(page, at(payroll.path, "?tab=client-secrets"));
    await expectTab(page, "Client secrets");
    await back(page, at(p.team));
    // Forward returns to the tab, not the link: nothing is marked again.
    await forward(page, at(payroll.path, "?tab=client-secrets"));
    await expectTab(page, "Client secrets");
    await expect(marked).toHaveCount(0);
  });

  test("an Entra tenant's, and an app registration opened from one", async ({ page }) => {
    const p = await setUp(page, { tenant: true });
    const tenant = p.tenant;
    if (!tenant) throw new Error("No tenant");
    await openOverview(page, p.org);
    await orgTab(page, "Entra tenants").click();
    await page.getByRole("link", { name: "Contoso", exact: true }).click();
    await expect(heading(page, "Contoso")).toBeVisible();
    await expect(page).toHaveURL(at(tenant.path));
    await expectTab(page, "Connection");

    await openTab(page, "Details");
    await expect(page).toHaveURL(at(tenant.path, "?tab=details"));
    await openTab(page, "App registrations");
    await expect(page).toHaveURL(at(tenant.path, "?tab=app-registrations"));
    await back(page, at(tenant.path, "?tab=details"));
    await expectTab(page, "Details");
    await back(page, at(tenant.path));
    await expectTab(page, "Connection");
    await forward(page, at(tenant.path, "?tab=details"));
    await forward(page, at(tenant.path, "?tab=app-registrations"));

    // One of its app registrations, on a tab of its own, and Back twice.
    await page
      .getByRole("tabpanel")
      .getByRole("link", { name: "Contoso Payroll API", exact: true })
      .click();
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();
    await openTab(page, "Client secrets");
    await back(page, at(tenant.payroll.path));
    await expectTab(page, "Rotation bindings");
    await back(page, at(tenant.path, "?tab=app-registrations"));
    await expectTab(page, "App registrations");
    await expect(
      page.getByRole("tabpanel").getByRole("link", { name: "Contoso Payroll API", exact: true }),
    ).toBeVisible();
  });

  test("a Key Vault connection's", async ({ page }) => {
    const p = await setUp(page);
    const res = await page.request.post(`${p.api}/key-vault-connections`, {
      headers: await csrf(page),
      data: {
        displayName: "Vault writer",
        tenantId: randomUUID(),
        clientId: randomUUID(),
        clientSecret: "a-fake-secret",
      },
    });
    expect(res.status()).toBe(201);
    const path = `${p.o}/key-vaults/connections/${((await res.json()) as { id: string }).id}`;
    await openOverview(page, p.org);
    await orgTab(page, "Key Vaults").click();
    await page
      .getByRole("navigation", { name: "Key Vaults" })
      .getByRole("link", { name: "Connections" })
      .click();
    await page.getByRole("link", { name: "Vault writer", exact: true }).click();
    await expect(heading(page, "Vault writer")).toBeVisible();
    await expect(page).toHaveURL(at(path));

    await openTab(page, "Vaults");
    await expect(page).toHaveURL(at(path, "?tab=vaults"));
    await openTab(page, "Details");
    await expect(page).toHaveURL(at(path, "?tab=details"));
    await back(page, at(path, "?tab=vaults"));
    await expectTab(page, "Vaults");
    await back(page, at(path));
    await expectTab(page, "Connection");
    await forward(page, at(path, "?tab=vaults"));
    await forward(page, at(path, "?tab=details"));

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await back(page, at(path, "?tab=details"));
    await expectTab(page, "Details");
    await back(page, at(path, "?tab=vaults"));
  });

  test("the Members page's", async ({ page }) => {
    const p = await setUp(page);
    await openOverview(page, p.org);
    await orgTab(page, "Members").click();
    const members = `${p.o}/members`;
    await expect(page).toHaveURL(at(members));
    await expectTab(page, "Members");

    await openTab(page, "Invitations");
    await expect(page).toHaveURL(at(members, "?tab=invitations"));
    await back(page, at(members));
    await expectTab(page, "Members");
    await forward(page, at(members, "?tab=invitations"));
    await expectTab(page, "Invitations");

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await back(page, at(members, "?tab=invitations"));
    await expectTab(page, "Invitations");
    await back(page, at(members));
    await back(page, at(p.o));
  });
});

test("the arrow keys pass tabs without opening them, and Enter opens one entry", async ({
  page,
}) => {
  const p = await setUp(page);
  const requests = `${p.o}/requests`;
  for (const { path, first, last, search, passed } of [
    {
      path: p.team,
      first: "Members",
      last: "Activity",
      search: "?tab=activity",
      passed: ["App registrations", "Notifications", "Defaults", "Activity"],
    },
    {
      path: requests,
      first: "To decide",
      last: "Decided",
      search: "?tab=decided",
      passed: ["Yours", "Decided"],
    },
  ]) {
    await test.step(path === requests ? "Requests" : "a Team's page", async () => {
      await openOverview(page, p.org);
      await page.goto(path);
      const firstTab = page.getByRole("tab", { name: new RegExp(`^${first}`) });
      await firstTab.focus();
      for (const name of passed) {
        await page.keyboard.press("ArrowRight");
        await expect(page.getByRole("tab", { name: new RegExp(`^${name}`) })).toBeFocused();
      }
      // Passing them opened none, so the URL and the open tab are as they were.
      await expect(page).toHaveURL(at(path));
      await expectTab(page, first);

      // Into the open tab's panel and back: Shift+Tab lands on the open tab,
      // not the one the arrows left focus on.
      await page.keyboard.press("Tab");
      await expect(page.getByRole("tabpanel")).toBeFocused();
      await page.keyboard.press("Shift+Tab");
      await expect(firstTab).toBeFocused();
      await page.keyboard.press("End");
      await expect(page.getByRole("tab", { name: new RegExp(`^${last}`) })).toBeFocused();

      await page.keyboard.press("Enter");
      await expect(page).toHaveURL(at(path, search));
      const lastTab = page.getByRole("tab", { name: new RegExp(`^${last}`) });
      await expectTab(page, last);

      // From a tab left of the open one, Tab goes on to the open panel, and
      // Shift+Tab back lands on the open tab.
      await page.keyboard.press("Home");
      await expect(firstTab).toBeFocused();
      await page.keyboard.press("Tab");
      await expect(page.getByRole("tabpanel")).toBeFocused();
      await page.keyboard.press("Shift+Tab");
      await expect(lastTab).toBeFocused();
      await expect(page).toHaveURL(at(path, search));

      await back(page, at(path));
      await expectTab(page, first);
      await back(page, at(p.o));
    });
  }
});

test("a tab clicked while focus is outside the row opens, and keeps focus", async ({ page }) => {
  const p = await setUp(page);
  for (const { path, open, tab, search } of [
    { path: p.team, open: "Members", tab: "Notifications", search: "?tab=notifications" },
    { path: `${p.o}/requests`, open: "To decide", tab: "Decided", search: "?tab=decided" },
  ]) {
    await test.step(tab, async () => {
      await openOverview(page, p.org);
      await page.goto(path);
      await expectTab(page, open);
      const outside = orgTab(page, "Teams");
      await outside.focus();
      await expect(outside).toBeFocused();
      // Each tab that takes focus from here on, by its name.
      await page.evaluate(() => {
        const focused: string[] = [];
        (window as { focused?: string[] }).focused = focused;
        document.addEventListener("focusin", (event) => {
          if (event.target instanceof HTMLElement && event.target.role === "tab") {
            focused.push(event.target.textContent);
          }
        });
      });
      // A real pointer: down, focus, up and click, in the browser's order.
      const clicked = page.getByRole("tab", { name: new RegExp(`^${tab}`) });
      await clicked.click();
      await expect(page).toHaveURL(at(path, search));
      await expectTab(page, tab);
      await expect(clicked).toBeFocused();
      // Focus never went to the tab that was open, not even on its way.
      const focused = await page.evaluate(() => (window as { focused?: string[] }).focused ?? []);
      expect(focused.some((name) => name.startsWith(open))).toBe(false);
      expect(focused.length).toBeGreaterThan(0);
    });
  }
});

test("a link to a tab there isn't, or one someone can't see, opens the first tab in place of its entry", async ({
  page,
  browser,
}) => {
  const p = await setUp(page, { tenant: true });
  const payroll = p.tenant?.payroll;
  if (!payroll) throw new Error("No tenant");

  await test.step("a tab there isn't", async () => {
    for (const [path, first] of [
      [p.team, "Members"],
      [payroll.path, "Rotation bindings"],
    ] as const) {
      await openOverview(page, p.org);
      await page.goto(`${path}?tab=nope`);
      await expectTab(page, first);
      // The link leaves the URL in place of its entry, as a refused tab's does.
      await expect(page).toHaveURL(at(path));
      await back(page, at(p.o));
    }
  });

  await test.step("an Activity or Defaults tab someone can't see", async () => {
    // Mallory is in the Organization, but not on the Team.
    const mallory = await inviteMallory(page, browser, p.org);
    for (const [path, tab, name, first] of [
      [p.team, "activity", "Activity", "Members"],
      [p.team, "defaults", "Defaults", "Members"],
      [payroll.path, "activity", "Activity", "Rotation bindings"],
    ] as const) {
      await openOverview(mallory, p.org);
      await mallory.goto(`${path}?tab=${tab}`);
      await expectTab(mallory, first);
      await expect(mallory.getByRole("tab", { name })).toHaveCount(0);
      // The link leaves the URL in place of its entry.
      await expect(mallory).toHaveURL(at(path));
      await back(mallory, at(p.o));
    }
    await mallory.context().close();
  });
});

/** Opens the Activity tab, filters it to group, and checks it comes back with the tab. */
async function activityFiltersComeBack(
  page: Page,
  { path, name, first, group }: { path: string; name: string; first: string; group: string },
) {
  await expect(heading(page, name)).toBeVisible();
  await expect(page).toHaveURL(at(path));
  await expectTab(page, first);
  await openTab(page, "Activity");
  await expect(page).toHaveURL(at(path, "?tab=activity"));
  const action = page
    .getByRole("search", { name: `Filter the Activity of ${name}` })
    .getByRole("combobox", { name: "Action" });
  const status = page.getByRole("tabpanel").getByRole("status");
  const filtered = at(path, `?tab=activity&group=${group}`);
  // A filter changes the entry it's on, and opens none.
  await action.selectOption(`group:${group}`);
  await expect(page).toHaveURL(filtered);
  await expect(status).toHaveText(/^\d+ entr(y|ies) · matching these filters$/);
  const matching = (await status.textContent()) ?? "";

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, filtered);
  await expectTab(page, "Activity");
  await expect(action).toHaveValue(`group:${group}`);
  await expect(status).toHaveText(matching);

  // Another tab leaves the filters behind, with the entry they're in.
  await openTab(page, "Details");
  await expect(page).toHaveURL(at(path, "?tab=details"));
  await back(page, filtered);
  await expect(action).toHaveValue(`group:${group}`);
  await back(page, at(path));
  await expectTab(page, first);
}

test.describe("an Activity's filters change the entry they're on, and come back with its tab", () => {
  test("an app registration's", async ({ page }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    if (!payroll) throw new Error("No tenant");
    await openOverview(page, p.org);
    await page.goto(payroll.path);
    await activityFiltersComeBack(page, {
      path: payroll.path,
      name: "Contoso Payroll API",
      first: "Rotation bindings",
      group: "claims",
    });
    await back(page, at(p.o));
  });

  test("an Entra tenant's", async ({ page }) => {
    const p = await setUp(page, { tenant: true });
    const tenant = p.tenant;
    if (!tenant) throw new Error("No tenant");
    await openOverview(page, p.org);
    await page.goto(tenant.path);
    await activityFiltersComeBack(page, {
      path: tenant.path,
      name: "Contoso",
      first: "Connection",
      group: "connections",
    });
    await back(page, at(p.o));
  });

  test("a Key Vault connection's", async ({ page }) => {
    const p = await setUp(page);
    const res = await page.request.post(`${p.api}/key-vault-connections`, {
      headers: await csrf(page),
      data: {
        displayName: "Vault writer",
        tenantId: randomUUID(),
        clientId: randomUUID(),
        clientSecret: "a-fake-secret",
      },
    });
    expect(res.status()).toBe(201);
    const path = `${p.o}/key-vaults/connections/${((await res.json()) as { id: string }).id}`;
    await openOverview(page, p.org);
    await page.goto(path);
    await activityFiltersComeBack(page, {
      path,
      name: "Vault writer",
      first: "Connection",
      group: "connections",
    });
    await back(page, at(p.o));
  });
});

test("a search box keeps a space typed before the URL caught up, and what's typed after it", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  // The URL has a search with a space in it, however it's written.
  const spaced = (key: string, first: string, last: string) =>
    new RegExp(`[?&]${key}=${first}(%20|\\+)${last}(&|$)`);
  for (const { name, tab, box, key, first, last } of [
    {
      name: "Members",
      tab: "Members",
      box: "Search members",
      key: "q",
      first: "Avery",
      last: "Op",
    },
    {
      name: "Teams",
      tab: "Teams",
      box: "Search Teams",
      key: "q",
      first: "Pay",
      last: "ments",
    },
    {
      name: "the master list",
      tab: "App registrations",
      box: "Search app registrations",
      key: "name",
      first: "Contoso",
      last: "Payroll",
    },
  ]) {
    await test.step(name, async () => {
      await openOverview(page, p.org);
      await orgTab(page, tab).click();
      const search = page.getByRole("main").getByRole("searchbox", { name: box });
      await search.fill(`${first} `);
      // Typing paused: the URL has it, trimmed.
      await expect(page).toHaveURL(new RegExp(`[?&]${key}=${first}(&|$)`));
      await expect(search).toHaveValue(`${first} `);
      await search.pressSequentially(last);
      await expect(page).toHaveURL(spaced(key, first, last));
      await expect(search).toHaveValue(`${first} ${last}`);
    });
  }
});

test("a search typed just before a link is followed is in the URL Back returns to", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  for (const { name, tab, path, box, key, typed } of [
    {
      name: "Members",
      tab: "Members",
      path: "members",
      box: "Search members",
      key: "q",
      typed: "Avery",
    },
    {
      name: "Teams",
      tab: "Teams",
      path: "teams",
      box: "Search Teams",
      key: "q",
      typed: "Pay",
    },
    {
      name: "the master list",
      tab: "App registrations",
      path: "app-registrations",
      box: "Search app registrations",
      key: "name",
      typed: "Contoso",
    },
  ]) {
    await test.step(name, async () => {
      await openOverview(page, p.org);
      await orgTab(page, tab).click();
      await expect(page).toHaveURL(at(`${p.o}/${path}`));
      const search = page.getByRole("main").getByRole("searchbox", { name: box });
      await search.fill(typed);
      // At once, before typing has paused: leaving the box puts it in the URL.
      await orgTab(page, "Audit log").click();
      await expect(heading(page, "Audit log")).toBeVisible();
      await back(page, at(`${p.o}/${path}`, `?${key}=${typed}`));
      await expect(search).toHaveValue(typed);
    });
  }
});

test("the Members page's search changes the entry it's on, and comes back with its tab", async ({
  page,
}) => {
  const p = await setUp(page);
  const members = `${p.o}/members`;
  await openOverview(page, p.org);
  await orgTab(page, "Members").click();
  await expect(page).toHaveURL(at(members));
  const search = page.getByRole("searchbox", { name: "Search members" });
  const status = page.getByRole("tabpanel").getByRole("status");
  // The list follows as it's typed, and the URL once typing pauses.
  await search.fill("AVERY");
  await expect(status).toHaveText("1 of 1 member · “AVERY”");
  await expect(page).toHaveURL(at(members, "?q=AVERY"));

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, at(members, "?q=AVERY"));
  await expect(search).toHaveValue("AVERY");
  await expect(status).toHaveText("1 of 1 member · “AVERY”");

  // Invitations leaves the search behind, with the entry it's in.
  await openTab(page, "Invitations");
  await expect(page).toHaveURL(at(members, "?tab=invitations"));
  await back(page, at(members, "?q=AVERY"));
  await expect(search).toHaveValue("AVERY");
  // Clearing it changes the entry too.
  await search.fill("");
  await expect(page).toHaveURL(at(members));
  await expect(status).toHaveText("1 member");
  await back(page, at(p.o));
});

test("an app registration's “needs attention” filter changes the entry it's on, and comes back with it", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  const payroll = p.tenant?.payroll;
  const secret = payroll?.clientSecrets[0];
  if (!payroll || !secret) throw new Error("No client secret to bind");
  await allowUnregisteredVaults(page, p.org.slug);
  const bound = await page.request.post(`${p.api}/app-registrations/${payroll.id}/bindings`, {
    headers: await csrf(page),
    data: {
      clientSecretId: secret.id,
      vaultUri: `https://kv-h-${p.org.suffix}.vault.azure.net/`.replace(/-+\./, "."),
      keyVaultSecretName: "contoso-payroll",
      schedule: builtInSchedule,
      adoptCurrentValue: true,
    },
  });
  expect(bound.status()).toBe(201);
  // And a paused one beside it, which the fake can't make, so the page is
  // told of it.
  await page.route(
    (url) => url.pathname === `${p.api}/app-registrations/${payroll.id}`,
    async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as { bindings: Record<string, unknown>[] };
      const [real] = body.bindings;
      if (real) {
        body.bindings = [
          real,
          {
            ...real,
            id: "00000000-0000-4000-8000-000000000001",
            keyVaultSecretName: "contoso-payroll-paused",
            state: "paused",
            pausedAt: new Date().toISOString(),
          },
        ];
      }
      await route.fulfill({ response, json: body });
    },
  );

  await openOverview(page, p.org);
  await page.goto(payroll.path);
  await expect(page.getByText("1 Rotation binding needs attention.")).toBeVisible();
  const status = page.getByRole("status").filter({ hasText: /Rotation bindings?/ });
  await expect(status).toHaveText("2 Rotation bindings · 1 needs attention");
  await page.getByRole("button", { name: "Show only those" }).click();
  await expect(page).toHaveURL(at(payroll.path, "?needsAttention=true"));
  await expect(status).toHaveText("1 of 2 Rotation bindings · 1 needs attention");

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, at(payroll.path, "?needsAttention=true"));
  await expectTab(page, "Rotation bindings");
  await expect(status).toHaveText("1 of 2 Rotation bindings · 1 needs attention");
  await expect(page.getByRole("button", { name: "Show all" })).toBeVisible();

  // Another tab leaves it behind, with the entry it's in.
  await openTab(page, "Details");
  await expect(page).toHaveURL(at(payroll.path, "?tab=details"));
  await back(page, at(payroll.path, "?needsAttention=true"));
  await expect(status).toHaveText("1 of 2 Rotation bindings · 1 needs attention");
  // The filter opened no entry.
  await back(page, at(p.o));
});

test("the Entra tenants page's “can't sync” filter changes the entry it's on, and comes back with it", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  // Three Entra tenants, one of which can't sync, which the fake can't make.
  await page.route("**/api/v1/orgs/*/entra-tenants", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as {
      entraTenants: Parameters<typeof entraTenantFleet>[0][];
    };
    const [real] = body.entraTenants;
    if (real) body.entraTenants = entraTenantFleet(real, 3);
    await route.fulfill({ response, json: body });
  });
  const tenants = `${p.o}/entra-tenants`;
  await openOverview(page, p.org);
  await orgTab(page, "Entra tenants").click();
  const status = page.getByRole("status").filter({ hasText: /Entra tenants?/ });
  await expect(status).toHaveText("3 Entra tenants · 1 can’t sync");
  await page.getByRole("button", { name: "Show only those" }).click();
  await expect(page).toHaveURL(at(tenants, "?cantSync=true"));
  await expect(status).toHaveText("1 of 3 Entra tenants · 1 can’t sync");

  await orgTab(page, "Teams").click();
  await expect(heading(page, "Teams")).toBeVisible();
  await back(page, at(tenants, "?cantSync=true"));
  await expect(status).toHaveText("1 of 3 Entra tenants · 1 can’t sync");
  await page.getByRole("button", { name: "Show all" }).click();
  await expect(page).toHaveURL(at(tenants));
  await expect(status).toHaveText("3 Entra tenants · 1 can’t sync");
  // Neither opened an entry.
  await back(page, at(p.o));
});

test("the Requests page's filters stay as its tabs open, and To decide has no parameter", async ({
  page,
}) => {
  const p = await setUp(page);
  const requests = `${p.o}/requests`;
  await openOverview(page, p.org);
  await orgTab(page, "Requests").click();
  await expect(page).toHaveURL(at(requests));
  const claims = page
    .getByRole("group", { name: "Kind" })
    .getByRole("button", { name: "Claim requests" });
  await claims.click();
  await expect(page).toHaveURL(at(requests, "?kind=claim"));

  // The filters are the page's, not a tab's.
  await openTab(page, "Yours");
  await expect(page).toHaveURL(at(requests, "?tab=yours&kind=claim"));
  await expect(claims).toHaveAttribute("aria-pressed", "true");
  await openTab(page, "To decide");
  await expect(page).toHaveURL(at(requests, "?kind=claim"));
  await expect(claims).toHaveAttribute("aria-pressed", "true");
  await back(page, at(requests, "?tab=yours&kind=claim"));
  await expectTab(page, "Yours");
  await back(page, at(requests, "?kind=claim"));
  await expectTab(page, "To decide");
  await expect(claims).toHaveAttribute("aria-pressed", "true");
  await back(page, at(p.o));

  // An older link to To decide, ?tab=decide, opens it in place of its entry.
  await page.goto(`${requests}?tab=decide&kind=claim`);
  await expectTab(page, "To decide");
  await expect(page).toHaveURL(at(requests, "?kind=claim"));
  await back(page, at(p.o));
});

/**
 * Scrolls the window to y, or as far down as it goes, and answers where it
 * got to once the browser has said it scrolled.
 */
async function scrollWindow(page: Page, y = Number.MAX_SAFE_INTEGER) {
  return page.evaluate(
    (to) =>
      new Promise<number>((resolve) => {
        const before = window.scrollY;
        window.scrollTo(0, to);
        if (window.scrollY === before) {
          resolve(before);
        } else {
          window.addEventListener(
            "scroll",
            () => {
              resolve(window.scrollY);
            },
            { once: true },
          );
        }
      }),
    y,
  );
}

function scrollY(page: Page) {
  return page.evaluate(() => window.scrollY);
}

/**
 * Gives the master list six more app registrations, copies of fake
 * Contoso's named Fabrikam copy 1 to 6: on a second page, which Show more
 * opens, when paged. Its answers wait while held, as a slow API's would.
 */
async function moreAppRegistrations(page: Page, api: string, { paged }: { paged: boolean }) {
  let held: Promise<void> | undefined;
  await page.route(
    (url) => url.pathname === `${api}/app-registrations` && url.searchParams.get("limit") !== "1",
    async (route) => {
      await held;
      const url = new URL(route.request().url());
      const more = url.searchParams.get("cursor") === "more";
      url.searchParams.delete("cursor");
      const response = await route.fetch({ url: url.toString() });
      const body = (await response.json()) as {
        appRegistrations: { id: string; displayName: string }[];
        nextCursor: string | null;
      };
      const copies = body.appRegistrations.map((a, i) => ({
        ...a,
        id: `00000000-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
        displayName: `Fabrikam copy ${String(i + 1)}`,
      }));
      if (!paged) body.appRegistrations.push(...copies);
      else if (more) body.appRegistrations = copies;
      body.nextCursor = paged && !more ? "more" : null;
      await route.fulfill({ response, json: body });
    },
  );
  return {
    /** Holds the answers until the function it returns is called. */
    hold: () => {
      let release: () => void = () => undefined;
      held = new Promise<void>((resolve) => {
        release = resolve;
      });
      return () => {
        held = undefined;
        release();
      };
    },
  };
}

/**
 * Gives the master list count app registrations, copies of fake Contoso's
 * named Fabrikam copy 001 and on, served a page at a time by the limit and
 * the cursor asked for, with the true total, as a long list's are. Its
 * answers wait while held, and it counts the list's requests. Setting
 * count changes the list, as an app registration synced meanwhile does.
 */
async function manyAppRegistrations(page: Page, api: string, count = 120) {
  let held: Promise<void> | undefined;
  const list = { count, requests: [] as string[] };
  await page.route(
    (url) => url.pathname === `${api}/app-registrations` && url.searchParams.get("limit") !== "1",
    async (route) => {
      const url = new URL(route.request().url());
      const cursor = url.searchParams.get("cursor") ?? "";
      const limit = Number(url.searchParams.get("limit") ?? "25");
      list.requests.push(cursor);
      await held;
      url.searchParams.delete("cursor");
      const response = await route.fetch({ url: url.toString() });
      const body = (await response.json()) as {
        appRegistrations: { id: string; displayName: string }[];
        total: number;
        nextCursor: string | null;
      };
      const real = body.appRegistrations;
      const all = Array.from({ length: list.count }, (_, i) => ({
        ...real[i % real.length],
        id: `00000000-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
        displayName: `Fabrikam copy ${String(i + 1).padStart(3, "0")}`,
      }));
      const from = cursor === "" ? 0 : Number(cursor);
      const to = Math.min(all.length, from + limit);
      await route.fulfill({
        response,
        json: {
          ...body,
          appRegistrations: all.slice(from, to),
          total: all.length,
          nextCursor: to < all.length ? String(to) : null,
        },
      });
    },
  );
  return {
    list,
    /** Holds the answers until the function it returns is called. */
    hold: () => {
      let release: () => void = () => undefined;
      held = new Promise<void>((resolve) => {
        release = resolve;
      });
      return () => {
        held = undefined;
        release();
      };
    },
  };
}

/** The master list's rows that manyAppRegistrations made. */
function copies(page: Page) {
  return page.getByRole("main").getByRole("link", { name: /^Fabrikam copy/ });
}

/**
 * Gives the Organization a Key Vault connection, then gives the Key Vault
 * connections page 20 more, named Copy 01 and on, so its page is taller
 * than the window. It isn't a paged list: it loads with one request, and
 * is small by nature (lists-at-scale.md §3.4). Its answers wait while held.
 */
async function moreConnections(page: Page, api: string) {
  const made = await page.request.post(`${api}/key-vault-connections`, {
    headers: await csrf(page),
    data: {
      displayName: "Vault writer",
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    },
  });
  expect(made.status()).toBe(201);
  let held: Promise<void> | undefined;
  await page.route(
    (url) => url.pathname === `${api}/key-vault-connections`,
    async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      await held;
      const response = await route.fetch();
      const body = (await response.json()) as { connections: { id: string }[] };
      const real = body.connections[0];
      if (!real) throw new Error("No Key Vault connection to copy");
      body.connections.push(
        ...Array.from({ length: 20 }, (_, i) => {
          const n = String(i + 1).padStart(2, "0");
          return {
            ...real,
            id: `00000000-0000-4000-9000-0000000000${n}`,
            displayName: `Copy ${n}`,
          };
        }),
      );
      await route.fulfill({ response, json: body });
    },
  );
  return {
    hold: () => {
      let release: () => void = () => undefined;
      held = new Promise<void>((resolve) => {
        release = resolve;
      });
      return () => {
        held = undefined;
        release();
      };
    },
  };
}

/** The Key Vault connections that moreConnections made. */
function connectionCopies(page: Page) {
  return page
    .getByRole("table", { name: "Key Vault connections" })
    .getByRole("link", { name: /^Copy \d+$/ });
}

/** The Key Vault connections' placeholder rows, while they load. */
function connectionsLoading(page: Page) {
  return page
    .getByRole("table", { name: "Key Vault connections" })
    .locator("tbody tr[aria-hidden]")
    .first();
}

/** Opens the Key Vault connections from the Overview, by the sidebar and the tab. */
async function openConnections(page: Page, org: { name: string; slug: string }) {
  await openOverview(page, org);
  await orgTab(page, "Key Vaults").click();
  await page
    .getByRole("navigation", { name: "Key Vaults" })
    .getByRole("link", { name: "Connections" })
    .click();
  await expect(connectionCopies(page)).toHaveCount(20);
}

/** Waits for the page to lay out what it has drawn. */
async function layout(page: Page) {
  await page.evaluate(
    () =>
      new Promise((resolve) => {
        requestAnimationFrame(() => requestAnimationFrame(resolve));
      }),
  );
}

/** Opens a page of the Organization from the sidebar, which a phone opens from its menu. */
async function openOrgPage(page: Page, name: string) {
  const menu = page.getByRole("button", { name: "Open navigation" });
  if (await menu.isVisible()) await menu.click();
  await orgTab(page, name).click();
}

/** Where a row's name is in the window, to the pixel. */
async function topOf(page: Page, name: string) {
  const box = await page.getByRole("main").getByRole("link", { name }).boundingBox();
  if (!box) throw new Error(`${name} isn't on the page`);
  return box.y;
}

test.describe("how a page was left comes back with its entry", () => {
  test("the master list: where it was scrolled, its open rows and what it showed more of", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const list = at(`${p.o}/app-registrations`);
    await moreAppRegistrations(page, p.api, { paged: true });
    await page.setViewportSize({ width: 1280, height: 500 });
    await openOverview(page, p.org);
    await orgTab(page, "App registrations").click();
    const copies = page.getByRole("main").getByRole("link", { name: /^Fabrikam copy/ });
    // The button names how many it adds (lists-at-scale.md §4.2).
    await page.getByRole("button", { name: /^Show \d+ more$/ }).click();
    await expect(copies).toHaveCount(6);
    await page.getByRole("button", { name: "Show the client secrets of Fabrikam copy 6" }).click();
    const open = page.getByRole("button", { name: "Hide the client secrets of Fabrikam copy 6" });
    await expect(open).toHaveAttribute("aria-expanded", "true");
    const y = await scrollWindow(page);
    expect(y).toBeGreaterThan(0);

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await back(page, list);
    await expect(copies).toHaveCount(6);
    await expect(open).toHaveAttribute("aria-expanded", "true");
    await expect.poll(() => scrollY(page)).toBe(y);
    // The page after it opened at the top, and comes back there.
    await forward(page, at(`${p.o}/teams`));
    await expect(heading(page, "Teams")).toBeVisible();
    await expect.poll(() => scrollY(page)).toBe(0);
    await back(page, list);
    await expect(open).toHaveAttribute("aria-expanded", "true");
    await expect.poll(() => scrollY(page)).toBe(y);
    // The page before it was at the top.
    await back(page, at(p.o));
    await expect.poll(() => scrollY(page)).toBe(0);
    // The list loads again behind the page: let what's in flight finish.
    await page.unrouteAll({ behavior: "wait" });
  });

  test("the master list, once it has gone from the cache: its first page, at the top, with every row closed, and afresh after a reload", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const list = at(`${p.o}/app-registrations`);
    const answers = await manyAppRegistrations(page, p.api);
    await page.setViewportSize({ width: 1280, height: 500 });
    await page.clock.install();
    await openOverview(page, p.org);
    await orgTab(page, "App registrations").click();
    await page.getByRole("button", { name: "Show 25 more" }).click();
    await expect(copies(page)).toHaveCount(50);
    await page
      .getByRole("button", { name: "Show the client secrets of Fabrikam copy 003" })
      .click();
    const open = page.getByRole("button", { name: "Hide the client secrets of Fabrikam copy 003" });
    await expect(open).toHaveAttribute("aria-expanded", "true");
    const y = await scrollWindow(page);
    expect(y).toBeGreaterThan(0);

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    // 31 minutes on, the list has gone from the query cache, and on Back
    // it loads again, slowly (lists-at-scale.md §4.5).
    await page.clock.fastForward("31:00");
    const release = answers.hold();
    await back(page, list);
    await expect(page.getByText("Loading app registrations…")).toBeAttached();
    release();
    // Its first page, at the top, and the row that was open is closed.
    await expect(copies(page)).toHaveCount(25);
    await expect(
      page.getByRole("button", { name: "Show the client secrets of Fabrikam copy 003" }),
    ).toHaveAttribute("aria-expanded", "false");
    await layout(page);
    expect(await scrollY(page)).toBe(0);
    await expect(page.getByRole("button", { name: "Show 25 more" })).toBeVisible();

    // They're kept in memory, not browser storage: a reload starts afresh,
    // at the top, with every row closed.
    await page
      .getByRole("button", { name: "Show the client secrets of Fabrikam copy 003" })
      .click();
    await scrollWindow(page);
    await page.reload();
    await expect(
      page.getByRole("button", { name: "Show the client secrets of Fabrikam copy 003" }),
    ).toHaveAttribute("aria-expanded", "false");
    await expect.poll(() => scrollY(page)).toBe(0);
    // The list loads again behind the page: let what's in flight finish.
    await page.unrouteAll({ behavior: "wait" });
  });

  test("the master list, after many filters on the page after it: still where it was", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const list = at(`${p.o}/app-registrations`);
    await moreAppRegistrations(page, p.api, { paged: false });
    await page.setViewportSize({ width: 1280, height: 500 });
    await openOverview(page, p.org);
    await orgTab(page, "App registrations").click();
    await expect(page.getByRole("main").getByRole("link", { name: /^Fabrikam copy/ })).toHaveCount(
      6,
    );
    const y = await scrollWindow(page);
    expect(y).toBeGreaterThan(0);

    // More filter changes than the entries remembered: each changes the
    // entry it's on, so they're still one entry.
    await orgTab(page, "Teams").click();
    const which = page.getByRole("main").getByRole("group", { name: "Which Teams" });
    for (let i = 0; i < 55; i++) {
      const mine = i % 2 === 0;
      await which.getByRole("button", { name: mine ? /^Your Teams/ : /^All Teams/ }).click();
      await expect(page).toHaveURL(at(`${p.o}/teams`, `?mine=${String(mine)}`));
    }
    await back(page, list);
    await expect(page.getByRole("main").getByRole("link", { name: /^Fabrikam copy/ })).toHaveCount(
      6,
    );
    await expect.poll(() => scrollY(page)).toBe(y);
    await page.unrouteAll({ behavior: "wait" });
  });

  test("the master list, after a change on an app registration's page: has it on Back within the minute", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    if (!payroll) throw new Error("No tenant");
    const list = at(`${p.o}/app-registrations`);
    await openOverview(page, p.org);
    await orgTab(page, "App registrations").click();
    const row = page.getByRole("row", { name: /Contoso Payroll API/ });
    await expect(row).toContainText("Partially managed");
    await row.getByRole("link", { name: "Contoso Payroll API", exact: true }).click();
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();
    await openTab(page, "Client secrets");
    const secrets = page.getByRole("tabpanel", { name: /^Client secrets/ });
    await secrets
      .getByRole("row", { name: /payroll-prod/ })
      .getByRole("button", { name: "Actions for the client secret payroll-prod" })
      .click();
    await page.getByRole("menuitem", { name: "Exempt…" }).click();
    const dialog = page.getByRole("dialog", { name: "Exempt the client secret payroll-prod" });
    await dialog.getByLabel("Reason").fill("Pasted into the vendor’s portal by hand.");
    await dialog.getByRole("button", { name: "Exempt" }).click();
    await expect(dialog).toBeHidden();

    await back(page, at(payroll.path));
    await back(page, list);
    // The change is in its row, from the app registration's own page, and
    // the check of the list, marked out of date, finds nothing else.
    await expect(row).toContainText("Exempt");
    await expect(row).not.toContainText("Partially managed");
    await expect(
      page.getByRole("region", { name: "Notifications" }).getByText("This list has changed"),
    ).toHaveCount(0);
  });

  // A list that isn't paged loads again with one request, so the window
  // follows its page as it grows. A paged one opens at the top instead
  // (above). Every list that can grow with the Organization pages now
  // (lists-at-scale.md slice 9), so these use the Key Vault connections,
  // which are small by nature, as they used the Invitations tab until slice
  // 9, a Team's Members tab until slice 6, and the Members page until slice 5.
  test("the Key Vault connections, once they have gone from the cache: where it was, once it has loaded", async ({
    page,
  }) => {
    const p = await setUp(page);
    const list = at(`${p.o}/key-vaults/connections`);
    const answers = await moreConnections(page, p.api);
    await page.setViewportSize({ width: 1280, height: 500 });
    await page.clock.install();
    await openConnections(page, p.org);
    const y = await scrollWindow(page);
    expect(y).toBeGreaterThan(0);

    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    // Six minutes on, the list has gone from the query cache, and on Back
    // it loads again, slowly: the page is short until it has.
    await page.clock.fastForward("06:00");
    const release = answers.hold();
    await back(page, list);
    await expect(connectionsLoading(page)).toBeAttached();
    release();
    await expect(connectionCopies(page)).toHaveCount(20);
    await expect.poll(() => scrollY(page)).toBe(y);
    await page.unrouteAll({ behavior: "wait" });
  });

  test("the Key Vault connections, once they have gone from the cache: moving the window stops it following", async ({
    page,
  }) => {
    const p = await setUp(page);
    const list = at(`${p.o}/key-vaults/connections`);
    const answers = await moreConnections(page, p.api);
    await page.setViewportSize({ width: 1280, height: 300 });
    await page.clock.install();
    await openConnections(page, p.org);
    const y = await scrollWindow(page);
    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await page.clock.fastForward("06:00");
    const release = answers.hold();
    await back(page, list);
    await expect(connectionsLoading(page)).toBeAttached();
    // The short page stopped the window short of where it was.
    const short = await scrollY(page);
    expect(short).toBeGreaterThan(20);
    expect(short).toBeLessThan(y);
    // Moved without a key, a wheel or a touch, as by dragging the scrollbar.
    const moved = await scrollWindow(page, short - 20);
    release();
    await expect(connectionCopies(page)).toHaveCount(20);
    // Once the page has laid out what loaded, the window is where it was moved.
    await layout(page);
    expect(await scrollY(page)).toBe(moved);
    await page.unrouteAll({ behavior: "wait" });
  });

  test("the Key Vault connections, once they have gone from the cache: a move as the page grows still stops it following", async ({
    page,
  }) => {
    const p = await setUp(page);
    const list = at(`${p.o}/key-vaults/connections`);
    const answers = await moreConnections(page, p.api);
    await page.setViewportSize({ width: 1280, height: 300 });
    await page.clock.install();
    await openConnections(page, p.org);
    const y = await scrollWindow(page);
    await orgTab(page, "Teams").click();
    await expect(heading(page, "Teams")).toBeVisible();
    await page.clock.fastForward("06:00");
    const release = answers.hold();
    await back(page, list);
    await expect(connectionsLoading(page)).toBeAttached();
    const short = await scrollY(page);
    expect(short).toBeGreaterThan(20);
    // The page grows below the window as it's moved, in one go, as a click
    // in the scrollbar's track might land as a list grows.
    const moved = await page.evaluate(
      (to) =>
        new Promise<number>((resolve) => {
          const more = document.createElement("div");
          more.style.height = "40px";
          document.querySelector("main")?.append(more);
          window.addEventListener(
            "scroll",
            () => {
              resolve(window.scrollY);
            },
            { once: true },
          );
          window.scrollTo(0, to);
        }),
      short - 20,
    );
    expect(moved).toBe(short - 20);
    release();
    await expect(connectionCopies(page)).toHaveCount(20);
    await layout(page);
    expect(await scrollY(page)).toBe(moved);
    expect(moved).toBeLessThan(y);
    await page.unrouteAll({ behavior: "wait" });
  });

  test("an app registration's tabs: Back and Forward return each to where it was scrolled", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const payroll = p.tenant?.payroll;
    if (!payroll) throw new Error("No tenant");
    await page.setViewportSize({ width: 1280, height: 500 });
    await openOverview(page, p.org);
    await page.goto(payroll.path);
    await expect(heading(page, "Contoso Payroll API")).toBeVisible();
    await openTab(page, "Details");
    await expect(page).toHaveURL(at(payroll.path, "?tab=details"));
    // Down the page, with the tabs still in view, below the top bar.
    const tabs = await page
      .getByRole("tablist")
      .evaluate((t) => t.getBoundingClientRect().top + window.scrollY);
    const y = await scrollWindow(page, tabs - 120);
    expect(y).toBeGreaterThan(0);
    await openTab(page, "Activity");
    await expect(page).toHaveURL(at(payroll.path, "?tab=activity"));
    await scrollWindow(page, 0);

    await back(page, at(payroll.path, "?tab=details"));
    await expectTab(page, "Details");
    await expect.poll(() => scrollY(page)).toBe(y);
    await forward(page, at(payroll.path, "?tab=activity"));
    await expectTab(page, "Activity");
    await expect.poll(() => scrollY(page)).toBe(0);
    await back(page, at(payroll.path, "?tab=details"));
    await expect.poll(() => scrollY(page)).toBe(y);
  });
});

// Coming back to a list is all or nothing (lists-at-scale.md §4.5): every
// row that was loaded, and the window exactly where it was, while the list
// is cached; its first page, at the top, once it isn't.
test.describe("a long list comes back exactly", () => {
  for (const { width, height } of [
    { width: 1280, height: 700 },
    { width: 390, height: 800 },
  ]) {
    test(`at ${String(width)}px: 100 rows, the 90th where it was to the pixel, and no request within the minute`, async ({
      page,
    }) => {
      const p = await setUp(page, { tenant: true });
      const list = at(`${p.o}/app-registrations`);
      const answers = await manyAppRegistrations(page, p.api);
      await page.setViewportSize({ width, height });
      await openOverview(page, p.org);
      await openOrgPage(page, "App registrations");
      for (const shown of [50, 75, 100]) {
        await page.getByRole("button", { name: "Show 25 more" }).click();
        await expect(copies(page)).toHaveCount(shown);
      }
      // The 90th row, part of the way down the window.
      const row = page.getByRole("main").getByRole("link", { name: "Fabrikam copy 090" });
      await row.evaluate((el) => {
        el.scrollIntoView({ block: "center" });
      });
      await layout(page);
      const y = await scrollY(page);
      const top = await topOf(page, "Fabrikam copy 090");
      expect(y).toBeGreaterThan(0);

      await openOrgPage(page, "Teams");
      await expect(heading(page, "Teams")).toBeVisible();
      const before = answers.list.requests.length;
      await back(page, list);
      await expect(copies(page)).toHaveCount(100);
      await expect.poll(() => scrollY(page)).toBe(y);
      expect(await topOf(page, "Fabrikam copy 090")).toBe(top);
      // Nothing above the rows moved them afterwards, and nothing was asked.
      await page.waitForTimeout(500);
      expect(await scrollY(page)).toBe(y);
      expect(await topOf(page, "Fabrikam copy 090")).toBe(top);
      expect(answers.list.requests.length).toBe(before);
      await page.unrouteAll({ behavior: "wait" });
    });
  }

  test("12 minutes on: two requests, the rows' age, and a list that has changed says so until Refresh list", async ({
    page,
  }) => {
    const p = await setUp(page, { tenant: true });
    const list = at(`${p.o}/app-registrations`);
    const answers = await manyAppRegistrations(page, p.api);
    await page.setViewportSize({ width: 1280, height: 700 });
    await page.clock.install();
    await openOverview(page, p.org);
    await openOrgPage(page, "App registrations");
    await page.getByRole("button", { name: "Show 25 more" }).click();
    await expect(copies(page)).toHaveCount(50);
    // The page after is fetched ahead.
    await expect.poll(() => answers.list.requests).toContain("50");
    const y = await scrollWindow(page);
    expect(y).toBeGreaterThan(0);

    await openOrgPage(page, "Teams");
    await expect(heading(page, "Teams")).toBeVisible();
    await page.clock.fastForward("12:00");
    // One was added meanwhile.
    answers.list.count = 121;
    const before = answers.list.requests.length;
    await back(page, list);
    await expect(copies(page)).toHaveCount(50);
    const status = page.getByRole("main").getByRole("status").first();
    await expect(status).toHaveText("121 app registrations");
    await expect(status.locator("..")).toHaveText(
      "121 app registrations · loaded 12 min ago Refresh",
    );
    // The first page, with the true total, and the page fetched ahead again.
    await expect.poll(() => answers.list.requests.slice(before)).toEqual(["", "50"]);
    const notice = page.getByRole("region", { name: "Notifications" });
    await expect(notice).toContainText("This list has changed since it loaded.");
    await expect(notice).toContainText("It has 1 more app registration now.");
    // The rows are kept, and so is the window.
    await expect(copies(page)).toHaveCount(50);
    expect(await scrollY(page)).toBe(y);
    // It stays: a toast would have gone in 6 seconds.
    await page.clock.fastForward("00:10");
    await expect(notice).toContainText("This list has changed since it loaded.");

    await notice.getByRole("button", { name: "Refresh list" }).click();
    await expect(copies(page)).toHaveCount(25);
    await expect.poll(() => scrollY(page)).toBe(0);
    await expect(status).toBeFocused();
    await expect(notice).not.toContainText("This list has changed since it loaded.");
    await expect(status.locator("..")).toHaveText("121 app registrations");
    await page.unrouteAll({ behavior: "wait" });
  });
});

test("how a page was left is kept in memory, and nothing goes in browser storage", async ({
  page,
}) => {
  const p = await setUp(page, { tenant: true });
  const list = at(`${p.o}/app-registrations`);
  await moreAppRegistrations(page, p.api, { paged: false });
  await page.setViewportSize({ width: 1280, height: 500 });
  const storage = () =>
    page.evaluate(() => ({ local: localStorage.length, session: sessionStorage.length }));
  await openOverview(page, p.org);
  expect(await storage()).toEqual({ local: 0, session: 0 });

  await orgTab(page, "App registrations").click();
  await page.getByRole("button", { name: "Show the client secrets of Fabrikam copy 6" }).click();
  const open = page.getByRole("button", { name: "Hide the client secrets of Fabrikam copy 6" });
  const y = await scrollWindow(page);
  expect(y).toBeGreaterThan(0);
  // To a Team's page and its tabs, and back.
  await orgTab(page, "Teams").click();
  await page.getByRole("main").getByRole("link", { name: "Payments" }).click();
  await expect(heading(page, "Payments")).toBeVisible();
  await openTab(page, "App registrations");
  await openTab(page, "Activity");

  await back(page, at(p.team, "?tab=app-registrations"));
  await back(page, at(p.team));
  await back(page, at(`${p.o}/teams`));
  await back(page, list);
  await expect(open).toHaveAttribute("aria-expanded", "true");
  await expect.poll(() => scrollY(page)).toBe(y);
  await forward(page, at(`${p.o}/teams`));
  await forward(page, at(p.team));
  await forward(page, at(p.team, "?tab=app-registrations"));
  await back(page, at(p.team));
  await back(page, at(`${p.o}/teams`));
  await back(page, list);
  await expect(open).toHaveAttribute("aria-expanded", "true");
  await expect.poll(() => scrollY(page)).toBe(y);
  expect(await storage()).toEqual({ local: 0, session: 0 });

  // Leaving the page, as a reload does, writes nothing either.
  await page.reload();
  await expect(
    page.getByRole("button", { name: "Show the client secrets of Fabrikam copy 6" }),
  ).toHaveAttribute("aria-expanded", "false");
  expect(await storage()).toEqual({ local: 0, session: 0 });
  // The list loads again behind the page: let what's in flight finish.
  await page.unrouteAll({ behavior: "wait" });
});

test.describe("what a person was doing is never restored", () => {
  test("a dialog open on Back is gone on Forward, and did nothing", async ({ page }) => {
    const p = await setUp(page);
    await openOverview(page, p.org);
    // Inside the app, so Back and Forward stay in the page, with all it remembers.
    await orgTab(page, "Teams").click();
    await page.getByRole("main").getByRole("link", { name: "Payments" }).click();
    await expect(heading(page, "Payments")).toBeVisible();
    await page.getByRole("button", { name: "Delete Team…" }).click();
    const dialog = page.getByRole("dialog", { name: "Delete the Payments Team?" });
    await dialog.getByRole("textbox", { name: "Team name" }).fill("Payments");

    await back(page, at(`${p.o}/teams`));
    await expect(heading(page, "Teams")).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await forward(page, at(p.team));
    await expect(heading(page, "Payments")).toBeVisible();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    // Opening it again starts afresh.
    await page.getByRole("button", { name: "Delete Team…" }).click();
    await expect(dialog.getByRole("textbox", { name: "Team name" })).toHaveValue("");
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    const teamId = p.team.split("/").at(-1) ?? "";
    expect((await page.request.get(`${p.api}/teams/${teamId}`)).status()).toBe(200);
  });

  test("unsaved input is gone on Back, and the form shows what's saved", async ({ page }) => {
    const p = await setUp(page);
    const defaults = `${p.o}/defaults`;
    await openOverview(page, p.org);
    await orgTab(page, "Defaults").click();
    const handling = page.getByRole("combobox", { name: "Orphan handling" });
    await expect(handling).toHaveValue("delete");
    await handling.selectOption("report_only");

    // Lookout asks before the change is abandoned (Saving settings).
    await orgTab(page, "Teams").click();
    await page
      .getByRole("dialog", { name: "Leave without saving?" })
      .getByRole("button", { name: "Discard changes" })
      .click();
    await expect(heading(page, "Teams")).toBeVisible();
    await back(page, at(defaults));
    await expect(handling).toHaveValue("delete");
    await forward(page, at(`${p.o}/teams`));
    await back(page, at(defaults));
    await expect(handling).toHaveValue("delete");
  });

  test("an email's stop link is read once: Back and Forward never ask again", async ({ page }) => {
    const p = await setUp(page);
    const teamId = p.team.split("/").at(-1) ?? "";
    const notifications = `${p.o}/notifications`;
    const link = `${notifications}?team=${teamId}&stop=digest`;
    const dialog = page.getByRole("dialog", {
      name: "Turn off the Team digest from the Payments Team?",
    });
    const notificationsHeading = heading(page, "Notifications");

    await test.step("left with its question open", async () => {
      await openOverview(page, p.org);
      // Pushed onto the history from the page, without loading it again: the
      // router's history takes a pushState for a navigation, as a link's.
      // So Back and Forward stay in the page, with all it remembers.
      await page.evaluate((to) => {
        window.history.pushState(null, "", to);
      }, link);
      await expect(dialog).toBeVisible();
      // Once read, it leaves the URL in place of its entry.
      await expect(page).toHaveURL(at(notifications));
      await back(page, at(p.o));
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await forward(page, at(notifications));
      await expect(notificationsHeading).toBeVisible();
      await expect(page.getByRole("dialog")).toHaveCount(0);
    });

    await test.step("confirmed, then left", async () => {
      await openOverview(page, p.org);
      await page.goto(link);
      await dialog.getByRole("button", { name: "Turn off" }).click();
      await expect(dialog).toHaveCount(0);
      await expect(page).toHaveURL(at(notifications));
      await orgTab(page, "Teams").click();
      await expect(heading(page, "Teams")).toBeVisible();
      await back(page, at(notifications));
      await expect(notificationsHeading).toBeVisible();
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await back(page, at(p.o));
      await forward(page, at(notifications));
      await expect(notificationsHeading).toBeVisible();
      await expect(page.getByRole("dialog")).toHaveCount(0);
    });
  });
});
