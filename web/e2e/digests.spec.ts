import { randomUUID } from "node:crypto";

import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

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
  await defaults.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");
  await expect(defaults.getByRole("button", { name: "Save defaults" })).toBeDisabled();

  // A new Team's digest is weekly, on Monday at 08:00, in that time zone.
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  await page.getByRole("tab", { name: "Notifications" }).click();
  const digest = page.getByRole("form", { name: "Team digest" });
  await expect(digest).toContainText("Europe/London");
  await expect(digest.getByRole("combobox", { name: "How often" })).toHaveValue("weekly");
  await expect(digest.getByRole("combobox", { name: "Day" })).toHaveValue("monday");

  // Avery owns it, so she makes it daily at 06:30.
  await digest.getByRole("combobox", { name: "How often" }).selectOption("daily");
  await digest.getByLabel("Time of day").fill("06:30");
  await digest.getByRole("button", { name: "Save" }).click();
  // The draft already says daily, and the weekly default already has a next
  // digest due, so neither shows the save landed. Save disables once the
  // saved settings match the draft. Leaving the page before then would
  // abort the request, and its audit entry with it.
  await expect(digest.getByRole("button", { name: "Save" })).toBeDisabled();
  await expect(digest.getByRole("combobox", { name: "How often" })).toHaveValue("daily");
  await expect(digest).toContainText("The next one is due");

  // And opts in to the Organization digest on the Organization's
  // Notifications page, which lists the Team's digest too.
  await orgTab(page, "Notifications").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/notifications$`));
  await expect(
    page.getByRole("region", { name: "From your Teams" }).getByRole("listitem", { name: team }),
  ).toContainText("Team digest: Every day at 06:30, Europe/London.");
  const mine = page.getByRole("form", { name: "Organization digest" });
  await expect(mine).toContainText("It’s off.");
  await mine.getByRole("combobox", { name: "How often" }).selectOption("weekly");
  await mine.getByRole("combobox", { name: "Day" }).selectOption("friday");
  await mine.getByLabel("Time of day").fill("16:00");
  await mine.getByRole("combobox", { name: "Time zone" }).selectOption("America/New_York");
  await mine.getByRole("button", { name: "Save" }).click();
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

test("send a Team digest now, to just yourself", async ({ page, request }) => {
  test.setTimeout(90_000);
  const org = unique("E2E Digest Now");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // A Mail connection, so the digest goes out (to Mailpit).
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page.getByRole("button", { name: "Set up Mail connection" }).click();
  await expect(page.getByRole("button", { name: "Save changes" })).toBeVisible();

  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();

  // Avery, its only member, chooses between its recipients and herself.
  const card = page.getByRole("region", { name: "Team digest" });
  await card.getByRole("button", { name: "Send now" }).click();
  const dialog = page.getByRole("dialog", { name: "Send the Team digest now" });
  // Just me to start; Everyone who receives it says how many it would reach.
  await expect(dialog.getByRole("radio", { name: "Just me" })).toBeChecked();
  const everyone = dialog.getByRole("radio", { name: "Everyone who receives it" });
  await expect(everyone).toHaveAccessibleDescription("The Team’s only member.");
  await everyone.check();
  await expect(dialog.getByRole("button", { name: "Send to 1 recipient" })).toBeVisible();
  await dialog.getByRole("radio", { name: "Just me" }).check();
  await dialog.getByRole("button", { name: "Send to me" }).click();
  await expect(page.getByText("Sent the Team digest to you.")).toBeVisible();

  // It arrives, empty, saying who sent it on demand.
  let id = "";
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `subject:"Weekly Team digest for ${team}"` },
        });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: { ID: string }[] };
        id = body.messages[0]?.ID ?? "";
        return body.messages.length;
      },
      { message: `the ${team} Team digest in Mailpit`, timeout: 45_000 },
    )
    .toBe(1);
  const res = await request.get(`${mailpit}/api/v1/message/${id}`);
  expect(res.ok()).toBe(true);
  const email = (await res.json()) as { Text: string; HTML: string };
  const text = email.Text.replace(/\s+/g, " ");
  expect(text).toContain("Nothing to report.");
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
  await expect(page.getByRole("form", { name: "Team digest" })).toBeVisible();
  await page.goto(`/o/${org.slug}/notifications`);
  await expect(page.getByRole("heading", { name: "Notifications", level: 1 })).toBeVisible();

  // And it's audited.
  await page.goto(`/o/${org.slug}`);
  await orgTab(page, "Audit log").click();
  await expect(page.getByRole("row", { name: /Sent the Team digest/ }).first()).toContainText(
    `Sent the Team digest of ${team} now, to themselves`,
  );
});
