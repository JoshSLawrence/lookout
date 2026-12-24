import { expect, type Browser, type Locator, type Page, type TestInfo } from "@playwright/test";

// Helpers shared by the end-to-end tests. They run against the Compose
// stack in fake mode, whose database outlives each run, so every test
// creates Organizations and addresses with names of its own.

export function unique(prefix: string) {
  const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
  return {
    suffix,
    name: `${prefix} ${suffix}`,
    slug: `${prefix.toLowerCase().replace(/ /g, "-")}-${suffix}`,
  };
}

/**
 * Makes page's browser context look like a client of its own, so its
 * sign-in starts have their own rate-limit budget rather than sharing the
 * one every test's browser would otherwise share. It sends X-Forwarded-For
 * with a random address in 198.18.0.0/15, which the web container's nginx
 * appends to. The browser reaches nginx through the published port, from
 * the Compose network's gateway, which is in LOOKOUT_TRUSTED_PROXIES as
 * any proxy on the host would be; so the API skips that hop and takes this
 * address, which isn't trusted, as the client. Returns the address.
 */
export async function actAsNewClient(page: Page): Promise<string> {
  const byte = () => Math.floor(Math.random() * 256);
  const address = [198, 18 + (byte() % 2), byte(), byte()].join(".");
  await page.context().setExtraHTTPHeaders({ "X-Forwarded-For": address });
  return address;
}

/**
 * Signs in as who. With no session, the app starts sign-in by itself, so
 * opening it lands on the fake sign-in page.
 */
export async function signIn(page: Page, who: RegExp) {
  await actAsNewClient(page);
  await page.goto("/");
  await page.getByRole("link", { name: who }).click();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
}

/**
 * Creates an Organization through the API, as a Platform operator, and opens
 * it. The operator console lists every Organization, which grows with each
 * run against a long-lived local database, so only organizations.spec.ts
 * creates one there (#387).
 */
export async function createOrganization(page: Page, org: { name: string; slug: string }) {
  const created = await page.request.post("/api/v1/platform/organizations", {
    headers: await csrf(page),
    data: { name: org.name, slug: org.slug },
  });
  expect(created.status(), await created.text()).toBe(201);
  await page.goto(`/o/${org.slug}`);
  await expect(page.getByRole("heading", { name: org.name, level: 1 })).toBeVisible();
}

/** What a request that changes something through the API sends. */
export async function csrf(page: Page) {
  const me = (await (await page.request.get("/api/v1/me")).json()) as { csrfToken: string };
  return { "X-Lookout-CSRF": me.csrfToken };
}

/**
 * Lets the Organization's Rotation bindings use a vault URI that isn't
 * registered, through the API, as page's Organization admin. A new
 * Organization doesn't.
 */
export async function allowUnregisteredVaults(page: Page, slug: string) {
  const path = `/api/v1/orgs/${slug}/key-vault-settings`;
  const { version } = (await (await page.request.get(path)).json()) as { version: number };
  const changed = await page.request.patch(path, {
    headers: await csrf(page),
    data: { unregisteredVaults: "allowed", unregisteredVaultConnection: null, version },
  });
  expect(changed.status()).toBe(200);
}

/**
 * A page of the open Organization in the sidebar, such as Teams or, in its
 * Administration group, Members.
 */
export function orgTab(page: Page, name: string) {
  return page
    .getByRole("navigation", { name: "Main" })
    .getByRole("navigation", { name: "Organization" })
    .getByRole("link", { name });
}

/** Opens the Members page's Invitations tab from the sidebar. */
export async function openInvitations(page: Page) {
  await orgTab(page, "Members").click();
  await page.getByRole("tab", { name: /^Invitations/ }).click();
  await expect(page).toHaveURL(/\/members\?tab=invitations$/);
}

/**
 * Picks a member with the member search labelled label, in scope: types
 * query, then picks the result whose name starts with name.
 */
