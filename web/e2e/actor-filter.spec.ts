import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import { createOrganization, createTeam, inviteDana, signIn, unique } from "./helpers";

// The Actor filter of the audit log and each Activity is a Member search
// (lists-at-scale.md §6.5): it asks the server as you type, and loads
// nobody up front, so an Organization of any size opens its audit log at
// once.

/** Picks who acted with the Actor filter's Member search in filters. */
async function pickActor(filters: Locator, typed: string, name: string) {
  const more = filters.getByRole("button", { name: "More filters" });
  if ((await more.getAttribute("aria-expanded")) !== "true") await more.click();
  const actor = filters.getByRole("combobox", { name: "Actor" });
  await actor.fill(typed);
  const option = filters
    .getByRole("listbox", { name: "Actor" })
    .getByRole("option", { name: new RegExp(`^${name.replace(/[()]/g, "\\$&")}`) });
  await option.click();
  // It empties, and the chip says who.
  await expect(actor).toHaveValue("");
  await expect(filters.getByRole("list", { name: "Filters" })).toContainText(`By ${name}`);
}

/** Fails if the page has asked for every member: the list the filter used to load. */
function watchForEveryMember(page: Page): () => void {
  const asked: string[] = [];
  page.on("request", (r) => {
    if (/\/api\/v1\/orgs\/[^/]+\/members(\?|$)/.test(new URL(r.url()).pathname)) {
      asked.push(r.url());
    }
  });
  return () => {
    expect(asked, "a request for every member").toEqual([]);
  };
}

for (const width of [1280, 390]) {
  test(`an Organization admin filters the audit log and a Team's Activity by who acted, at ${String(width)}px`, async ({
    page,
    browser,
  }) => {
    test.setTimeout(90_000);
    const org = unique("E2E Actor");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    await inviteDana(page, browser, org);
    const team = await createTeam(page, `Actors ${org.suffix.slice(-6)}`);
    const noEveryMember = watchForEveryMember(page);
    // Set up at the default width, whose sidebar the helpers use.
    await page.setViewportSize({ width, height: 900 });

    // The audit log: Dana accepted her Invitation; Avery did the rest.
    await page.goto(`/o/${org.slug}/audit`);
    const created = page.getByRole("row", { name: /Created the Organization/ });
    const accepted = page.getByRole("row", { name: /Accepted the Invitation/ });
    await expect(created).toBeVisible();
    const filters = page.getByRole("search", { name: "Filter the audit log" });
    await filters.getByRole("button", { name: "More filters" }).click();
    const actor = filters.getByRole("combobox", { name: "Actor" });
    await actor.fill("dana inv");
    const dana = filters.getByRole("option", { name: /^Dana Invitee/ });
    // Each word is marked where it matched.
    await expect(dana.locator("mark")).toHaveText(["Dana", "Inv", "Dana"]);
    if (width === 1280) expect(await axeInBothThemes(page)).toEqual([]);
    await dana.click();
    await expect(actor).toHaveValue("");
    await expect(page).toHaveURL(/[?&]actor=[0-9a-f-]{36}/);
    await expect(accepted).toBeVisible();
    await expect(created).toHaveCount(0);

    // A reload names her, though no search has found her since.
    await page.reload();
    await expect(filters.getByRole("list", { name: "Filters" })).toContainText("By Dana Invitee");
    await expect(accepted).toBeVisible();
    await expect(created).toHaveCount(0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);

    // Lookout itself is found by name, and changed nothing here.
    await pickActor(filters, "lookout", "Lookout (system)");
    await expect(page.getByText("Nothing matches these filters")).toBeVisible();

    // A Team's Activity: Avery created it.
    await page.goto(`${team}?tab=activity`);
    const activity = page.getByRole("search", { name: /^Filter the Activity of/ });
    await pickActor(activity, "avery", "Avery Operator");
    await expect(page).toHaveURL(/[?&]actor=[0-9a-f-]{36}/);
    await expect(page.getByRole("row", { name: /Created the Team/ })).toBeVisible();
    await page.reload();
    await expect(activity.getByRole("list", { name: "Filters" })).toContainText(
      "By Avery Operator",
    );
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
    if (width === 390) expect(await axeInBothThemes(page)).toEqual([]);

    noEveryMember();
  });
}
