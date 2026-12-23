import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme, axeViolations } from "./axe";
import {
  createOrganization,
  csrf,
  inviteDana,
  orgTab,
  pickMember,
  signIn,
  unique,
} from "./helpers";

/**
 * The Team role of the Team member whose row matches who: its own column,
 * or the line under the name when the table is under 640px wide.
 */
function teamRole(page: Page, who: RegExp) {
  return page.getByRole("row", { name: who }).getByText(/^Team (owner|member)$/);
}

test("create a Team, add a member, then transfer Team ownership to them", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Teams");
  const team = `Payments ${org.slug.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);

  // Avery creates a Team and becomes its Team owner.
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  await expect(teamRole(page, /Avery Operator/)).toHaveText("Team owner");

  // She finds Dana by name and adds her as a Team member.
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team member");

  // The members table doesn't scroll sideways: each row's role and actions
  // are in view. Avery's own row has her role change, beside her name or in its ⋯ when
  // the table is narrower, but no way to leave: that's in the header.
  const table = page.getByRole("table", { name: `Members of ${team}` });
  for (const width of [1280, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    await expect(
      page.getByRole("button", { name: "More actions for Dana Invitee" }),
    ).toBeInViewport({ ratio: 1 });
    await expect(
      page
        .getByRole("button", { name: "Make Team member: Avery Operator" })
        .or(page.getByRole("button", { name: "More actions for Avery Operator" })),
    ).toBeInViewport({ ratio: 1 });
    expect(
      await table.evaluate(
        (t) => (t.parentElement?.scrollWidth ?? 0) - (t.parentElement?.clientWidth ?? 0),
      ),
    ).toBeLessThanOrEqual(0);
  }
  await expect(table.getByText(/Leave/)).toHaveCount(0);
  // The page has no rail (direction.md §3, Detail page layout): the tabs
  // come directly after the header, 20px under it, at every width, and have
  // the page's width.
  await expect(page.getByRole("complementary")).toHaveCount(0);
  const header = page.getByRole("main").locator("header").first();
  const tabs = page.getByRole("tablist", { name: "Team" });
  for (const width of [1280, 1024, 390]) {
    const at = `at ${String(width)}px`;
    await page.setViewportSize({ width, height: 900 });
    const [h, t, main] = await Promise.all(
      [header, tabs, page.getByRole("main")].map(async (l) => l.boundingBox()),
    );
    if (!h || !t || !main) throw new Error(`The header or the tabs aren't showing ${at}`);
    expect(Math.round(t.y - h.y - h.height), `the tabs under the header ${at}`).toBe(20);
    const padding = await page.getByRole("main").evaluate((m) => {
      const style = getComputedStyle(m);
      return parseFloat(style.paddingLeft) + parseFloat(style.paddingRight);
    });
    expect(Math.round(t.width), `the tabs as wide as the page ${at}`).toBe(
      Math.round(main.width - padding),
    );
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
  }
  await page.setViewportSize({ width: 1280, height: 720 });

  // Once something needs someone, the header says so under the description:
  // two counts on one line at 1280px, and one a line, above the actions, on
  // a phone (direction.md §3, Detail page layout).
  const summaries = "**/app-registration-summary?*";
  await page.route(summaries, async (route) => {
    const response = await route.fetch();
    const json = (await response.json()) as { clientSecrets: object };
    Object.assign(json.clientSecrets, {
      total: 73,
      active: 25,
      expiredUnmanaged: 1,
      expiringUnmanaged: 4,
    });
    await route.fulfill({ response, json });
  });
  await page.reload();
  const expired = header.getByRole("link", { name: /^1 expired unmanaged client secret, / });
  const expiring = header.getByRole("link", { name: /^4 unmanaged client secrets expiring / });
  const add = header.getByRole("button", { name: "Add a member" });
  await expect(expired).toBeVisible();
  const top = async (l: Locator) => Math.round((await l.boundingBox())?.y ?? NaN);
  expect(await top(expiring), "both counts on one line at 1280px").toBe(await top(expired));
  await page.setViewportSize({ width: 390, height: 900 });
  expect(await top(expiring), "one count a line at 390px").toBeGreaterThan(await top(expired));
  expect(await top(add), "the actions under the counts at 390px").toBeGreaterThan(
    await top(expiring),
  );
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await pageAxeViolations(page)).toEqual([]);
  await page.unroute(summaries);
  await page.setViewportSize({ width: 1280, height: 720 });
  await page.reload();

  // On her own member page, she previews handing her Teams to Dana.
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Avery Operator" })).toBeVisible();
  await pickMember(page, "New Team owner", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Preview" }).click();
  await expect(
    page.getByRole("cell", {
      name: "Dana Invitee becomes Team owner; Avery Operator becomes Team member",
    }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Transfer ownership" }).click();
  await expect(page.getByRole("status")).toContainText(
    "Transferred Team ownership of 1 Team to Dana Invitee.",
  );

  // The Team now has Dana as its Team owner.
  await page.getByRole("link", { name: team }).click();
  await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team owner");
  await expect(teamRole(page, /Avery Operator/)).toHaveText("Team member");

  // A second transfer has nothing left to do.
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator", exact: true }).click();
  await pickMember(page, "New Team owner", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Preview" }).click();
  await expect(page.getByText("isn’t a Team owner of any Team")).toBeVisible();

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Transferred Team ownership of/ }).first(),
  ).toContainText(`Transferred Team ownership of ${team} from Avery Operator to Dana Invitee`);
});

