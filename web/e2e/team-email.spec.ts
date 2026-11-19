import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Locator, type Page } from "@playwright/test";

import {
  createOrganization,
  createTeam,
  inviteDana,
  pickMember,
  signIn,
  unique,
  wcag,
} from "./helpers";

/** The axe violations inside selector, in the light and dark themes. */
async function axeViolations(page: Page, selector: string) {
  const out: { theme: string; rule: string; targets: string[] }[] = [];
  for (const colorScheme of ["light", "dark"] as const) {
    await page.emulateMedia({ colorScheme });
    // Spinners and skeletons loop for good, so they're left out.
    await page.waitForFunction(() =>
      document
        .getAnimations()
        .every((a) => a.playState !== "running" || a.effect?.getTiming().iterations === Infinity),
    );
    const { violations } = await new AxeBuilder({ page })
      .include(selector)
      .withTags(wcag)
      .analyze();
    out.push(
      ...violations.map((v) => ({
        theme: colorScheme,
        rule: v.id,
        targets: v.nodes.map((n) => n.target.join(" ")),
      })),
    );
  }
  await page.emulateMedia({ colorScheme: null });
  return out;
}

/** The switch for one group of a Team's email, in its row of From your Teams. */
function teamSwitch(page: Page, team: string, group: string): Locator {
  return page
    .getByRole("region", { name: "From your Teams" })
    .getByRole("listitem", { name: team })
    .getByRole("switch", { name: `${group} from ${team}` });
}

test("a Team member turns off some of a Team's email, and its Team owner sees it", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Optout");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const teamPath = await createTeam(page, team);
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();

  const dana = await (await browser.newContext()).newPage();
  await signIn(dana, /Dana Invitee/);

  await test.step("Dana turns off Routine updates and the Team digest, and they stay off", async () => {
    await dana.goto(`/o/${org.slug}/notifications`);
    const routine = teamSwitch(dana, team, "Routine updates");
    await expect(routine).toBeChecked();
    await routine.click();
    await expect(routine).not.toBeChecked();
    await expect(dana.getByText(`Routine updates from ${team} turned off.`)).toBeVisible();
    await teamSwitch(dana, team, "Team digest").click();
    await expect(dana.getByText(`Team digest from ${team} turned off.`)).toBeVisible();

    await dana.reload();
    await expect(teamSwitch(dana, team, "Routine updates")).not.toBeChecked();
    await expect(teamSwitch(dana, team, "Team digest")).not.toBeChecked();
    await expect(teamSwitch(dana, team, "Needs attention")).toBeChecked();
    expect(await axeViolations(dana, "main")).toEqual([]);
  });

  await test.step("Dana, a Team member, sees only the counts on the Team", async () => {
    await dana.goto(`${teamPath}?tab=notifications`);
    const card = dana.getByRole("region", { name: "Who gets this Team’s email" });
    await expect(card.getByRole("definition")).toHaveText([
      "1 of 2 Team members",
      "1 of 2 Team members",
      "2 of 2 Team members",
    ]);
    await expect(card.getByRole("table")).toHaveCount(0);
  });

  await test.step("Avery, a Team owner, can't turn off Needs attention", async () => {
    await page.goto(`/o/${org.slug}/notifications`);
    const attention = teamSwitch(page, team, "Needs attention");
    await expect(attention).toBeChecked();
    await expect(attention).toHaveAttribute("aria-disabled", "true");
    await expect(attention).toHaveAccessibleDescription("Always on for Team owners");
    // Locked, not disabled: it stays focusable, and pressing it does nothing.
    await attention.focus();
    await expect(attention).toBeFocused();
    await page.keyboard.press("Space");
    await expect(attention).toBeChecked();
  });

  await test.step("Avery sees Dana's choices on the Team, read-only", async () => {
    await page.goto(`${teamPath}?tab=notifications`);
    const card = page.getByRole("region", { name: "Who gets this Team’s email" });
    const table = card.getByRole("table", { name: "Team members’ choices" });
    await expect(table.getByRole("row", { name: /Dana Invitee/ })).toHaveText(
      "Dana InviteeTeam memberOffOffOn",
    );
    await expect(table.getByRole("row", { name: /Avery Operator/ })).toContainText("Always on");
    await expect(table.getByRole("row", { name: /Receiving/ })).toHaveText(
      "Receiving1 of 21 of 22 of 2",
    );
    await expect(card.getByRole("switch")).toHaveCount(0);
    expect(await axeViolations(page, '[role="tabpanel"]:not([hidden])')).toEqual([]);

    // On a phone, every group of every member shows, with nothing past a
    // scroll edge.
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(table).toBeHidden();
    const list = card.getByRole("list", { name: "Team members’ choices" });
    for (const [who, values] of [
      ["Dana Invitee", ["Off", "Off", "On"]],
      ["Avery Operator", ["On", "On", "Always on"]],
    ] as const) {
      const member = list.getByRole("listitem", { name: who });
      await expect(member.getByRole("term")).toHaveText([
        "Team digest",
        "Routine updates",
        "Needs attention",
      ]);
      await expect(member.getByRole("definition")).toHaveText([...values]);
      for (const value of await member.getByRole("definition").all()) {
        await expect(value).toBeVisible();
        const box = await value.boundingBox();
        expect((box?.x ?? Infinity) + (box?.width ?? 0)).toBeLessThanOrEqual(390);
      }
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    expect(await axeViolations(page, '[role="tabpanel"]:not([hidden])')).toEqual([]);
    await page.setViewportSize({ width: 1280, height: 720 });
  });

  await test.step("Send now counts only who gets the Team digest", async () => {
    await page
      .getByRole("complementary", { name: `About ${team}` })
      .getByRole("button", { name: "Send now" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
    const everyone = dialog.getByRole("radio", { name: "Everyone who receives it" });
    await expect(everyone).toHaveAccessibleDescription(
      "1 of the 2 Team members. 1 turned the Team digest off.",
    );
    await everyone.check();
    await expect(dialog.getByRole("button", { name: "Send to 1 recipient" })).toBeVisible();
    await page.keyboard.press("Escape");
  });

  await test.step("the Team's Activity records each change", async () => {
    await page.getByRole("tab", { name: "Activity" }).click();
    const activity = page.getByRole("table", { name: `Activity of ${team}` });
    await expect(
      activity.getByRole("row", { name: new RegExp(`Turned off Routine updates from ${team}`) }),
    ).toContainText("Dana Invitee");
    await expect(
      activity.getByRole("row", { name: new RegExp(`Turned off the Team digest from ${team}`) }),
    ).toBeVisible();
  });
});