export async function pickMember(
  scope: Page | Locator,
  label: string,
  query: string,
  name: string,
) {
  await scope.getByRole("combobox", { name: label }).fill(query);
  const option = scope
    .getByRole("listbox", { name: label })
    .getByRole("option", { name: new RegExp(`^${name}`) });
  await option.click();
  await expect(option).toHaveAttribute("aria-selected", "true");
}

/** Opens the signed-in Account's menu, at the foot of the sidebar, and returns it. */
export async function openAccountMenu(page: Page) {
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("button", { name: "Account menu" })
    .click();
  const menu = page.getByRole("menu", { name: "Account" });
  await expect(menu).toBeVisible();
  return menu;
}

/** Opens the Account page from the Account menu. */
export async function openAccountPage(page: Page) {
  const menu = await openAccountMenu(page);
  await menu.getByRole("menuitem", { name: "Account" }).click();
  await expect(page).toHaveURL(/\/account$/);
  // Its heading is the person's name, so it waits for a part of its own.
  await expect(page.getByRole("region", { name: "Appearance" })).toBeVisible();
}

/**
 * Invites Dana to the Organization open in page, and has her sign in and
 * accept in a browser context of her own, which it closes.
 */
export async function inviteDana(
  page: Page,
  browser: Browser,
  org: { name: string; slug: string },
) {
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Pending");

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await openAccountPage(dana);
  await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await danaContext.close();
}

/**
 * Invites Mallory to the Organization open in page, and has her accept in
 * a browser context of her own, whose page it returns. (Mallory, not
 * Blake: other tests rely on Blake belonging to no Organization.
 * Invitations match only the UPN, so hers is mallory@tailspin.example.)
 */
export async function inviteMallory(
  page: Page,
  browser: Browser,
  org: { name: string; slug: string },
) {
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page.getByRole("textbox", { name: "Email address" }).fill("mallory@tailspin.example");
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: /mallory@tailspin\.example/ })).toContainText(
    "Pending",
  );
  const mallory = await (await browser.newContext()).newPage();
  await signIn(mallory, /Mallory Spoofer/);
  await openAccountPage(mallory);
  await mallory.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(mallory).toHaveURL(new RegExp(`/o/${org.slug}$`));
  return mallory;
}

/**
 * How long a page, or a part of it, may take to settle where that's slow: a
 * first load on a Vite dev server that compiles on demand, a dialog's open
 * animation on a loaded machine, or a browser in the screenshot container.
 * Pass it as an assertion's options. CI's runners are about twice as slow as
 * a laptop.
 */
export const pageReady = { timeout: 20_000 };

/**
 * The fake Graph's Contoso connection (docs/setup/entra-connection.md): a
 * Tenant-wide tenant with six app registrations. In fake mode any tenant ID
 * works with it, as a copy of fake Contoso.
 */
export const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/**
 * The fake Graph's Contoso Customers connection: a Tenant-wide tenant that
 * has no delta queries, so Lookout gives it list syncs. Any tenant ID works
 * with it, as a copy of fake Contoso Customers.
 */
export const fakeContosoCustomers = {
  clientId: "8e3f4051-6273-4d84-9e95-f0a1b2c3d4e5",
  clientSecret: "fake-contoso-customers-connection-secret",
};

/** The five values of a new Rotation binding with nothing set in the Organization, for one made through the API. */
export const builtInSchedule = {
  lifetimeDays: 180,
  headsUpOffsetDays: 40,
  rotationThresholdDays: 30,
  deletionWarningOffsetDays: 15,
  gracePeriodDays: 0,
};

/** Creates a Team in the Organization open in page, and opens it. Returns its path. */
export async function createTeam(page: Page, name: string) {
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(name);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name })).toBeVisible();
  return new URL(page.url()).pathname;
}

/**
 * Registers a copy of fake Contoso in the Organization open in page, and
 * waits on the master list until the worker has synced its six app
 * registrations.
 */
