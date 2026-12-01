import { expect, test, type Page, type Request } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, csrf, orgTab, signIn, unique } from "./helpers";

// Lists at scale (lists-at-scale.md §4, §5, §11), list by list: each opens
// with 25 rows, pages with Show more, searches on the server with the one
// search's rules, fits a phone, and comes back exactly on Back while it's
// cached. Teams is the first (slice 3); the others join as they're built.

/** The Teams a new Organization gets: four to search for, and Team 01 to 56. */
const named = ["Payments Platform", "Mobile Pay", "Prepayment", "Équipe Paiement"];

/** Signs in as Avery, an Organization admin of a new Organization with 60 Teams, each with Avery as its Team owner. */
async function teamsOrg(page: Page) {
  const org = unique("E2E Lists");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const names = [
    ...named,
    ...Array.from({ length: 56 }, (_, i) => `Team ${String(i + 1).padStart(2, "0")}`),
  ];
  for (const name of names) {
    const res = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name },
    });
    expect(res.status()).toBe(201);
  }
  return org;
}

/** Whether a request is for the Teams list's rows, rather than a toggle's count. */
const isTeamList = (slug: string) => (r: Request) => {
  const url = new URL(r.url());
  return (
    url.pathname === `/api/v1/orgs/${slug}/teams` && url.searchParams.get("countOnly") !== "true"
  );
};

const teamRows = (page: Page) =>
  page.getByRole("table", { name: "Teams" }).locator(":scope > tbody > tr");

/** The foot's visible line, how many are shown, and not its hidden status line. */
const shownLine = (page: Page) =>
  page.getByText(/^Showing /).and(page.locator(":not([role='status'])"));

/** The list's status line, above it, and not the foot's hidden one. */
const status = (page: Page) => page.getByRole("main").getByRole("status").first();

async function scrollY(page: Page) {
  return page.evaluate(() => window.scrollY);
}

/** Whether neither the page nor any table in it scrolls sideways. */
async function noSidewaysScroll(page: Page) {
  return page.evaluate(
    () =>
      document.documentElement.scrollWidth <= window.innerWidth &&
      [...document.querySelectorAll("main table")].every(
        (t) => !t.parentElement || t.parentElement.scrollWidth <= t.parentElement.clientWidth,
      ),
  );
}