/** The axe violations on the page, leaving out the sidebar, which has tests of its own. */
function pageAxeViolations(page: Page) {
  return axeViolations(page, { exclude: 'nav[aria-label="Main"]' });
}

test("search the Teams, and switch between Your Teams and All Teams", async ({ page, browser }) => {
  test.setTimeout(90_000);
  const org = unique("E2E Find Teams");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);

  // Dana creates a Team that Avery isn't on.
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}/teams`);
  await dana.getByRole("button", { name: "Create a Team" }).click();
  await dana.getByRole("textbox", { name: "Team name" }).fill("Identity");
  await dana.getByRole("button", { name: "Create Team" }).click();
  await expect(dana.getByRole("heading", { name: "Identity" })).toBeVisible();
  await danaContext.close();

  // Avery is on no Team yet, so the list starts on All Teams.
  await orgTab(page, "Teams").click();
  const main = page.getByRole("main");
  const status = main.getByRole("status");
  const toggle = main.getByRole("group", { name: "Which Teams" });
  await expect(status).toHaveText("1 Team · All Teams");
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill("Payments");
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: "Payments" })).toBeVisible();

  // Now she's on one, it still starts on All Teams (#349), from the
  // sidebar and from the Team page's crumb.
  await orgTab(page, "Teams").click();
  await expect(status).toHaveText("2 Teams · All Teams");
  await expect(page).not.toHaveURL(/[?&]mine=/);
  await expect(toggle.getByRole("button", { name: /^All Teams/ })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(toggle.getByRole("button", { name: /^Your Teams/ })).toContainText("1");
  await main.getByRole("link", { name: "Payments" }).click();
  await expect(page.getByRole("heading", { name: "Payments" })).toBeVisible();
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Teams", exact: true })
    .click();
  await expect(status).toHaveText("2 Teams · All Teams");

  // Your Teams is one press away, and stays in the URL through a reload.
  await toggle.getByRole("button", { name: /^Your Teams/ }).click();
  await expect(status).toHaveText("1 Team · Your Teams");
  await expect(page).toHaveURL(/[?&]mine=true/);
  await expect(main.getByRole("link", { name: "Identity" })).toBeHidden();
  await page.reload();
  await expect(status).toHaveText("1 Team · Your Teams");

  await toggle.getByRole("button", { name: /^All Teams/ }).click();
  await expect(status).toHaveText("2 Teams · All Teams");
  const search = page.getByRole("searchbox", { name: "Search Teams" });
  await search.fill("IDEN");
  await expect(status).toHaveText("1 of 2 Teams · All Teams · “IDEN”");
  await expect(main.getByRole("link", { name: "Identity" })).toBeVisible();
  await expect(main.getByRole("link", { name: "Payments" })).toBeHidden();
  await expect(page).toHaveURL(/[?&]q=IDEN/);

  // A reload keeps the search and the toggle.
  await page.reload();
  await expect(status).toHaveText("1 of 2 Teams · All Teams · “IDEN”");
  await expect(search).toHaveValue("IDEN");
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    expect(await pageAxeViolations(page)).toEqual([]);
  }

  // Nothing matches; Clear search clears the search and stays on All Teams.
  await search.fill("nothing-like-this");
  await expect(main.getByText("No Team matches “nothing-like-this”")).toBeVisible();
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    expect(await pageAxeViolations(page)).toEqual([]);
  }
  // The message's, not the ✕ in the box, which has the same name.
  await main.locator("button", { hasText: "Clear search" }).click();
  await expect(status).toHaveText("2 Teams · All Teams");
  await expect(search).toHaveValue("");
});

test("request to join a Team from the Teams page, and join once a Team owner approves", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Join Teams");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);

  // Avery creates a Team, and is its only Team owner.
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill("Payments");
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: "Payments" })).toBeVisible();

  // Dana, on no Team, asks to join it from the Teams page.
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}/teams`);
  const row = dana.getByRole("main").getByRole("row", { name: /Payments/ });
  await row.getByRole("button", { name: "Request to join the Payments Team", exact: true }).click();
  const dialog = dana.getByRole("dialog", { name: "Request to join the Payments Team" });
  await dialog
    .getByRole("textbox", { name: "Message (optional)" })
    .fill("I'm on call for the payments services.");
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await pageAxeViolations(dana)).toEqual([]);
  }
  await dialog.getByRole("button", { name: "Send request" }).click();
  await expect(dialog).toBeHidden();
  await expect(dana.getByRole("region", { name: "Notifications" })).toContainText(
    "Asked to join the Payments Team.",
  );
  await expect(row.getByText("Request pending")).toBeVisible();
  await expect(
    row.getByRole("button", { name: "Cancel request to join the Payments Team" }),
  ).toBeFocused();
  await expect(
    row.getByRole("button", { name: "Request to join the Payments Team", exact: true }),
  ).toBeHidden();
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await pageAxeViolations(dana)).toEqual([]);
  }

  // Her Team page says so too, with nothing more to ask.
  await row.getByRole("link", { name: "Payments" }).click();
  await expect(dana.getByRole("heading", { name: "Payments" })).toBeVisible();
  await expect(dana.getByRole("main").getByText("Request pending")).toBeVisible();
  await expect(
    dana.getByRole("button", { name: "Cancel request to join the Payments Team" }),
  ).toBeVisible();
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await pageAxeViolations(dana)).toEqual([]);
  }

  // Avery, Payments' Team owner, approves it through the API.
  const me = (await (await page.request.get("/api/v1/me")).json()) as { csrfToken: string };
  const listed = await page.request.get(
    `/api/v1/orgs/${org.slug}/membership-requests?status=pending`,
  );
  const { membershipRequests } = (await listed.json()) as {
    membershipRequests: {
      id: string;
      team: { name: string };
      requestedBy: { displayName: string } | null;
      message: string | null;
    }[];
  };
  expect(
    membershipRequests.map((r) => [r.team.name, r.requestedBy?.displayName, r.message]),
  ).toEqual([["Payments", "Dana Invitee", "I'm on call for the payments services."]]);
  const approved = await page.request.post(
    `/api/v1/orgs/${org.slug}/membership-requests/${membershipRequests[0]?.id ?? ""}/approve`,
    { headers: { "X-Lookout-CSRF": me.csrfToken }, data: { reason: "Welcome aboard." } },
  );
  expect(approved.status()).toBe(200);

  // Dana is now a Team member, and sees who else is on it.
  await dana.reload();
  await expect(teamRole(dana, /Dana Invitee/)).toHaveText("Team member");
  await expect(teamRole(dana, /Avery Operator/)).toHaveText("Team owner");
  await expect(dana.getByRole("main").getByText("Request pending")).toBeHidden();
  await expect(dana.getByRole("button", { name: /^Request to join/ })).toBeHidden();

  // The Teams list shows her role, and no action.
  await dana.goto(`/o/${org.slug}/teams`);
  await expect(row.getByText("Team member")).toBeVisible();
  await expect(row.getByRole("button")).toHaveCount(0);
  await danaContext.close();

  // Avery sees her among the Team's members.
  await page.reload();
  await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team member");
});

