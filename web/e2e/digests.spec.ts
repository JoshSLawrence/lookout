import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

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
  await page.getByRole("tab", { name: "Digest" }).click();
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

  // And opts in to the Organization digest from her Account page.
  await page.goto("/account");
  await page.getByRole("combobox", { name: "Digest of" }).selectOption({ label: org.name });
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