export async function registerFakeContoso(
  page: Page,
  tenant: { tenantId: string; displayName: string },
) {
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(tenant.tenantId);
  await form.getByLabel("Display name").fill(tenant.displayName);
  await form.getByLabel("Client ID").fill(fakeContoso.clientId);
  await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
}

/**
 * Fails a screenshot test unless its browser is the one in the pinned
 * Playwright container, which rendered the baselines: the visual projects'
 * browser, once `mise run test:e2e` has started the container.
 */
export function requireScreenshotBrowser(testInfo: TestInfo) {
  if (!testInfo.project.use.connectOptions) {
    throw new Error(
      "The screenshot tests compare against baselines rendered in the pinned Playwright container. Run them with 'mise run test:e2e', which starts it, and update the baselines with 'mise run test:e2e:update-snapshots'.",
    );
  }
}

/**
 * Checks that a detail page's rail, named name, is beside the main column at
 * 1024px, staying in view as that scrolls, and after it at 1023px, with the page
 * no wider than the window in either. It leaves the window 1023px wide.
 */
export async function expectRailBesideThenAfter(page: Page, name: string) {
  const rail = page.getByRole("complementary", { name });
  const column = rail.locator("xpath=preceding-sibling::*[1]");
  const boxes = async () => {
    const [r, c] = [await rail.boundingBox(), await column.boundingBox()];
    if (!r || !c) throw new Error(`the rail, ${name}, or the main column isn't showing`);
    return { rail: r, column: c };
  };
  const pageWidth = () => page.evaluate(() => document.documentElement.scrollWidth);
  await page.setViewportSize({ width: 1024, height: 800 });
  await expect.poll(pageWidth).toBe(1024);
  await expect
    .poll(async () => {
      const b = await boxes();
      return b.rail.x >= b.column.x + b.column.width && Math.abs(b.rail.y - b.column.y) <= 1;
    })
    .toBe(true);

  // Taller than the window, whatever is in it, so there's somewhere to scroll.
  await column.evaluate((el) => {
    (el as HTMLElement).style.minHeight = "2400px";
  });
  await page.evaluate(() => {
    window.scrollTo(0, 600);
  });
  // Under the 52px top bar.
  await expect.poll(async () => (await boxes()).rail.y).toBe(64);

  await column.evaluate((el) => {
    (el as HTMLElement).style.minHeight = "";
  });
  await page.setViewportSize({ width: 1023, height: 800 });
  await expect.poll(pageWidth).toBe(1023);
  await expect
    .poll(async () => {
      const b = await boxes();
      return b.rail.y >= b.column.y + b.column.height;
    })
    .toBe(true);
}

/** The parts of an Entra tenant, as the API answers, that entraTenantFleet varies. */
interface FleetTenant {
  tenantId: string;
  displayName: string;
  usersMaySignIn: boolean;
  writeMode: { mode: string | null; grantedPermissions: string[]; checkedAt: string | null };
  sync: {
    inProgress: boolean;
    lastSucceededAt: string | null;
    lastFullSyncAt: string | null;
    lastError: string | null;
    lastErrorAt: string | null;
    failingSince: string | null;
    lagSeconds: number | null;
    mode: "delta" | "list";
    intervalSeconds: number;
    modeChangedAt: string | null;
  };
  signInApproval?: { status: string };
  appRegistrationCount: number;
}

/**
 * n Entra tenants (1, 3 or 10) made from real, one the API answered with,
 * for the Entra tenants table: the first three in the three write modes,
 * one of them Insufficient, and then one whose syncs fail, one never
 * synced, one syncing for the first time, and more that sync, one of them
 * after a sync that failed once. Each has a
 * fixed ID of its own, as the fake Graph can't be made to show these.
 */
