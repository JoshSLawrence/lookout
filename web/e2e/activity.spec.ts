import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, inviteDana, orgTab, pickMember, signIn, unique } from "./helpers";
import { expectStacked } from "./stacked";

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant, so each run registers an Entra tenant of
// its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/** The axe violations inside selector, in the light and dark themes. */
function axeViolations(page: Page, selector: string) {
  return axeInEachTheme(page, { include: selector });
}

test("a Team member reads the Team's Activity and its app registration's, until it's released", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Activity");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();

  // Avery creates a Team, with Dana as a Team member.
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  const teamURL = page.url();
  // Avery finds Dana by name: the picker searches members (ADR-0012).
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();

  // The worker syncs the Entra tenant; Avery claims HR Portal for the Team.
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  const appURL = page.url();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(page.getByRole("link", { name: team, exact: true })).toBeVisible();

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);

  // Dana, a plain member and a Team member, reads the Team's Activity.
  await dana.goto(teamURL);
  await dana.getByRole("tab", { name: "Activity" }).click();
  const teamActivity = dana.getByRole("table", { name: `Activity of ${team}` });
  const added = teamActivity.getByRole("row", {
    name: new RegExp(`Added Dana Invitee to ${team}`),
  });
  await expect(added).toBeVisible();
  // A member's page is Organization admins', and the Team is this page's
  // own, so neither is a link.
  await expect(added.getByRole("link")).toHaveCount(0);
  const claimed = new RegExp(`Claimed Contoso HR Portal for ${team}`);
  await expect(teamActivity.getByRole("row").filter({ hasText: claimed })).toBeVisible();
  // Any member may open an app registration.
  const appLink = teamActivity
    .getByRole("row")
    .filter({ hasText: claimed })
    .getByRole("link", { name: "Contoso HR Portal, app registration" });
  await expect(appLink).toHaveAttribute("href", new URL(appURL).pathname);
  await expect(
    teamActivity.getByRole("row").filter({ hasText: claimed }).getByRole("link"),
  ).toHaveCount(1);
  const filters = dana.getByRole("search", { name: `Filter the Activity of ${team}` });
  await filters.getByRole("combobox", { name: "Action" }).selectOption("group:claims");
  await expect(teamActivity.getByRole("row").filter({ hasText: claimed })).toBeVisible();
  await expect(teamActivity.getByRole("row", { name: /Added Dana Invitee/ })).toHaveCount(0);
  expect(await axeViolations(dana, '[role="tabpanel"]:not([hidden])')).toEqual([]);

  // On a phone, the Activity stacks, as the audit log does.
  await dana.setViewportSize({ width: 390, height: 844 });
  await expectStacked(
    dana,
    teamActivity,
    teamActivity.getByRole("row").filter({ hasText: claimed }),
    `Activity of ${team}`,
  );
  expect(await axeViolations(dana, '[role="tabpanel"]:not([hidden])')).toEqual([]);
  await dana.setViewportSize({ width: 1280, height: 720 });

  // And the app registration's, on its page's last tab, which its link in
  // the Team's Activity opens.
  await appLink.click();
  await expect(dana).toHaveURL(appURL);
  const activityTab = dana.getByRole("tab", { name: "Activity" });
  await expect(activityTab).toHaveAttribute("aria-selected", "false");
  await activityTab.click();
  const appActivity = dana.getByRole("tabpanel", { name: "Activity" });
  await expect(appActivity.getByRole("row").filter({ hasText: claimed })).toBeVisible();
  await expect(dana).toHaveURL(`${appURL}?tab=activity`);
  // Here the app registration is the page's own, and the Team is a link.
  const claimedHere = appActivity.getByRole("row").filter({ hasText: claimed });
  await expect(claimedHere.getByRole("link")).toHaveCount(1);
  await expect(claimedHere.getByRole("link", { name: `${team}, Team` })).toHaveAttribute(
    "href",
    new URL(teamURL).pathname,
  );
  // The Team is found by name, under More filters.
  await appActivity.getByRole("button", { name: "More filters" }).click();
  await appActivity.getByRole("combobox", { name: "Team" }).fill(team);
  // The list opens in a popover, outside the tab panel.
  await dana.getByRole("option", { name: team }).click();
  await expect(
    appActivity.getByRole("listitem").filter({ hasText: `Team: ${team}` }),
  ).toBeVisible();
  await expect(appActivity.getByRole("row").filter({ hasText: claimed })).toBeVisible();
  expect(await axeViolations(dana, '[role="tabpanel"]:not([hidden])')).toEqual([]);

  // Releasing it takes Dana's access to its Activity with it, though the
  // Team's Activity still has the claim.
  await page.reload();
  await page.getByRole("button", { name: "Release Contoso HR Portal" }).click();
  await page
    .getByRole("dialog", { name: "Release the app registration Contoso HR Portal" })
    .getByRole("button", { name: "Release" })
    .click();
  await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
    `Released Contoso HR Portal from the ${team} Team.`,
  );
  await dana.reload();
  await expect(dana.getByRole("heading", { name: "Contoso HR Portal" })).toBeVisible();
  await expect(activityTab).toHaveCount(0);
  await dana.goto(teamURL);
  await dana.getByRole("tab", { name: "Activity" }).click();
  await expect(teamActivity.getByRole("row").filter({ hasText: claimed })).toBeVisible();
  await expect(teamActivity.getByRole("row", { name: /Released Contoso HR Portal/ })).toBeVisible();
  await danaContext.close();

  // Avery, an Organization admin, may open a member's page, and opens
  // Dana's from the audit log.
  await orgTab(page, "Audit log").click();
  const addedHere = page
    .getByRole("row")
    .filter({ hasText: new RegExp(`Added Dana Invitee to ${team}`) });
  await expect(addedHere.getByRole("link", { name: `${team}, Team` })).toHaveAttribute(
    "href",
    new URL(teamURL).pathname,
  );
  await addedHere.getByRole("link", { name: "Dana Invitee, member" }).click();
  await expect(page).toHaveURL(/\/members\/[0-9a-f-]{36}$/);
  await expect(page.getByRole("heading", { name: "Dana Invitee", level: 1 })).toBeVisible();
});