test.describe("the Teams list", () => {
  test("opens with 25, fetches the next 25 ahead, and Show 25 more shows them at once", async ({
    page,
  }) => {
    const org = await teamsOrg(page);
    await page.setViewportSize({ width: 1280, height: 700 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isTeamList(org.slug)(r)) asked.push(new URL(r.url()));
    });
    await orgTab(page, "Teams").click();
    await expect(teamRows(page)).toHaveCount(25);
    await expect(status(page)).toHaveText("60 Teams · All Teams");
    await expect(shownLine(page)).toHaveText("Showing 25 of 60");
    expect(asked[0]?.searchParams.get("limit")).toBe("25");
    await expect(page.getByText(/Search by name to narrow the list/)).toHaveCount(0);

    // Once the foot is within a screen of the window, the next page comes:
    // here at once, as 25 rows end within a screen of the top.
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await expect.poll(() => asked.filter((u) => u.searchParams.has("cursor")).length).toBe(1);

    // So the press waits on nothing: the page after it is held.
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(
      (url) => url.pathname === `/api/v1/orgs/${org.slug}/teams` && url.searchParams.has("cursor"),
      async (route) => {
        await held;
        await route.continue();
      },
    );
    await more.click();
    await expect(teamRows(page)).toHaveCount(50);
    await expect(shownLine(page)).toHaveText("Showing 50 of 60");
    await expect(teamRows(page).nth(25).getByRole("link").first()).toBeFocused();
    await expect(page.getByRole("status").filter({ hasText: /more Teams shown/ })).toHaveText(
      "25 more Teams shown. Showing 50 of 60.",
    );
    release();
    await page.unrouteAll({ behavior: "wait" });

    await page.getByRole("button", { name: "Show 10 more" }).click();
    await expect(teamRows(page)).toHaveCount(60);
    await expect(shownLine(page)).toHaveText("Showing all 60");

    // Rows at a time is the Teams list's own, and keeps focus.
    const control = page.getByRole("combobox", { name: "Rows at a time" });
    // As a press or the keyboard would, which selectOption doesn't.
    await control.focus();
    await control.selectOption("50");
    await expect(teamRows(page)).toHaveCount(50);
    await expect(control).toBeFocused();
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:teams"))).toBe("50");
    await control.selectOption("25");
    await expect(teamRows(page)).toHaveCount(25);
    expect(await page.evaluate(() => localStorage.length)).toBe(0);
  });

  test("searches on the server: ranked, marked, accents folded, close matches, and nothing", async ({
    page,
  }) => {
    await teamsOrg(page);
    await page.setViewportSize({ width: 1280, height: 900 });
    await orgTab(page, "Teams").click();
    const main = page.getByRole("main");
    await expect(status(page)).toHaveText("60 Teams · All Teams");
    const search = main.getByRole("searchbox", { name: "Search Teams" });
    await expect(main.getByRole("search", { name: "Search Teams" })).toBeVisible();

    // Best match first: starts with it, a word starts with it, contains it.
    await search.fill("pay");
    await expect(page).toHaveURL(/[?&]q=pay(&|$)/);
    await expect(status(page)).toHaveText("3 of 60 Teams · All Teams · “pay”");
    await expect(teamRows(page).getByRole("link")).toHaveText([
      "Payments Platform",
      "Mobile Pay",
      "Prepayment",
    ]);
    // Each marked where it matched, with weight as well as fill.
    const mark = main.getByRole("link", { name: "Mobile Pay" }).locator("mark");
    await expect(mark).toHaveText("Pay");
    expect(await mark.evaluate((m) => getComputedStyle(m).fontWeight)).toBe("600");
    await expect(main.getByRole("link", { name: "Prepayment" }).locator("mark")).toHaveText("pay");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Accents and case are ignored, and words match in any order.
    await search.fill("paiement EQUIPE");
    await expect(status(page)).toHaveText("1 of 60 Teams · All Teams · “paiement EQUIPE”");
    await expect(teamRows(page).getByRole("link")).toHaveText(["Équipe Paiement"]);

    // A letter missing: nothing matches, so the closest, said to be close,
    // not marked, counted or paged.
    await search.fill("paymens");
    await expect(
      main.getByText("Nothing matches “paymens” exactly. These are close."),
    ).toBeVisible();
    await expect(status(page)).toHaveText(
      /^0 of 60 Teams · All Teams · “paymens” · showing the (closest|\d+ closest)$/,
    );
    await expect(teamRows(page).first().getByRole("link")).toHaveText("Payments Platform");
    await expect(main.locator("mark")).toHaveCount(0);
    await expect(shownLine(page)).toHaveCount(0);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Nothing near: say so, and Clear search brings the list back.
    await search.fill("qzxwvk");
    await expect(main.getByText("No Team matches “qzxwvk”")).toBeVisible();
    await expect(status(page)).toHaveText("0 of 60 Teams · All Teams · “qzxwvk”");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    // The message's, not the ✕ in the box, which has the same name.
    await main.locator("button", { hasText: "Clear search" }).click();
    await expect(status(page)).toHaveText("60 Teams · All Teams");
    await expect(search).toHaveValue("");
    await expect(page).not.toHaveURL(/[?&]q=/);
  });

  test("fits a phone: no sideways scroll, a row is its name over one line, and the foot stacks", async ({
    page,
  }) => {
    await teamsOrg(page);
    await page.setViewportSize({ width: 390, height: 844 });
    const menu = page.getByRole("button", { name: "Open navigation" });
    if (await menu.isVisible()) await menu.click();
    await orgTab(page, "Teams").click();
    await expect(teamRows(page)).toHaveCount(25);
    const table = page.getByRole("table", { name: "Teams" });
    await expect(table.getByRole("columnheader", { name: "Team owners" })).toHaveCount(0);
    await expect(teamRows(page).filter({ hasText: "Mobile Pay" })).toContainText(
      "Avery Operator · 1 member · Team owner",
    );
    expect(await noSidewaysScroll(page)).toBe(true);

    // The search box is the full width, and the toggles wrap under it.
    const box = await page.getByRole("searchbox", { name: "Search Teams" }).boundingBox();
    const toggles = await page.getByRole("group", { name: "Which Teams" }).boundingBox();
    const main = await page.getByRole("main").boundingBox();
    if (!box || !toggles || !main) throw new Error("the filters aren't laid out");
    expect(box.width).toBeGreaterThan(main.width - 64);
    expect(toggles.y).toBeGreaterThanOrEqual(box.y + box.height);

    // Three centred lines: the count, a full-width button, Rows at a time.
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    const line = await shownLine(page).boundingBox();
    const button = await more.boundingBox();
    const control = await page.getByText("Rows at a time").boundingBox();
    if (!line || !button || !control) throw new Error("the foot isn't laid out");
    expect(line.y + line.height).toBeLessThanOrEqual(button.y);
    expect(button.y + button.height).toBeLessThanOrEqual(control.y);
    expect(button.width).toBeGreaterThan(main.width - 64);

    // Searching keeps it so.
    await page.getByRole("searchbox", { name: "Search Teams" }).fill("pay");
    await expect(teamRows(page)).toHaveCount(3);
    expect(await noSidewaysScroll(page)).toBe(true);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    await page.setViewportSize({ width: 320, height: 700 });
    expect(await noSidewaysScroll(page)).toBe(true);
  });

  test("Back comes to every row shown, and the window where it was, without asking; once uncached, the first page at the top", async ({
    page,
  }) => {
    const org = await teamsOrg(page);
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.clock.install();
    await page.goto(`/o/${org.slug}`);
    const list = new RegExp(`/o/${org.slug}/teams$`);
    const asked: string[] = [];
    page.on("request", (r) => {
      if (isTeamList(org.slug)(r)) asked.push(r.url());
    });
    await orgTab(page, "Teams").click();
    await expect(teamRows(page)).toHaveCount(25);
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await more.click();
    await expect(teamRows(page)).toHaveCount(50);
    const target = page.getByRole("main").getByRole("link", { name: "Team 40", exact: true });
    await target.scrollIntoViewIfNeeded();
    const y = await scrollY(page);
    expect(y).toBeGreaterThan(0);
    const top = (await target.boundingBox())?.y;

    await target.click();
    await expect(page.getByRole("heading", { level: 1, name: "Team 40" })).toBeVisible();
    const before = asked.length;
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(teamRows(page)).toHaveCount(50);
    await expect.poll(() => scrollY(page)).toBe(y);
    expect((await target.boundingBox())?.y).toBe(top);
    // Under a minute old, nothing is asked.
    expect(asked.slice(before)).toEqual([]);

    // Once the cache has let it go, the first page, at the top.
    await target.click();
    await expect(page.getByRole("heading", { level: 1, name: "Team 40" })).toBeVisible();
    await page.clock.fastForward("31:00");
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(teamRows(page)).toHaveCount(25);
    await expect.poll(() => scrollY(page)).toBe(0);
  });
});
