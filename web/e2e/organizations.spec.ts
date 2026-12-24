import { expect, test } from "@playwright/test";

import { axeViolations } from "./axe";
import {
  cellUnder,
  createOrganization,
  csrf,
  openAccountPage,
  openInvitations,
  orgTab,
  pageReady,
  signIn,
  unique,
} from "./helpers";

test("a Platform operator creates an Organization and becomes its admin", async ({ page }) => {
  const org = unique("E2E Create");
  await signIn(page, /Avery Operator/);
  await page
    .getByRole("navigation", { name: "Platform" })
    .getByRole("link", { name: "Organizations" })
    .click();
  await expect(page.getByRole("heading", { name: "Operator console" })).toBeVisible();
  // The one test that creates an Organization in the console: the rest use
  // the API (createOrganization).
  await page.getByRole("textbox", { name: "Name" }).fill(org.name);
  await expect(page.getByRole("textbox", { name: "Slug" })).toHaveValue(org.slug);
  await page.getByRole("button", { name: "Create Organization" }).click();
  // The console lists every Organization, which a long-lived local database
  // has many of.
  const row = page.getByRole("row", { name: new RegExp(org.name) });
  await expect(row).toContainText(org.slug, pageReady);
  await row.getByRole("link", { name: `Open ${org.name}` }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(page.getByRole("heading", { name: org.name, level: 1 })).toBeVisible();
  await expect(page.getByText("Organization admin", { exact: true })).toBeVisible();

  await orgTab(page, "Audit log").click();
  await expect(page.getByRole("row", { name: /Created the Organization/ })).toContainText(
    "Avery Operator",
  );
});

test("an invitee signs in, accepts the Invitation and sees the Organization", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Invite");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Pending");

  // Dana is from another Entra tenant; the Invitation is what lets her in.
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await openAccountPage(dana);
  await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(dana.getByRole("heading", { name: org.name })).toBeVisible();
  await expect(dana.getByText("Member", { exact: true })).toBeVisible();
  await danaContext.close();

  await orgTab(page, "Members").click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toContainText("Member");
  await page.getByRole("tab", { name: /^Invitations/ }).click();
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Accepted");
});

test("someone with no Organizations lands on their Account page, invited or not", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Newcomer");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const invited = await page.request.post(`/api/v1/orgs/${org.slug}/invitations`, {
    headers: await csrf(page),
    data: { email: "robin@fabrikam.example", role: "member" },
  });
  expect(invited.status(), await invited.text()).toBe(201);

  // Robin, not Dana: no test has Robin accept an Invitation, so they have no
  // Organizations whichever tests ran before.
  const context = await browser.newContext();
  const robin = await context.newPage();
  await signIn(robin, /Robin Newcomer/);
  await expect(robin).toHaveURL(/\/account$/);
  const me = (await (await robin.request.get("/api/v1/me")).json()) as { organizations: unknown[] };
  expect(me.organizations).toEqual([]);

  // Only this test's Invitation: another run's may be waiting too.
  const decline = robin.getByRole("button", { name: `Decline the Invitation to ${org.name}` });
  await expect(
    robin.getByRole("button", { name: `Accept the Invitation to ${org.name}` }),
  ).toBeVisible();
  await decline.click();
  await expect(decline).toHaveCount(0);

  // The home page still goes there, in place, so Back doesn't return to it.
  await robin.goto("/sign-in?signedOut=true");
  await robin.goto("/");
  await expect(robin).toHaveURL(/\/account$/);
  await expect(robin.getByRole("heading", { level: 1, name: "Robin Newcomer" })).toBeVisible();
  await robin.goBack();
  await expect(robin).toHaveURL(/\/sign-in\?signedOut=true$/);
  await context.close();
});

