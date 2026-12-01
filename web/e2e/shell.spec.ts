import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme, axeViolations } from "./axe";
import { createOrganization, openAccountMenu, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection. In fake mode any tenant ID works with
// it, as a copy of the fake Contoso tenant, so each run registers an Entra
// tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/** How wide the page is, including anything that overflows it sideways. */
function scrollWidth(page: Page) {
  return page.evaluate(() => document.documentElement.scrollWidth);
}

test("every Organization page fits a phone without scrolling sideways, under one title", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Shell");
  const team = `Shell ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // An Entra tenant, synced, and a Team, so the detail pages have something
  // to show.
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(randomUUID());
  await form.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await form.getByLabel("Client ID").fill(fakeContoso.clientId);
  await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  const teamPath = new URL(page.url()).pathname;
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Contoso HR Portal" })).toBeVisible();
  const appPath = new URL(page.url()).pathname;
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Avery Operator" })).toBeVisible();
  const memberPath = new URL(page.url()).pathname;

  await page.setViewportSize({ width: 390, height: 844 });
  const base = `/o/${org.slug}`;
  const pages = [
    base,
    `${base}/app-registrations`,
    appPath,
    `${base}/teams`,
    teamPath,
    `${base}/members`,
    memberPath,
    `${base}/notifications`,
    `${base}/members?tab=invitations`,
    `${base}/entra-tenants`,
    `${base}/defaults`,
    `${base}/email`,
    `${base}/email/deliveries`,
    `${base}/requests`,
    `${base}/audit`,
    `${base}/nowhere`,
    // The operator console's pages, in the same shell.
    "/platform",
    "/platform/operators",
    "/platform/audit",
  ];
  for (const path of pages) {
    await test.step(path, async () => {
      await page.goto(path);
      await expect(page.getByRole("main")).toBeVisible();
      await page.waitForLoadState("networkidle");
      expect(await scrollWidth(page)).toBe(390);
      // Each page has one title, inside main, and the shell's top bar is
      // the one banner.
      await expect(page.locator("h1")).toHaveCount(1);
      await expect(page.getByRole("main").getByRole("heading", { level: 1 })).toBeVisible();
      await expect(page.getByRole("banner")).toHaveCount(1);
    });
  }
});

test("on a phone the sidebar is a drawer", async ({ page }) => {
  const org = unique("E2E Drawer");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await page.setViewportSize({ width: 390, height: 844 });

  // Only the drawer has the sidebar, once it's open.
  const sidebar = page.getByRole("navigation", { name: "Main" });
  await expect(sidebar).toBeHidden();
  const button = page.getByRole("button", { name: "Open navigation" });
  await button.click();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  await expect(drawer.getByRole("navigation", { name: "Main" })).toBeVisible();
  expect(await scrollWidth(page)).toBe(390);

  await page.keyboard.press("Escape");
  await expect(drawer).toBeHidden();
  await expect(button).toBeFocused();

  // Following a link in it closes it.
  await button.click();
  await orgTab(page, "Members").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/members$`));
  await expect(drawer).toBeHidden();
});

