import { randomUUID } from "node:crypto";

import { expect, test, type APIRequestContext, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  actAsNewClient,
  createOrganization,
  createTeam,
  inviteDana,
  orgTab,
  pickMember,
  signIn,
  unique,
} from "./helpers";

/** The axe violations inside selector, in the light and dark themes. */
function axeViolations(page: Page, selector: string) {
  return axeInEachTheme(page, { include: selector });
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

  await test.step("Dana turns off Routine updates and the Team digest, saves, and they stay off", async () => {
    await dana.goto(`/o/${org.slug}/notifications`);
    const routine = teamSwitch(dana, team, "Routine updates");
    await expect(routine).toBeChecked();
    await routine.click();
    await expect(routine).not.toBeChecked();
    await expect(routine).toHaveAccessibleName(`Routine updates from ${team} not saved`);
    await teamSwitch(dana, team, "Team digest").click();
    // Nothing saves until Save, which saves both.
    const bar = dana.getByRole("region", { name: "Unsaved changes" });
    await expect(bar).toContainText("2 unsaved changes");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saved 2 changes.");
    await expect(routine).toHaveAccessibleName(`Routine updates from ${team}`);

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

  await test.step("Avery, a Team owner, turns off Needs attention, saves, and it stays off", async () => {
    await page.goto(`/o/${org.slug}/notifications`);
    const attention = teamSwitch(page, team, "Needs attention");
    await expect(attention).toBeChecked();
    await expect(attention).not.toHaveAttribute("aria-disabled");
    await attention.click();
    await expect(attention).not.toBeChecked();
    const bar = page.getByRole("region", { name: "Unsaved changes" });
    await expect(bar).toContainText("1 unsaved change");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saved 1 change.");

    await page.reload();
    await expect(teamSwitch(page, team, "Needs attention")).not.toBeChecked();
    await expect(teamSwitch(page, team, "Team digest")).toBeChecked();
    await expect(teamSwitch(page, team, "Routine updates")).toBeChecked();
  });

  await test.step("Avery sees Dana's choices on the Team, read-only", async () => {
    await page.goto(`${teamPath}?tab=notifications`);
    const card = page.getByRole("region", { name: "Who gets this Team’s email" });
    const table = card.getByRole("table", { name: "Team members’ choices" });
    await expect(table.getByRole("row", { name: /Dana Invitee/ })).toHaveText(
      "Dana InviteeTeam memberOffOffOn",
    );
    await expect(table.getByRole("row", { name: /Avery Operator/ })).toHaveText(
      "Avery Operator(you)Team ownerOnOnOff",
    );
    await expect(table.getByRole("row", { name: /Receiving/ })).toHaveText(
      "Receiving1 of 21 of 21 of 2",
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
      ["Avery Operator", ["On", "On", "Off"]],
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
      .getByRole("region", { name: "Team digest" })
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
      activity
        .getByRole("row")
        .filter({ hasText: new RegExp(`Turned off Routine updates from ${team}`) }),
    ).toContainText("Dana Invitee");
    await expect(
      activity
        .getByRole("row")
        .filter({ hasText: new RegExp(`Turned off the Team digest from ${team}`) }),
    ).toBeVisible();
    await expect(
      activity
        .getByRole("row")
        .filter({ hasText: new RegExp(`Turned off Needs attention emails from ${team}`) }),
    ).toContainText("Avery Operator");
  });
});

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

/** The plain text of the one email in Mailpit to address whose subject is subject. */
async function emailText(request: APIRequestContext, address: string, subject: string) {
  let id = "";
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `to:"${address}" subject:"${subject}"` },
        });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: { ID: string }[] };
        id = body.messages[0]?.ID ?? "";
        return body.messages.length;
      },
      { message: `"${subject}" to ${address} in Mailpit`, timeout: 45_000 },
    )
    .toBe(1);
  const res = await request.get(`${mailpit}/api/v1/message/${id}`);
  expect(res.ok()).toBe(true);
  return ((await res.json()) as { Text: string }).Text;
}