test("an Invitation's role is chosen, can be changed, and is what the invitee gets", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Invite Role");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Invite someone" });
  await dialog.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
  await expect(dialog.getByRole("radio", { name: "Organization member" })).toBeChecked();
  await dialog.getByRole("radio", { name: "Organization admin" }).check();
  expect(await axeViolations(page, { include: '[role="dialog"]' })).toEqual([]);
  await dialog.getByRole("button", { name: "Send Invitation" }).click();

  const row = page.getByRole("row", { name: /dana@fabrikam\.example/ });
  await expect(cellUnder(row, "Role")).toHaveText("Organization admin");
  // Its menu makes it an Organization member's, and back.
  const change = async (item: string, now: string) => {
    await row.getByRole("button", { name: "More actions for dana@fabrikam.example" }).click();
    await page.getByRole("menuitem", { name: item }).click();
    await expect(
      page.getByText(`The Invitation to dana@fabrikam.example now makes them an ${now}.`),
    ).toBeVisible();
  };
  await change("Make Organization member", "Organization member");
  await expect(cellUnder(row, "Role")).toHaveText("Member");
  await change("Make Organization admin", "Organization admin");
  await expect(cellUnder(row, "Role")).toHaveText("Organization admin");

  // On a tablet the table scrolls sideways, and the row's actions stay in view.
  const wide = page.viewportSize() ?? { width: 1280, height: 720 };
  const more = row.getByRole("button", { name: /^More actions for / });
  await page.setViewportSize({ width: 768, height: 1024 });
  await expect(page.getByRole("columnheader", { name: "Role" })).toBeVisible();
  await expect(more).toBeInViewport({ ratio: 1 });

  // On a phone the role is under the address, and nothing scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(page.getByRole("columnheader", { name: "Role" })).toHaveCount(0);
  await expect(row.getByText("Organization admin", { exact: true })).toBeVisible();
  await expect(more).toBeInViewport({ ratio: 1 });
  await page.setViewportSize(wide);

  // Dana sees the role before she accepts, and gets it.
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await openAccountPage(dana);
  await expect(dana.getByRole("row", { name: new RegExp(org.name) })).toContainText(
    "Organization admin",
  );
  await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(orgTab(dana, "Members")).toBeVisible();
  await danaContext.close();

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", {
      name: /Changed the Invitation to dana@fabrikam\.example.* from Member to Organization admin/,
    }),
  ).toBeVisible();
});

test("the Organization switcher moves between Organizations", async ({ page }) => {
  const first = unique("E2E Switch A");
  const second = unique("E2E Switch B");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, first);
  await createOrganization(page, second);

  const switcher = page.getByRole("button", { name: /\. Switch Organization$/ });
  const organizations = page.getByRole("menu", { name: "Organizations" });
  await expect(switcher).toHaveAccessibleName(
    `${second.name}, Organization admin. Switch Organization`,
  );
  await switcher.click();
  await organizations.getByRole("menuitem", { name: first.name }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${first.slug}$`));
  await expect(page.getByRole("heading", { name: first.name })).toBeVisible();
  await expect(switcher).toHaveAccessibleName(
    `${first.name}, Organization admin. Switch Organization`,
  );

  await orgTab(page, "Members").click();
  await switcher.click();
  await organizations.getByRole("menuitem", { name: second.name }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${second.slug}$`));
  await expect(page.getByRole("heading", { name: second.name })).toBeVisible();
});