test("the account block opens the Account page, and its menu's Colour scheme opens Appearance", async ({
  page,
}) => {
  await signIn(page, /Avery Operator/);
  await page.goto("/platform");
  const nav = page.getByRole("navigation", { name: "Main" });
  const block = nav.getByRole("link", {
    name: "Avery Operator, avery@contoso.example. Open your Account",
  });
  // Two targets, each reached on its own.
  await block.focus();
  await page.keyboard.press("Tab");
  await expect(nav.getByRole("button", { name: "Account menu" })).toBeFocused();

  await block.click();
  await expect(page).toHaveURL(/\/account$/);
  await expect(page.getByRole("heading", { level: 1, name: "Avery Operator" })).toBeVisible();
  await expect(block).toHaveAttribute("aria-current", "page");

  await page.goto("/platform");
  let menu = await openAccountMenu(page);
  await expect(menu.getByRole("menuitem")).toHaveText([
    "Account",
    "Colour scheme Tidewater",
    "Sign out",
  ]);
  await menu.getByRole("menuitem", { name: "Colour scheme Tidewater" }).click();
  await expect(page).toHaveURL(/\/account#appearance$/);
  const appearance = page.getByRole("region", { name: "Appearance" });
  await expect(appearance).toBeInViewport();
  // Focus is on the card, so the keyboard goes on to the schemes.
  await expect(page.locator("#appearance")).toBeFocused();
  await appearance.getByRole("radio", { name: /^Dusk/ }).click();
  menu = await openAccountMenu(page);
  await expect(menu.getByRole("menuitem", { name: "Colour scheme Dusk" })).toBeVisible();
  await page.keyboard.press("Escape");

  // On a phone, the block is in the drawer, which closes as it opens the page.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/platform");
  await page.getByRole("button", { name: "Open navigation" }).click();
  const drawer = page.getByRole("dialog", { name: "Navigation" });
  await drawer.getByRole("link", { name: /\. Open your Account$/ }).click();
  await expect(page).toHaveURL(/\/account$/);
  await expect(drawer).toBeHidden();
  await expect(page.getByRole("region", { name: "Appearance" })).toBeVisible();
});

test("an unknown address says so in the shell, and points to the Overview", async ({ page }) => {
  const org = unique("E2E Not Found");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // Under a page that frames others too, outside any Organization, and at
  // an address that can't be decoded.
  for (const path of [
    `/o/${org.slug}/nowhere`,
    `/o/${org.slug}/email/nowhere`,
    "/nowhere",
    `/o/${org.slug}/%FF`,
  ]) {
    await test.step(path, async () => {
      await page.goto(path);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText("Page not found");
      await expect(page.getByRole("main").getByRole("alert")).toContainText(
        "Lookout has no page at this address.",
      );
      await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
      expect(await axeInEachTheme(page, {})).toEqual([]);
    });
  }

  await page.goto(`/o/${org.slug}/nowhere`);
  const overview = page.getByRole("main").getByRole("link", { name: "Overview" });
  await overview.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(page.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
});

// An error's own text, which no page may show.
const rawError = "pq: relation accounts at handler.go:42, Bearer eyJhbGciOiJub25lIn0";

test("a failing GET /api/v1/me says so, with no shell, and Reload recovers", async ({ page }) => {
  await signIn(page, /Avery Operator/);
  await page.route("**/api/v1/me", (route) =>
    route.fulfill({ status: 500, json: { code: "internal", message: rawError } }),
  );
  await page.goto("/account");
  // Once the app has given up retrying.
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Something went wrong", {
    timeout: 20_000,
  });
  await expect(page.getByRole("alert")).toContainText("Lookout couldn’t show this page.");
  await expect(page.locator("body")).not.toContainText(/pq:|Bearer|HTTP 500|Show Error/);
  await expect(page.getByRole("navigation", { name: "Main" })).toHaveCount(0);
  expect(await axeInEachTheme(page, {})).toEqual([]);

  await page.unroute("**/api/v1/me");
  await page.keyboard.press("Tab");
  await expect(page.getByRole("button", { name: "Reload" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { level: 1, name: "Avery Operator" })).toBeVisible();
});

test("a failing GET /api/v1/me at an address that can't be decoded says so, and isn't asked for again", async ({
  page,
}) => {
  await signIn(page, /Avery Operator/);
  let requests = 0;
  await page.route("**/api/v1/me", (route) => {
    requests++;
    return route.fulfill({ status: 500, json: { code: "internal", message: rawError } });
  });
  await page.goto("/o/contoso/%FF");
  const title = page.getByRole("heading", { level: 1, name: "Something went wrong" });
  await expect(title).toBeVisible({ timeout: 20_000 });
  const asked = requests;
  // Long enough for another try and its first retries.
  await page.waitForTimeout(4_000);
  await expect(title).toBeVisible();
  expect(requests).toBe(asked);
  await expect(page.locator("body")).not.toContainText(/pq:|Bearer|HTTP 500/);
});

test("a page that fails says so in the shell, where a tab that fails keeps its page's tabs", async ({
  page,
}) => {
  const org = unique("E2E Error");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  // The list's path, whatever its query.
  await page.route(
    (url) => /^\/api\/v1\/orgs\/[^/]+\/members$/.test(url.pathname),
    (route) => route.fulfill({ json: { members: [{ account: null }], message: rawError } }),
  );
  await page.route("**/api/v1/orgs/*/notification-deliveries", (route) =>
    route.fulfill({ json: { deliveries: [null], message: rawError } }),
  );

  for (const [tab, path, title] of [
    ["Members", "members", "Something went wrong"],
    ["Email", "email/deliveries", "Email"],
  ] as const) {
    await test.step(path, async () => {
      await page.goto(`/o/${org.slug}/${path}`);
      await expect(page.getByRole("alert")).toContainText("Lookout couldn’t show this page.");
      await expect(page.locator("h1")).toHaveText([title]);
      await expect(page.locator("main")).toHaveCount(1);
      await expect(page.locator("body")).not.toContainText(/pq:|Bearer|TypeError|Show Error/);
      await expect(orgTab(page, tab)).toHaveAttribute("aria-current", "page");
      expect(await axeInEachTheme(page, {})).toEqual([]);
    });
  }

  // Another tab, and another page, still open.
  await page.getByRole("navigation", { name: "Email" }).getByText("Mail connection").click();
  await expect(page.getByRole("form", { name: "Mail connection" })).toContainText("Not set up");
  await expect(page.getByText("Lookout couldn’t show this page.")).toHaveCount(0);
});

// A pending Claim request, as the API lists it. The sidebar shows only the
// count.
const pendingClaimRequest = {
  id: "5e5e5e5e-0000-4000-8000-000000000001",
  appRegistration: {
    id: "c1c1c1c1-0000-4000-8000-000000000001",
    displayName: "Contoso Orders",
    appId: "e1e1e1e1-0000-4000-8000-000000000001",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  },
  team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
  requestedBy: { id: "d0d0d0d0-0000-4000-8000-000000000001", displayName: "Dana Invitee" },
  justification: "Payments runs it.",
  status: "pending",
  createdAt: "2026-11-15T12:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
};

/** The axe violations inside selector, as each rule and its targets. */
async function partAxeViolations(page: Page, selector: string) {
  // Nothing at all is animated here, so not even a skeleton is still showing.
  await page.waitForFunction(() =>
    document.getAnimations().every((a) => a.playState !== "running"),
  );
  return [
    ...(await axeViolations(page, { include: selector })),
    // Experimental, so it runs only when named: a name made from an
    // element's content must contain its visible text.
    ...(await axeViolations(page, {
      include: selector,
      rules: ["label-content-name-mismatch"],
    })),
  ];
}

for (const colorScheme of ["light", "dark"] as const) {
  test.describe(`in the ${colorScheme} theme`, () => {
    test.use({ colorScheme });

    test("the sidebar has no accessibility violations, beside the page or in the drawer", async ({
      page,
    }) => {
      const org = unique("E2E Sidebar");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);
      // A pending Claim request to decide, so Requests shows its count.
      await page.route("**/api/v1/orgs/*/claim-requests?status=pending*", (route) =>
        route.fulfill({ json: { claimRequests: [pendingClaimRequest] } }),
      );
      await page.reload();

      await page.setViewportSize({ width: 1280, height: 800 });
      await expect(orgTab(page, "Requests, 1 to decide")).toBeVisible();
      expect(await partAxeViolations(page, 'nav[aria-label="Main"]')).toEqual([]);

      await page.setViewportSize({ width: 390, height: 844 });
      await page.getByRole("button", { name: "Open navigation" }).click();
      await expect(orgTab(page, "Requests, 1 to decide")).toBeVisible();
      expect(await partAxeViolations(page, '[role="dialog"]')).toEqual([]);
    });

    test("the Account menu and the Organization switcher have no accessibility violations", async ({
      page,
    }) => {
      const first = unique("E2E Menus A");
      const second = unique("E2E Menus B");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, first);
      await createOrganization(page, second);

      await openAccountMenu(page);
      expect(await partAxeViolations(page, '[role="menu"]')).toEqual([]);
      await page.keyboard.press("Escape");

      await page.getByRole("button", { name: /\. Switch Organization$/ }).click();
      const organizations = page.getByRole("menu", { name: "Organizations" });
      await expect(
        organizations.getByRole("menuitem", { name: second.name, exact: true }),
      ).toBeVisible();
      expect(await partAxeViolations(page, '[role="menu"]')).toEqual([]);
    });

    test("the Help menu opens from the keyboard, with no accessibility violations", async ({
      page,
    }) => {
      const org = unique("E2E Help");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);
      const version = await page.evaluate(async () => {
        const res = await fetch("/api/v1/me");
        return ((await res.json()) as { lookoutVersion: string }).lookoutVersion;
      });

      for (const width of [1280, 390]) {
        await test.step(`${String(width)}px wide`, async () => {
          await page.setViewportSize({ width, height: 844 });
          const help = page.getByRole("banner").getByRole("button", { name: "Help" });
          await help.focus();
          await page.keyboard.press("Enter");
          const menu = page.getByRole("menu", { name: "Help" });
          await expect(menu).toBeVisible();
          await expect(menu.getByRole("menuitem", { name: /^Report a bug/ })).toHaveAttribute(
            "href",
            `https://github.com/JoshSLawrence/lookout-v3/issues/new?template=bug_report.yml&version=${encodeURIComponent(version)}`,
          );
          expect(await scrollWidth(page)).toBe(width);
          expect(await partAxeViolations(page, '[role="menu"]')).toEqual([]);

          // The arrow keys reach the version, so a screen reader reads it,
          // highlighted with no loss of contrast.
          await page.keyboard.press("End");
          await expect(
            menu.getByRole("menuitem", { name: `Lookout version ${version}` }),
          ).toBeFocused();
          expect(await partAxeViolations(page, '[role="menu"]')).toEqual([]);

          await page.keyboard.press("Escape");
          await expect(menu).toBeHidden();
          await expect(help).toBeFocused();
        });
      }
    });
  });
}