export function entraTenantFleet<T extends FleetTenant>(real: T, n: 1 | 3 | 10): T[] {
  const copy = (i: number, displayName: string, change: (t: T) => void = () => undefined) => {
    const t = structuredClone(real);
    t.tenantId = `8f2c1e0a-5b7d-4c3e-9a1f-${String(i).padStart(12, "0")}`;
    t.displayName = displayName;
    change(t);
    return t;
  };
  const neverSynced = (t: T) => {
    t.writeMode = { mode: null, grantedPermissions: [], checkedAt: null };
    t.sync = {
      inProgress: false,
      lastSucceededAt: null,
      lastFullSyncAt: null,
      lastError: null,
      lastErrorAt: null,
      failingSince: null,
      lagSeconds: null,
      mode: "delta",
      intervalSeconds: 60,
      modeChangedAt: null,
    };
    t.appRegistrationCount = 0;
    t.usersMaySignIn = false;
  };
  const mode = (m: string, permissions: string[]) => (t: T) => {
    t.writeMode = { ...t.writeMode, mode: m, grantedPermissions: permissions };
  };
  const fleet = [
    real,
    copy(1, "Fabrikam", (t) => {
      mode("owned_only", ["Application.Read.All", "Application.ReadWrite.OwnedBy"])(t);
      t.appRegistrationCount = 3;
      t.usersMaySignIn = true;
      if (t.signInApproval) t.signInApproval.status = "not_approved";
    }),
    copy(2, "Tailspin Toys", (t) => {
      // It synced, then lost consent: a sync failed, which made its syncs
      // failing, before the next permission check found Insufficient. A
      // sync Insufficient stops keeps its error and counts no failure, so
      // failingSince stays set.
      mode("insufficient", ["Directory.Read.All"])(t);
      t.sync.lastError =
        "Microsoft Graph refused the request (403 Authorization_RequestDenied). Grant the connection Application.ReadWrite.All, then Test the connection.";
      t.sync.lastErrorAt = t.sync.lastSucceededAt;
      t.sync.failingSince = t.sync.lastSucceededAt;
      t.appRegistrationCount = 7;
    }),
    copy(3, "Northwind Traders", (t) => {
      t.sync.lastError = "Entra rejected the client secret. Enter a new one with Edit.";
      t.sync.lastErrorAt = t.sync.lastSucceededAt;
      t.sync.failingSince = t.sync.lastSucceededAt;
      t.appRegistrationCount = 41;
    }),
    copy(4, "Fabrikam B2C", neverSynced),
    copy(5, "Adatum", (t) => {
      neverSynced(t);
      t.sync.inProgress = true;
    }),
    copy(6, "Alpine Ski House", (t) => {
      mode("read_only", ["Application.Read.All"])(t);
      t.appRegistrationCount = 9;
    }),
    copy(7, "Contoso B2C", (t) => {
      // Its last sync failed, once: it isn't failing.
      t.sync.lastError = "Microsoft Graph throttled the request. Lookout tries again.";
      t.sync.lastErrorAt = t.sync.lastSucceededAt;
      t.appRegistrationCount = 12;
    }),
    copy(8, "Litware", (t) => {
      // No delta queries: a list sync, every 5 minutes.
      t.sync.mode = "list";
      t.sync.intervalSeconds = 300;
      t.sync.modeChangedAt = t.sync.lastSucceededAt;
      t.appRegistrationCount = 128;
    }),
    copy(9, "Wide World Importers", (t) => {
      mode("owned_only", ["Application.Read.All", "Application.ReadWrite.OwnedBy"])(t);
      t.appRegistrationCount = 57;
    }),
  ];
  return fleet.slice(0, n);
}

/**
 * The cell of row under the column headed header, found by the heading's
 * place among its table's, so it stays right when a column is added before
 * it, such as the box column of a table with selection. header is the
 * heading's text, exactly.
 */
export function cellUnder(row: Locator, header: string): Locator {
  if (header.includes('"'))
    throw new Error(`a heading with a double quote can't be named here: ${header}`);
  return row.locator(
    `xpath=td[count(ancestor::table[1]/thead/tr/th[normalize-space(.)="${header}"]/preceding-sibling::th) + 1]`,
  );
}
