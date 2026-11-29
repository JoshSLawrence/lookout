import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { createOrganization, csrf, fakeContoso, orgTab, signIn, unique } from "./helpers";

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
    clientSecrets: { id: string }[];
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
  const search = main.getByRole("searchbox", { name: "Team name contains" });
  const status = main.getByRole("status");
  await search.fill("PAY");
  await expect(page).toHaveURL(/[?&]q=PAY/);
  await main
    .getByRole("group", { name: "Which Teams" })
    .getByRole("button", { name: /^Your Teams/ })
    .click();
  await expect(page).toHaveURL(/[?&]mine=true/);
  await expect(status).toHaveText("1 Team · Your Teams · “PAY”");
  await main.getByRole("link", { name: "Payments" }).click();
  await expect(heading(page, "Payments")).toBeVisible();

  await back(page, /\/teams\?.*mine=true/);
  await expect(status).toHaveText("1 Team · Your Teams · “PAY”");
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