test("a Team member follows an email's stop link, confirms, and the Team digest stops", async ({
  page,
  browser,
  request,
  baseURL,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Stop");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  // A Mail connection, so the Team digest goes out (to Mailpit).
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();
  await inviteDana(page, browser, org);
  await createTeam(page, team);
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();

  let link = "";
  await test.step("Avery sends the Team digest, whose footer links Dana to stop it", async () => {
    await page.getByRole("tab", { name: "Notifications" }).click();
    await page
      .getByRole("region", { name: "Team digest" })
      .getByRole("button", { name: "Send now" })
      .click();
    const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
    await dialog.getByRole("radio", { name: "Everyone who receives it" }).check();
    await dialog.getByRole("button", { name: "Send to 2 recipients" }).click();
    await expect(page.getByText("Sent the Team digest to 2 recipients.")).toBeVisible();
    const text = await emailText(request, "dana@fabrikam.example", `Team digest for ${team}`);
    const match = new RegExp(`Stop the Team digest from the ${team} Team:\\s+(\\S+)`).exec(text);
    expect(match, `the stop link in:\n${text}`).not.toBeNull();
    link = match?.[1] ?? "";
    const url = new URL(link);
    expect(url.origin).toBe(new URL(baseURL ?? "").origin);
    expect(url.pathname).toBe(`/o/${org.slug}/notifications`);
    expect(url.searchParams.get("stop")).toBe("digest");
  });

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await test.step("signed out, the link signs Dana in and comes back to it", async () => {
    await actAsNewClient(dana);
    await dana.goto(link);
    await dana.getByRole("link", { name: /Dana Invitee/ }).click();
    await expect(
      dana.getByRole("dialog", { name: `Turn off the Team digest from the ${team} Team?` }),
    ).toBeVisible();
    // Opening it changed nothing; Keep getting them changes nothing either.
    await dana.getByRole("button", { name: "Keep getting them" }).click();
    await expect(dana.getByRole("dialog")).toHaveCount(0);
    await expect(teamSwitch(dana, team, "Team digest")).toBeChecked();
    expect(new URL(dana.url()).search).toBe("");
    await dana.reload();
    await expect(teamSwitch(dana, team, "Team digest")).toBeChecked();
    await expect(dana.getByRole("dialog")).toHaveCount(0);
  });

  await test.step("signed in, Dana confirms, and the switch turns off", async () => {
    await dana.goto(link);
    const dialog = dana.getByRole("dialog", {
      name: `Turn off the Team digest from the ${team} Team?`,
    });
    await expect(dialog).toContainText(
      `You’ll stop getting the ${team} Team’s Team digest, on its schedule or sent to everyone with Send now. You keep its Routine updates and Needs attention emails.`,
    );
    // The modal dialog hides the page from the accessibility tree, so the
    // Team's row is found by its label.
    await expect(dana.locator(`li[aria-label="${team}"]`)).toHaveAttribute(
      "data-highlighted",
      "true",
    );
    expect(await axeViolations(dana, '[role="dialog"]')).toEqual([]);
    await dialog.getByRole("button", { name: "Turn off" }).click();
    // Saved at once, an action: the dialog was the question. A toast says
    // what stopped, and the form has nothing to save.
    await expect(dana.getByText(`Team digest from the ${team} Team turned off.`)).toBeVisible();
    await expect(dana.getByRole("region", { name: "Unsaved changes" })).toHaveCount(0);
    await expect(teamSwitch(dana, team, "Team digest")).not.toBeChecked();
    await expect(teamSwitch(dana, team, "Team digest")).toHaveAccessibleName(
      `Team digest from ${team}`,
    );
    await expect(teamSwitch(dana, team, "Team digest")).toBeFocused();
    expect(new URL(dana.url()).search).toBe("");
    expect(await axeViolations(dana, "main")).toEqual([]);
    await dana.reload();
    await expect(teamSwitch(dana, team, "Team digest")).not.toBeChecked();
    await expect(dana.getByRole("dialog")).toHaveCount(0);
  });

  await test.step("following it again says it's off already", async () => {
    await dana.goto(link);
    await expect(
      dana.getByText(`You’ve already turned off the Team digest from the ${team} Team`),
    ).toBeVisible();
    await expect(dana.getByRole("dialog")).toHaveCount(0);
  });
  await danaContext.close();
});
