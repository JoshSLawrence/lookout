import { randomUUID } from "node:crypto";

import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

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
    await expect(page.getByRole("status")).toHaveText("6 app registrations.", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal" }).click();
  await expect(page.getByRole("heading", { name: "Contoso HR Portal" })).toBeVisible();
  const appPath = new URL(page.url()).pathname;
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator" }).click();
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

const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** The axe violations inside selector, as each rule and its targets. */
async function axeViolations(page: Page, selector: string) {
  // Mid-animation, the sliding drawer's text has too little contrast.
  await page.waitForFunction(() =>
    document.getAnimations().every((a) => a.playState !== "running"),
  );
  const results = [
    await new AxeBuilder({ page }).include(selector).withTags(wcag).analyze(),
    // Experimental, so it runs only when named: a name made from an
    // element's content must contain its visible text.
    await new AxeBuilder({ page })
      .include(selector)
      .withRules(["label-content-name-mismatch"])
      .analyze(),
  ];
  return results.flatMap(({ violations }) =>
    violations.map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) })),
  );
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
      expect(await axeViolations(page, 'nav[aria-label="Main"]')).toEqual([]);

      await page.setViewportSize({ width: 390, height: 844 });
      await page.getByRole("button", { name: "Open navigation" }).click();
      await expect(orgTab(page, "Requests, 1 to decide")).toBeVisible();
      expect(await axeViolations(page, '[role="dialog"]')).toEqual([]);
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
          expect(await axeViolations(page, '[role="menu"]')).toEqual([]);

          // The arrow keys reach the version, so a screen reader reads it,
          // highlighted with no loss of contrast.
          await page.keyboard.press("End");
          await expect(
            menu.getByRole("menuitem", { name: `Lookout version ${version}` }),
          ).toBeFocused();
          expect(await axeViolations(page, '[role="menu"]')).toEqual([]);

          await page.keyboard.press("Escape");
          await expect(menu).toBeHidden();
          await expect(help).toBeFocused();
        });
      }
    });
  });
}
