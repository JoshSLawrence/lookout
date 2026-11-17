import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";

import { createOrganization, inviteDana, orgTab, signIn, unique } from "./helpers";

/** The Team role cell of the Team member whose row matches who. */
function teamRole(page: Page, who: RegExp) {
  return page.getByRole("row", { name: who }).getByRole("cell").nth(1);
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
  await page.getByRole("searchbox", { name: "Search members" }).fill("dana");
  const member = page.getByRole("combobox", { name: "Organization member" });
  await expect(member.getByRole("option", { name: /^Dana Invitee/ })).toBeAttached();
  await member.selectOption({ label: "Dana Invitee (Dana@Fabrikam.example)" });
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(teamRole(page, /Dana Invitee/)).toHaveText("Team member");

  // Beside the sidebar and the rail the members table scrolls sideways, but
  // each row's menu, the way to Remove or Leave, stays in view.
  for (const width of [1280, 1024]) {
    await page.setViewportSize({ width, height: 900 });
    for (const who of ["Avery Operator", "Dana Invitee"]) {
      await expect(page.getByRole("button", { name: `More actions for ${who}` })).toBeInViewport({
        ratio: 1,
      });
    }
  }
  await page.setViewportSize({ width: 1280, height: 720 });

  // On her own member page, she previews handing her Teams to Dana.
  await orgTab(page, "Members").click();
  await page.getByRole("link", { name: "Avery Operator" }).click();
  await expect(page.getByRole("heading", { name: "Avery Operator" })).toBeVisible();
  await page.getByRole("combobox", { name: "New Team owner" }).selectOption({
    label: "Dana Invitee",
  });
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
  await page.getByRole("link", { name: "Avery Operator" }).click();
  await page.getByRole("combobox", { name: "New Team owner" }).selectOption({
    label: "Dana Invitee",
  });
  await page.getByRole("button", { name: "Preview" }).click();
  await expect(page.getByText("isn’t a Team owner of any Team")).toBeVisible();

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Transferred Team ownership of/ }).first(),
  ).toContainText(`Transferred Team ownership of ${team} from Avery Operator to Dana Invitee`);
});

const wcag = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

/** The axe violations on the page, leaving out the sidebar, which has tests of its own. */
async function axeViolations(page: Page) {
  // The spinners and skeletons loop for good, so they're left out.
  await page.waitForFunction(() =>
    document
      .getAnimations()
      .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
  );
  const { violations } = await new AxeBuilder({ page })
    .withTags(wcag)
    .exclude('nav[aria-label="Main"]')
    .analyze();
  return violations.map((v) => ({ rule: v.id, targets: v.nodes.map((n) => n.target.join(" ")) }));
}

test("search the Teams, and switch between Your Teams and All Teams", async ({ page, browser }) => {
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

  // Now she's on one, it starts on Your Teams.
  await orgTab(page, "Teams").click();
  await expect(status).toHaveText("1 Team · Your Teams");
  await expect(toggle.getByRole("button", { name: /^Your Teams/ })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(toggle.getByRole("button", { name: /^All Teams/ })).toContainText("2");
  await expect(main.getByRole("link", { name: "Identity" })).toBeHidden();

  await toggle.getByRole("button", { name: /^All Teams/ }).click();
  await expect(status).toHaveText("2 Teams · All Teams");
  const search = page.getByRole("searchbox", { name: "Team name contains" });
  await search.fill("IDEN");
  await expect(status).toHaveText("1 Team · All Teams · “IDEN”");
  await expect(main.getByRole("link", { name: "Identity" })).toBeVisible();
  await expect(main.getByRole("link", { name: "Payments" })).toBeHidden();
  await expect(page).toHaveURL(/[?&]q=IDEN/);

  // A reload keeps the search and the toggle.
  await page.reload();
  await expect(status).toHaveText("1 Team · All Teams · “IDEN”");
  await expect(search).toHaveValue("IDEN");
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    expect(await axeViolations(page)).toEqual([]);
  }

  // Nothing matches; Clear filters clears the search and stays on All Teams.
  await search.fill("nothing-like-this");
  await expect(main.getByText("Nothing matches")).toBeVisible();
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    expect(await axeViolations(page)).toEqual([]);
  }
  await main.getByRole("button", { name: "Clear filters" }).click();
  await expect(status).toHaveText("2 Teams · All Teams");
  await expect(search).toHaveValue("");
});

test("request to join a Team from the Teams page, and join once a Team owner approves", async ({
  page,
  browser,
}) => {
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
  await row.getByRole("button", { name: "Request to join Payments", exact: true }).click();
  const dialog = dana.getByRole("dialog", { name: "Request to join Payments" });
  await dialog
    .getByRole("textbox", { name: "Message (optional)" })
    .fill("I'm on call for the payments services.");
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await axeViolations(dana)).toEqual([]);
  }
  await dialog.getByRole("button", { name: "Send request" }).click();
  await expect(dialog).toBeHidden();
  await expect(dana.getByRole("region", { name: "Notifications" })).toContainText(
    "Asked to join Payments",
  );
  await expect(row.getByText("Request pending")).toBeVisible();
  await expect(row.getByRole("button", { name: "Cancel request to join Payments" })).toBeFocused();
  await expect(
    row.getByRole("button", { name: "Request to join Payments", exact: true }),
  ).toBeHidden();
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await axeViolations(dana)).toEqual([]);
  }

  // Her Team page says so too, with nothing more to ask.
  await row.getByRole("link", { name: "Payments" }).click();
  await expect(dana.getByRole("heading", { name: "Payments" })).toBeVisible();
  await expect(dana.getByRole("main").getByText("Request pending")).toBeVisible();
  await expect(dana.getByRole("button", { name: "Cancel request to join Payments" })).toBeVisible();
  for (const colorScheme of ["light", "dark"] as const) {
    await dana.emulateMedia({ colorScheme });
    expect(await axeViolations(dana)).toEqual([]);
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
