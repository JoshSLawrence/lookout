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
