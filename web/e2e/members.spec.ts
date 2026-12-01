import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, inviteDana, orgTab, pickMember, signIn, unique } from "./helpers";

/** The axe violations inside selector, in the light and dark themes. */
function axeViolations(page: Page, selector: string) {
  return axeInEachTheme(
    page,
    { include: selector },
    // Experimental, so it runs only when named: a name made from an
    // element's content must contain its visible text.
    { include: selector, rules: ["label-content-name-mismatch"] },
  );
}

test("an Organization admin invites from the Invitations tab, and searches the members", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Members");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  // Invites Dana from the Members page's Invitations tab; she accepts.
  await inviteDana(page, browser, org);

  await orgTab(page, "Members").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/members$`));
  await expect(page.getByRole("tab", { name: "Members, 2", exact: true })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  const members = page.getByRole("table", { name: "Members" });
  const status = page.getByRole("tabpanel").getByRole("status");
  await expect(status).toHaveText("2 members");
  await expect(members.getByRole("row", { name: /Avery Operator/ })).toBeVisible();
  await expect(members.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();

  // The search narrows the rows as you type, and the server answers.
  const search = page.getByRole("searchbox", { name: "Search members" });
  await search.fill("fabrikam");
  await expect(status).toHaveText("1 of 2 members · “fabrikam”");
  await expect(members.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();
  await expect(members.getByRole("row", { name: /Avery Operator/ })).toHaveCount(0);
  await search.fill("nobody at all");
  await expect(page.getByText("No member matches “nobody at all”")).toBeVisible();
  // The message's, not the ✕ in the box, which has the same name.
  await page.getByRole("main").locator("button", { hasText: "Clear search" }).click();
  await expect(status).toHaveText("2 members");

  // The old Invitations page is now the Invitations tab, which has no
  // pending Invitations left.
  await page.goto(`/o/${org.slug}/invitations`);
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/members\\?tab=invitations$`));
  const invitations = page.getByRole("tab", { name: /^Invitations/ });
  await expect(invitations).toHaveAttribute("aria-selected", "true");
  await expect(invitations).toHaveAccessibleName("Invitations, 0 pending");
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Accepted");
});

