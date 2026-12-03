import { randomUUID } from "node:crypto";

import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  createOrganization,
  createTeam,
  inviteDana,
  orgTab,
  pickMember,
  signIn,
  unique,
} from "./helpers";

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

/** Sets up a Mail connection in the Organization open in page, so digests go out (to Mailpit). */
async function setUpMail(page: Page, suffix: string) {
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();
}

/** The one email in Mailpit that query finds, once it has arrived, as text and HTML. */
async function onlyEmail(request: APIRequestContext, query: string, what: string) {
  let id = "";
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, { params: { query } });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: { ID: string }[] };
        id = body.messages[0]?.ID ?? "";
        return body.messages.length;
      },
      { message: `${what} in Mailpit`, timeout: 45_000 },
    )
    .toBe(1);
  const res = await request.get(`${mailpit}/api/v1/message/${id}`);
  expect(res.ok()).toBe(true);
  return (await res.json()) as { Text: string; HTML: string };
}

/** The axe violations in the open dialog, in the light and dark themes. */
function dialogAxeViolations(page: Page) {
  return axeInEachTheme(page, { include: '[role="dialog"]' });
}

test("set the Organization's time zone, a Team digest and your Organization digest", async ({
  page,
}) => {
  const org = unique("E2E Digests");
  const team = `Payments ${org.slug.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // Avery sets the Organization's time zone on the Defaults tab.
  await orgTab(page, "Defaults").click();
  // It saves with the defaults, from the page's one save bar.
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults
    .getByRole("combobox", { name: "Organization time zone" })
    .selectOption("Europe/London");
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");
  // Saved, the bar has no Save, and soon goes.
  await expect(defaults.getByRole("button", { name: "Save" })).toHaveCount(0);

  // A new Team's digest is weekly, on Monday at 08:00, in that time zone.
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  await page.getByRole("tab", { name: "Notifications" }).click();
  // The tab's one settings form, which has the Team digest's settings.
  const tab = page.getByRole("form", { name: `Team notifications of ${team}` });
  const digest = tab.getByRole("region", { name: "Team digest" });
  await expect(digest).toContainText("Europe/London");
  await expect(digest.getByRole("combobox", { name: "How often" })).toHaveValue("weekly");
  await expect(digest.getByRole("combobox", { name: "Day" })).toHaveValue("monday");

  // Avery owns it, so she makes it daily at 06:30, with the tab's one Save.
  await digest.getByRole("combobox", { name: /^How often/ }).selectOption("daily");
  await digest.getByLabel(/^Time of day/).fill("06:30");
  await tab
    .getByRole("region", { name: "Unsaved changes" })
    .getByRole("button", { name: "Save" })
    .click();
  // The fields already say daily, and the weekly default already has a
  // next digest due, so neither shows the save landed: the bar does.
  // Leaving the page before then would abort the request, and its audit
  // entry with it.
  await expect(tab.locator(':scope > p[role="status"]')).toHaveText("Saved 2 changes.");
  await expect(digest.getByRole("combobox", { name: "How often" })).toHaveValue("daily");
  await expect(digest).toContainText("The next one is due");

  // And opts in to the Organization digest on the Organization's
  // Notifications page, which lists the Team's digest too.
  await orgTab(page, "Notifications").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/notifications$`));
  await expect(
    page.getByRole("region", { name: "From your Teams" }).getByRole("listitem", { name: team }),
  ).toContainText("Team digest: Every day at 06:30, Europe/London.");
  // Its settings save with the page's one Save.
  const mine = page.getByRole("region", { name: "Organization digest" });
  await expect(mine).toContainText("It’s off.");
  await mine.getByRole("combobox", { name: "How often" }).selectOption("weekly");
  await mine.getByRole("combobox", { name: "Day" }).selectOption("friday");
  await mine.getByLabel("Time of day").fill("16:00");
  await mine.getByRole("combobox", { name: "Time zone" }).selectOption("America/New_York");
  await page
    .getByRole("form", { name: "Notifications" })
    .getByRole("region", { name: "Unsaved changes" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(mine).toContainText("The next one is due");

  // Each change is audited.
  await page.goto(`/o/${org.slug}`);
  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Changed the Organization’s time zone/ }).first(),
  ).toContainText("from UTC to Europe/London");
  await expect(page.getByRole("row", { name: /Set the Team digest/ }).first()).toContainText(
    `Set the Team digest of ${team} to daily at 06:30`,
  );
  await expect(
    page.getByRole("row", { name: /Set their Organization digest/ }).first(),
  ).toContainText("weekly on Friday at 16:00 America/New_York");
});