test("removing a member and deleting a Team are each the last action in the page header, and confirmed in a dialog", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Remove");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();

  // Dana is the Team's only Team owner.
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("combobox", { name: "Team role" }).selectOption("owner");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team owner");
  await page.getByRole("button", { name: "Make Team member: Avery Operator" }).click();
  // It asks first.
  const demote = page.getByRole("dialog", { name: `Make yourself a Team member of ${team}?` });
  // As an Organization admin, Avery still manages the Team, so the verb is primary.
  await expect(demote).toContainText("As an Organization admin, you can still manage it.");
  await expect(demote.getByRole("button", { name: "Make yourself a Team member" })).toHaveClass(
    /\bbg-accent\b/,
  );
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await demote.getByRole("button", { name: "Make yourself a Team member" }).click();
  await expect(teamRole(page, /Avery Operator/)).toHaveText("Team member");
  // Her row's button stays, now to undo it, and has focus back.
  await expect(page.getByRole("button", { name: "Make Team owner: Avery Operator" })).toBeFocused();

  await test.step("remove Dana, naming who takes over", async () => {
    await orgTab(page, "Members").click();
    await page.getByRole("link", { name: "Dana Invitee" }).click();
    const actions = page.locator("main > header").getByRole("button");
    await expect(actions.last()).toHaveText("Remove from Organization…");
    await actions.last().focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "Remove Dana Invitee?" });
    const verb = dialog.getByRole("button", { name: "Remove Dana Invitee" });
    await expect(dialog.getByRole("combobox", { name: `Team owner of ${team}` })).toBeFocused();
    await expect(verb).toBeDisabled();
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    // The combobox takes the first Escape if its list is open.
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(actions.last()).toBeFocused();
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await page.keyboard.press("Enter");
    await pickMember(dialog, `Team owner of ${team}`, "avery", "Avery Operator");
    await verb.click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/members$`));
    await expect(page.getByRole("row", { name: /Dana Invitee/ })).toHaveCount(0);
  });

  await test.step("delete the Team", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await expect(page.getByText("Team owner: Avery Operator · created")).toBeVisible();
    // A long Team owner's name wraps, rather than widening a phone's page.
    await page.setViewportSize({ width: 390, height: 844 });
    const teamPath = new URL(page.url()).pathname;
    await page.route(`**/api/v1${teamPath.replace(/^\/o\//, "/orgs/")}`, async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as { owners: { displayName: string }[] };
      for (const o of body.owners) o.displayName = "Avery".repeat(20);
      await route.fulfill({ response, json: body });
    });
    await page.reload();
    await expect(page.getByText(`Team owner: ${"Avery".repeat(20)} · created`)).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    await page.unrouteAll({ behavior: "wait" });
    await page.reload();
    // On every tab, and within a phone's width.
    await page.getByRole("tab", { name: "Activity" }).click();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    const remove = page.locator("main > header").getByRole("button").last();
    await expect(remove).toHaveText("Delete Team…");
    expect(await axeInEachTheme(page, { include: "main > header" })).toEqual([]);
    await remove.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: `Delete the ${team} Team?` });
    await expect(dialog.getByRole("textbox", { name: "Team name" })).toBeFocused();
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await page.keyboard.press("Escape");
    await expect(remove).toBeFocused();

    await page.keyboard.press("Enter");
    await page.keyboard.type(team);
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/teams$`));
    await expect(page.getByRole("link", { name: team })).toHaveCount(0);
  });
});

test("Leave Team… is in the header: a member leaves, an owner among several leaves, and the only owner names who takes over (#391)", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Leave");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const api = `/api/v1/orgs/${org.slug}`;
  const created = await page.request.post(`${api}/teams`, {
    headers: await csrf(page),
    data: { name: team },
  });
  expect(created.status()).toBe(201);
  const { id } = (await created.json()) as { id: string };
  const path = `/o/${org.slug}/teams/${id}`;
  const found = await page.request.get(`${api}/member-search?q=dana`);
  const danaId = ((await found.json()) as { accounts: { id: string }[] }).accounts[0]?.id ?? "";
  const addDana = async (role: "member" | "owner") => {
    const res = await page.request.post(`${api}/teams/${id}/members`, {
      headers: await csrf(page),
      data: { accountId: danaId, role },
    });
    expect(res.status()).toBe(201);
  };
  await addDana("member");

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  const header = dana.locator("main > header");

  await test.step("a Team member: Leave Team… is the header's last action, and Stay on the Team changes nothing", async () => {
    await dana.goto(path);
    await expect(teamRole(dana, /Dana Invitee/)).toHaveText("Team member");
    await expect(header.locator("button, a[href]")).toHaveText(["Subscribe", "Leave Team…"]);
    // Her own row has no way to leave.
    await expect(dana.getByRole("row", { name: /Dana Invitee/ }).getByRole("button")).toHaveCount(
      0,
    );
    await header.getByRole("button", { name: "Leave Team…" }).click();
    const dialog = dana.getByRole("dialog", { name: `Leave the Team ${team}` });
    await expect(dialog).toContainText(
      `You’ll stop getting the ${team} Team’s email, and can’t manage its app registrations. To come back, send a Membership request.`,
    );
    expect(await axeInEachTheme(dana, { include: '[role="dialog"]' })).toEqual([]);
    await dialog.getByRole("button", { name: "Stay on the Team" }).click();
    await expect(dialog).toBeHidden();
    await expect(header.getByRole("button", { name: "Leave Team…" })).toBeFocused();
    await dana.reload();
    await expect(teamRole(dana, /Dana Invitee/)).toHaveText("Team member");
  });

  await test.step("a Team member leaves, and the page becomes a non-member's", async () => {
    await header.getByRole("button", { name: "Leave Team…" }).click();
    const dialog = dana.getByRole("dialog", { name: `Leave the Team ${team}` });
    await dialog.getByRole("button", { name: "Leave Team" }).click();
    await expect(dialog).toBeHidden();
    await expect(dana.getByRole("region", { name: "Notifications" })).toContainText(
      `You left the ${team} Team.`,
    );
    await expect(dana.getByRole("heading", { level: 1, name: team })).toBeFocused();
    await expect(header.getByRole("button", { name: "Leave Team…" })).toHaveCount(0);
    await expect(header.getByRole("button", { name: "Request to join" })).toBeVisible();
    await expect(dana.getByRole("table", { name: `Team owners of ${team}` })).toBeVisible();
  });

  await test.step("a Team owner among several leaves, told how many remain", async () => {
    await addDana("owner");
    await dana.reload();
    await expect(teamRole(dana, /Dana Invitee/)).toHaveText("Team owner");
    // After the primary, before the divider and Subscribe.
    await expect(header.locator("button, a[href]")).toHaveText([
      "Add a member",
      "Leave Team…",
      "Subscribe",
      "Delete Team…",
    ]);
    await header.getByRole("button", { name: "Leave Team…" }).click();
    const dialog = dana.getByRole("dialog", { name: `Leave the Team ${team}` });
    await expect(dialog).toContainText("1 Team owner remains.");
    await dialog.getByRole("button", { name: "Leave Team" }).click();
    await expect(dialog).toBeHidden();
    await expect(dana.getByRole("heading", { level: 1, name: team })).toBeFocused();
    await expect(header.getByRole("button", { name: "Leave Team…" })).toHaveCount(0);
    await danaContext.close();
  });

  await test.step("the only Team owner names who takes over, and keeps the Team as an Organization admin", async () => {
    await addDana("member");
    await page.goto(path);
    const own = page.locator("main > header");
    await own.getByRole("button", { name: "Leave Team…" }).click();
    const dialog = page.getByRole("dialog", { name: `Leave the Team ${team}` });
    await expect(dialog).toContainText("Or delete the Team instead, with Delete Team….");
    const verb = dialog.getByRole("button", { name: "Leave Team" });
    await expect(verb).toBeDisabled();
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await pickMember(dialog, "Replacement Team owner", "dana", "Dana Invitee");
    await verb.click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
      "Dana Invitee is a Team owner now.",
    );
    await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team owner");
    await expect(page.getByRole("row", { name: /Avery Operator/ })).toHaveCount(0);
    // As an Organization admin she still manages it, with no Leave Team….
    await expect(own.locator("button, a[href]")).toHaveText([
      "Add a member",
      "Subscribe",
      "Delete Team…",
    ]);
  });
});