test("Make default, in the Organization switcher and on the Account page, sets where sign-in lands", async ({
  page,
}) => {
  const first = unique("E2E Landing A");
  const second = unique("E2E Landing B");
  await signIn(page, /Avery Operator/);
  // Other tests sign in as Avery too, so her Default Organization goes back
  // to what it was, however this one ends.
  const before = (
    (await (await page.request.get("/api/v1/me")).json()) as {
      defaultOrganizationSlug: string | null;
    }
  ).defaultOrganizationSlug;
  try {
    await createOrganization(page, first);
    await createOrganization(page, second);

    // In the switcher, while the open Organization isn't the default.
    const switcher = page.getByRole("button", { name: /\. Switch Organization$/ });
    const organizations = page.getByRole("menu", { name: "Organizations" });
    await switcher.click();
    await organizations.getByRole("menuitem", { name: `Make ${second.name} your default` }).click();
    await expect(page.getByText(`${second.name} is now your Default Organization.`)).toBeVisible();
    await switcher.click();
    await expect(
      organizations.getByRole("menuitem", { name: `${second.name} Default` }),
    ).toBeVisible();
    await expect(organizations.getByRole("menuitem", { name: /your default$/ })).toHaveCount(0);
    await page.keyboard.press("Escape");
    await page.goto("/");
    await expect(page).toHaveURL(new RegExp(`/o/${second.slug}$`));

    // On the Account page's Your Organizations table.
    await page.goto("/account");
    const table = page.getByRole("table", { name: "Your Organizations" });
    const row = (org: { name: string }) =>
      table.getByRole("row", { name: new RegExp(`^${org.name}`) });
    await expect(row(second)).toContainText("Where you land after signing in");
    await expect(row(second).getByRole("button")).toHaveCount(0);
    await row(first)
      .getByRole("button", { name: `Make default: ${first.name}` })
      .click();
    await expect(page.getByText(`${first.name} is now your Default Organization.`)).toBeVisible();
    await expect(row(first)).toContainText("Where you land after signing in");
    // Its button has gone, so focus is on its name.
    await expect(row(first).getByRole("link", { name: first.name, exact: true })).toBeFocused();
    await expect(
      row(second).getByRole("button", { name: `Make default: ${second.name}` }),
    ).toBeVisible();
    await page.goto("/");
    await expect(page).toHaveURL(new RegExp(`/o/${first.slug}$`));
  } finally {
    if (before !== null) {
      const restored = await page.request.put("/api/v1/me/default-organization", {
        headers: await csrf(page),
        data: { slug: before },
      });
      expect(restored.ok()).toBe(true);
    }
  }
});

test("an Organization admin changes and locks the Organization defaults", async ({ page }) => {
  const org = unique("E2E Defaults");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Defaults").click();

  const defaults = page.getByRole("form", { name: "Organization defaults" });
  const threshold = page.getByRole("textbox", { name: /^Rotation/ });
  const headsUp = page.getByRole("textbox", { name: "Heads-up email" });
  // There's no Save until something changes.
  const save = defaults.getByRole("button", { name: "Save" });
  const refused = defaults
    .getByRole("region", { name: "Unsaved changes" })
    .getByRole("alert")
    .filter({ hasText: /fixing before this can save/ });
  await expect(threshold).toHaveValue("30");
  await expect(save).toHaveCount(0);

  // The page checks the rules as you type.
  await threshold.fill("40");
  await expect(headsUp).toHaveAccessibleDescription(
    /must go out before the rotation: more than 40 days before expiry/,
  );
  // Save sends nothing, and goes to the setting.
  await save.click();
  await expect(refused).toBeVisible();
  await expect(headsUp).toBeFocused();

  await headsUp.fill("45");
  await page.getByRole("checkbox", { name: "Lock the rotation" }).check();
  // From its start: the list sync interval's name holds it. A changed
  // setting's name ends "not saved".
  const syncInterval = page.getByRole("textbox", {
    name: /^Sync interval \(seconds\)( not saved)?$/,
  });
  await expect(syncInterval).toHaveValue("60");
  await syncInterval.fill("20");
  await expect(syncInterval).toHaveAccessibleDescription(/from 30 to 3600/);
  await save.click();
  await expect(refused).toBeVisible();
  await expect(syncInterval).toBeFocused();
  await syncInterval.fill("120");
  // The list sync interval has bounds of its own, which the sync interval
  // doesn't set.
  const listSyncInterval = page.getByRole("textbox", { name: "List sync interval (seconds)" });
  await expect(listSyncInterval).toHaveValue("300");
  await listSyncInterval.fill("120");
  await expect(listSyncInterval).toHaveAccessibleDescription(/from 300 to 3600/);
  await save.click();
  await expect(refused).toBeVisible();
  await expect(listSyncInterval).toBeFocused();
  await listSyncInterval.fill("900");
  await save.click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 5 changes.");

  await page.reload();
  await expect(threshold).toHaveValue("40");
  await expect(page.getByRole("checkbox", { name: "Lock the rotation" })).toBeChecked();
  await expect(syncInterval).toHaveValue("120");
  await expect(listSyncInterval).toHaveValue("900");

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", {
      name: /Changed the Organization defaults: rotation threshold, heads-up offset, sync interval, list sync interval/,
    }),
  ).toContainText("Avery Operator");
});