test("a Team owner who isn't an Organization admin never sees or asks for the Members page, and picks members by searching", async ({
  page,
  browser,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Members Private");
  const team = `Ledger ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Avery Operator" })).toBeVisible();
  const averyPath = new URL(page.url()).pathname;
  await inviteDana(page, browser, org);

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  // Every request Dana's browser makes for the member directory or the
  // Invitations, which only Organization admins may have.
  const asked: string[] = [];
  dana.on("request", (request) => {
    const { pathname } = new URL(request.url());
    // Not membership-requests, which every member's sidebar counts.
    const [collection] = pathname.slice(`/api/v1/orgs/${org.slug}/`.length).split("/");
    if (
      pathname.startsWith(`/api/v1/orgs/${org.slug}/`) &&
      (collection === "members" || collection === "invitations")
    ) {
      asked.push(pathname);
    }
  });
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}`);
  await expect(dana.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
  await expect(orgTab(dana, "Members")).toHaveCount(0);
  await expect(orgTab(dana, "Invitations")).toHaveCount(0);

  for (const [path, title] of [
    [`/o/${org.slug}/members`, "Members"],
    [`/o/${org.slug}/invitations`, "Members"],
    [averyPath, "Member"],
  ] as const) {
    await test.step(path, async () => {
      await dana.goto(path);
      await expect(dana.getByRole("heading", { level: 1, name: title })).toBeVisible();
      await expect(
        dana.getByText(
          "Only Organization admins can see the Organization’s members and Invitations.",
        ),
      ).toBeVisible();
      await expect(dana.getByRole("tab")).toHaveCount(0);
    });
  }

  // So do Defaults and the audit log, which would have asked for the members.
  for (const [path, title, explanation] of [
    ["defaults", "Organization defaults", "Ask an Organization admin to change one."],
    ["audit", "Audit log", "audit log. Ask an Organization admin what changed."],
  ] as const) {
    await test.step(path, async () => {
      await dana.goto(`/o/${org.slug}/${path}`);
      await expect(dana.getByRole("heading", { level: 1, name: title })).toBeVisible();
      await expect(dana.getByText(/^Only Organization admins/)).toContainText(explanation);
      await expect(dana.getByRole("main").getByRole("button")).toHaveCount(0);
      expect(await axeInEachTheme(dana, {})).toEqual([]);
    });
  }

  // Dana creates a Team, so she's its Team owner, and adds Avery by
  // searching for her.
  await orgTab(dana, "Teams").click();
  await dana.getByRole("button", { name: "Create a Team" }).click();
  await dana.getByRole("textbox", { name: "Team name" }).fill(team);
  await dana.getByRole("button", { name: "Create Team" }).click();
  await expect(dana.getByRole("heading", { name: team })).toBeVisible();
  await dana.getByRole("button", { name: "Add a member" }).click();
  const add = dana.getByRole("dialog", { name: `Add a member to the ${team} Team` });
  await pickMember(add, "Organization member", "avery", "Avery Operator");
  expect(await axeViolations(dana, '[role="dialog"]')).toEqual([]);
  await add.getByRole("button", { name: "Add to Team" }).click();
  await expect(dana.getByRole("row", { name: /Avery Operator/ })).toBeVisible();

  // As the last Team owner, she names Avery to take over before becoming a
  // Team member.
  await dana.getByRole("button", { name: "Make Team member: Dana Invitee", exact: true }).click();
  const demote = dana.getByRole("dialog", { name: `Make yourself a Team member of ${team}?` });
  await pickMember(demote, "Replacement Team owner", "avery", "Avery Operator");
  // She isn't an Organization admin, so she can't undo it: it's red.
  await expect(demote).toContainText("Another Team owner or an Organization admin can make you");
  const verb = demote.getByRole("button", { name: "Make yourself a Team member" });
  await expect(verb).toHaveClass(/\bbg-danger\b/);
  // The red verb and the replacement's combobox pass axe in both themes.
  expect(await axeViolations(dana, '[role="dialog"]')).toEqual([]);
  await verb.click();
  await expect(demote).toBeHidden();
  // She can't manage the Team now, so its role buttons have gone, and focus
  // starts again at the page's title.
  await expect(dana.getByRole("heading", { level: 1, name: team })).toBeFocused();
  await expect(dana.getByRole("button", { name: /^Make Team / })).toHaveCount(0);
  await expect(
    dana
      .getByRole("row", { name: /Avery Operator/ })
      .getByRole("cell")
      .nth(1),
  ).toHaveText("Team owner");
  await expect(
    dana
      .getByRole("row", { name: /Dana Invitee/ })
      .getByRole("cell")
      .nth(1),
  ).toHaveText("Team member");

  expect(asked).toEqual([]);
  await danaContext.close();
});

test("the Members page and member search have no accessibility violations", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Members A11y");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  // A pending Invitation too, so both tabs have rows with actions.
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page
    .getByRole("textbox", { name: "Email address" })
    .fill(`pending-${org.suffix}@contoso.example`);
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(
    page.getByRole("tab", { name: "Invitations, 1 pending", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: /^Resend the Invitation to pending-/ }),
  ).toBeVisible();
  expect(await axeViolations(page, "main")).toEqual([]);

  await page.getByRole("tab", { name: /^Members/ }).click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();
  await page.getByRole("searchbox", { name: "Search members" }).fill("dana");
  await expect(page.getByRole("row", { name: /Avery Operator/ })).toHaveCount(0);
  expect(await axeViolations(page, "main")).toEqual([]);

  // Member search, with a result highlighted and picked.
  await page.getByRole("link", { name: "Dana Invitee" }).click();
  await expect(page.getByRole("heading", { name: "Dana Invitee" })).toBeVisible();
  await pickMember(page, "New Team owner", "av", "Avery Operator");
  await page.getByRole("combobox", { name: "New Team owner" }).press("ArrowDown");
  expect(await axeViolations(page, "main")).toEqual([]);
});
