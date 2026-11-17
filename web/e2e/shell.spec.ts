import { randomUUID } from "node:crypto";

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
    `${base}/subscriptions`,
    `${base}/invitations`,
    `${base}/entra-tenants`,
    `${base}/defaults`,
    `${base}/mail`,
    `${base}/deliveries`,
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