test("a monthly Team digest, on a day some months don't have, and sent now", async ({
  page,
  request,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Digest Monthly");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await setUpMail(page, org.suffix);
  await createTeam(page, team);

  // Monthly shows a Day of the month, the 1st to start, in place of the Day.
  await page.getByRole("tab", { name: "Notifications" }).click();
  const tab = page.getByRole("form", { name: `Team notifications of ${team}` });
  const digest = tab.getByRole("region", { name: "Team digest" });
  await digest.getByRole("combobox", { name: /^How often/ }).selectOption("monthly");
  await expect(digest.getByRole("combobox", { name: "Day", exact: true })).toHaveCount(0);
  const day = digest.getByRole("combobox", { name: /^Day of the month/ });
  await expect(day).toHaveValue("1");
  await day.selectOption({ label: "31st" });
  await tab
    .getByRole("region", { name: "Unsaved changes" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(tab.locator(':scope > p[role="status"]')).toHaveText("Saved 2 changes.");
  // Its cadence Pill says what's saved now.
  await expect(digest.locator("span").filter({ hasText: /^Monthly$/ })).toBeVisible();
  await expect(digest.getByRole("combobox", { name: "Day of the month" })).toHaveValue("31");
  await expect(digest).toContainText("The next one is due");

  // Sent now, its subject and eyebrow name its cadence.
  await digest.getByRole("button", { name: "Send now" }).click();
  const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
  await dialog.getByRole("button", { name: "Send to me" }).click();
  await expect(page.getByText("Sent the Team digest to you.")).toBeVisible();
  const email = await onlyEmail(
    request,
    `subject:"Monthly Team digest for ${team}"`,
    `the ${team} monthly Team digest`,
  );
  expect(email.Text.replace(/\s+/g, " ")).toContain(`Monthly digest · ${team} Team · times in UTC`);

  // The Notifications page says when it goes out, and that a month without
  // a 31st gets it on its last day.
  await orgTab(page, "Notifications").click();
  await expect(
    page.getByRole("region", { name: "From your Teams" }).getByRole("listitem", { name: team }),
  ).toContainText("Team digest: Monthly on the 31st, or the month’s last day, at 08:00, UTC.");

  // The change is audited with its day.
  await page.goto(`/o/${org.slug}`);
  await orgTab(page, "Audit log").click();
  await expect(page.getByRole("row", { name: /Set the Team digest/ }).first()).toContainText(
    `Set the Team digest of ${team} to monthly on the 31st, or the month’s last day, at 08:00`,
  );
});

test("send a Team digest now, to just yourself", async ({ page, request }) => {
  test.setTimeout(90_000);
  const org = unique("E2E Digest Now");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await setUpMail(page, org.suffix);
  await createTeam(page, team);

  // Avery, its only member, chooses between its recipients and herself,
  // from the Team digest's card on the Notifications tab.
  await page.getByRole("tab", { name: "Notifications" }).click();
  const card = page.getByRole("region", { name: "Team digest" });
  await card.getByRole("button", { name: "Send now" }).click();
  const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
  // Just me to start; Everyone who receives it says how many it would reach.
  await expect(dialog.getByRole("radio", { name: "Just me" })).toBeChecked();
  const everyone = dialog.getByRole("radio", { name: "Everyone who receives it" });
  await expect(everyone).toHaveAccessibleDescription("The Team’s only member.");
  await everyone.check();
  // Chosen, it warns how many it emails and how many sends are left.
  await expect(dialog).toContainText(
    "This emails 1 recipient. 3 more sends to everyone are allowed this hour.",
  );
  await expect(dialog.getByRole("button", { name: "Send to 1 recipient" })).toBeVisible();
  expect(await dialogAxeViolations(page)).toEqual([]);
  await dialog.getByRole("radio", { name: "Just me" }).check();
  await dialog.getByRole("button", { name: "Send to me" }).click();
  await expect(page.getByText("Sent the Team digest to you.")).toBeVisible();
  await expect(
    page.getByText(/^Compiled at .+\. It can take a minute or two to arrive\.$/),
  ).toBeVisible();

  // It arrives, empty, saying when it was built and who sent it on demand.
  const email = await onlyEmail(
    request,
    `subject:"Weekly Team digest for ${team}"`,
    `the ${team} Team digest`,
  );
  const text = email.Text.replace(/\s+/g, " ");
  expect(text).toContain("Nothing to report.");
  expect(text).toMatch(/As of \w{3} \d{1,2} \w{3}(?: \d{4})?, \d{2}:\d{2} UTC/);
  expect(text).toContain("because you sent this digest to yourself on demand.");

  // Its footer links to its settings, on the Team's Notifications tab, and
  // to the Organization's Notifications page.
  const teamPath = new URL(page.url()).pathname;
  const settings = `${teamPath}?tab=notifications`;
  expect(email.HTML).toContain(`${settings}"`);
  expect(email.HTML).toContain(`/o/${org.slug}/notifications"`);
  await page.goto(settings);
  await expect(page.getByRole("tab", { name: "Notifications" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(
    page.getByRole("form", { name: `Team notifications of ${team}` }).getByRole("region", {
      name: "Team digest",
    }),
  ).toBeVisible();
  await page.goto(`/o/${org.slug}/notifications`);
  await expect(page.getByRole("heading", { name: "Notifications", level: 1 })).toBeVisible();

  // And it's audited.
  await page.goto(`/o/${org.slug}`);
  await orgTab(page, "Audit log").click();
  await expect(page.getByRole("row", { name: /Sent the Team digest/ }).first()).toContainText(
    `Sent the Team digest of ${team} now, to themselves`,
  );
});

test("a Team member sends the Team digest to themselves", async ({ page, browser, request }) => {
  test.setTimeout(120_000);
  const org = unique("E2E Digest Member");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await setUpMail(page, org.suffix);
  await inviteDana(page, browser, org);
  const teamPath = await createTeam(page, team);
  await page.getByRole("button", { name: "Add a member" }).click();
  await pickMember(page, "Organization member", "dana", "Dana Invitee");
  await page.getByRole("button", { name: "Add to Team" }).click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toBeVisible();

  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`${teamPath}?tab=notifications`);
  const card = dana.getByRole("region", { name: "Team digest" });
  // Dana doesn't manage the Team: she can't edit it. (Checked before the
  // dialog opens, which hides the card from role queries.)
  await expect(card.getByRole("button", { name: "Send now" })).toBeVisible();
  await expect(card.getByRole("button", { name: "Edit the Team digest" })).toHaveCount(0);
  // She sends it only to herself, with no choice of whom.
  await card.getByRole("button", { name: "Send now" }).click();
  const dialog = dana.getByRole("dialog", { name: "Send yourself the Team digest" });
  await expect(dialog).toHaveAccessibleDescription(
    "Lookout compiles it now and emails it to Dana@Fabrikam.example. It says what the next digest would say if it were due now. The schedule doesn’t change.",
  );
  await expect(dialog.getByRole("radio")).toHaveCount(0);
  await expect(dialog).toContainText(
    "Only you get it. Team owners and Organization admins can also send it to everyone who receives it.",
  );
  expect(await dialogAxeViolations(dana)).toEqual([]);
  await dialog.getByRole("button", { name: "Send to me" }).click();
  await expect(dana.getByText("Sent the Team digest to you.")).toBeVisible();
  await expect(
    dana.getByText(/^Compiled at .+\. It can take a minute or two to arrive\.$/),
  ).toBeVisible();
  await danaContext.close();

  // It goes to Dana alone, saying when it was built and that she sent it.
  const email = await onlyEmail(
    request,
    `subject:"Weekly Team digest for ${team}"`,
    `the ${team} Team digest`,
  );
  const text = email.Text.replace(/\s+/g, " ");
  expect(text).toMatch(/As of \w{3} \d{1,2} \w{3}(?: \d{4})?, \d{2}:\d{2} UTC/);
  expect(text).toContain("because you sent this digest to yourself on demand.");

  // Audited, as Dana's.
  await page.goto(`/o/${org.slug}`);
  await orgTab(page, "Audit log").click();
  const row = page.getByRole("row", { name: /Sent the Team digest/ }).first();
  await expect(row).toContainText(`Sent the Team digest of ${team} now, to themselves`);
  await expect(row).toContainText("Dana Invitee");
});