test("a link opens a Team's Activity filtered, as a Team digest's count does", async ({ page }) => {
  const org = unique("E2E Activity Link");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  const teamURL = new URL(page.url());
  teamURL.search = "";

  // Avery makes the Team digest daily at 06:30, then at 07:45: two
  // audited changes of the same action.
  await page.getByRole("tab", { name: "Notifications" }).click();
  // The tab's one settings form, which has the Team digest's settings.
  const tab = page.getByRole("form", { name: `Team notifications of ${team}` });
  const digest = tab.getByRole("region", { name: "Team digest" });
  const setDigest = async (time: string, saved: string) => {
    await digest.getByRole("combobox", { name: /^How often/ }).selectOption("daily");
    await digest.getByLabel(/^Time of day/).fill(time);
    await tab
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(tab.locator(':scope > p[role="status"]')).toHaveText(saved);
  };
  await setDigest("06:30", "Saved 2 changes.");
  // When the first was recorded, by the server's clock.
  const teamId = teamURL.pathname.split("/").at(-1) ?? "";
  const res = await page.request.get(
    `/api/v1/orgs/${org.slug}/teams/${teamId}/activity?action=team.digest_changed`,
  );
  expect(res.ok()).toBe(true);
  const first = ((await res.json()) as { entries: { at: string }[] }).entries[0]?.at ?? "";
  expect(first).not.toBe("");
  await setDigest("07:45", "Saved 1 change.");

  // A link to the Activity, filtered to that action and a period that
  // starts just after the first change, as a digest's count links: the
  // second change only, by period, and not the Team's creation, by action.
  const link = new URL(teamURL);
  link.search = new URLSearchParams({
    tab: "activity",
    action: "team.digest_changed",
    since: new Date(Date.parse(first) + 1).toISOString(),
    until: new Date(Date.now() + 60 * 60 * 1000).toISOString(),
  }).toString();
  await page.goto(link.toString());
  const table = page.getByRole("table", { name: `Activity of ${team}` });
  const second = table
    .getByRole("row")
    .filter({ hasText: /Set the Team digest .* daily at 07:45/ });
  const earlier = table
    .getByRole("row")
    .filter({ hasText: /Set the Team digest .* daily at 06:30/ });
  await expect(second).toBeVisible();
  await expect(earlier).toHaveCount(0);
  await expect(table.getByRole("row", { name: /Created the Team/ })).toHaveCount(0);
  const filters = page.getByRole("search", { name: `Filter the Activity of ${team}` });
  await expect(filters.getByRole("list", { name: "Filters" })).toContainText("Since");

  // A reload keeps the filters; clearing them shows everything.
  await page.reload();
  await expect(second).toBeVisible();
  await expect(earlier).toHaveCount(0);
  await filters.getByRole("button", { name: "Clear filters" }).click();
  await expect(page).toHaveURL(/\?tab=activity$/);
  await expect(earlier).toBeVisible();
  await expect(table.getByRole("row", { name: /Created the Team/ })).toBeVisible();
});
