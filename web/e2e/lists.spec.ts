import { expect, test, type Page, type Request, type Route } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, csrf, inviteDana, orgTab, signIn, unique } from "./helpers";

// Lists at scale (lists-at-scale.md §4, §5, §11), list by list: each opens
// with 25 rows, pages with Show more, searches on the server with the one
// search's rules, fits a phone, and comes back exactly on Back while it's
// cached. Teams is the first (slice 3), then Members (slice 5), then a
// Team's Members tab (slice 6), Requests (slice 7), and the rest (slice 9):
// the Invitations tab, the email deliveries and the unregistered vaults. A
// Registered vault's Rotation bindings are the unit tests' and the
// screenshot's, as an Organization this test makes has none.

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

/** Whether a request is for the member directory's rows, rather than its count. */
const isMemberList = (slug: string) => (r: Request) => {
  const url = new URL(r.url());
  return (
    url.pathname === `/api/v1/orgs/${slug}/members` && url.searchParams.get("countOnly") !== "true"
  );
};

const memberRows = (page: Page) =>
  page.getByRole("table", { name: "Members" }).locator(":scope > tbody > tr");

/** Signs in as Avery, an Organization admin of a new Organization, whose member Dana Invitee is too. */
async function membersOrg(page: Page, browser: Parameters<typeof inviteDana>[1]) {
  const org = unique("E2E Member List");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  return org;
}

/**
 * Gives a list of members at path, the member directory or a Team's, 58
 * more members, Member 01 to Member 58, after its real ones, as the API
 * pages them: the fake sign-in has only its few people, and an
 * Organization this test makes can't have 60. A search goes to the API
 * itself. The paging on the server is the Go tests' (TestListMembersPages,
 * TestListTeamMembersPages); this is the page's.
 */
async function sixtyMembers(page: Page, path: string) {
  // The answers being made, each from a request to the API itself, which
  // fails the test if it's still out when the test ends.
  const answering = new Set<Promise<void>>();
  await page.route(
    (url) => url.pathname === path && !url.searchParams.has("q"),
    (route) => {
      const answer = answerSixty(route, path);
      answering.add(answer);
      return answer.finally(() => {
        answering.delete(answer);
      });
    },
  );
  return {
    /** Waits for every answer the route has begun: a test's last step. */
    settled: async () => {
      while (answering.size > 0) await Promise.allSettled([...answering]);
    },
  };
}

/** Answers one request for a list of members from the real one, padded to 60. */
async function answerSixty(route: Route, path: string) {
  const url = new URL(route.request().url());
  const real = await route.fetch({ url: `${url.origin}${path}?limit=100` });
  const body = (await real.json()) as {
    members: { account: { id: string; displayName: string; email: string | null } }[];
  };
  const first = body.members[0];
  if (!first) throw new Error("No member to copy");
  const all = [
    ...body.members,
    ...Array.from({ length: 58 }, (_, i) => {
      const n = String(i + 1).padStart(2, "0");
      return {
        ...first,
        role: "member",
        account: {
          id: `00000000-0000-4000-9000-0000000000${n}`,
          displayName: `Member ${n}`,
          email: `member${n}@contoso.example`,
          username: null,
        },
      };
    }),
  ];
  const limit = Number(url.searchParams.get("limit") ?? 25);
  const from = Number(/^e2e(\d+)$/.exec(url.searchParams.get("cursor") ?? "")?.[1] ?? 0);
  const to = Math.min(all.length, from + limit);
  const countOnly = url.searchParams.get("countOnly") === "true";
  await route.fulfill({
    json: {
      members: countOnly ? [] : all.slice(from, to),
      total: all.length,
      nextCursor: !countOnly && to < all.length ? `e2e${String(to)}` : null,
      closeMatches: false,
    },
  });
}

test.describe("the Members list", () => {
  test("opens with 25, fetches the next 25 ahead, and Show 25 more shows them at once", async ({
    page,
    browser,
  }) => {
    const org = await membersOrg(page, browser);
    const sixty = await sixtyMembers(page, `/api/v1/orgs/${org.slug}/members`);
    await page.setViewportSize({ width: 1280, height: 700 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isMemberList(org.slug)(r)) asked.push(new URL(r.url()));
    });
    await orgTab(page, "Members").click();
    await expect(memberRows(page)).toHaveCount(25);
    await expect(status(page)).toHaveText("60 members");
    await expect(page.getByRole("tab", { name: "Members, 60", exact: true })).toBeVisible();
    await expect(shownLine(page)).toHaveText("Showing 25 of 60");
    // One request opens it.
    expect(asked.map((u) => u.search)).toEqual(["?limit=25"]);

    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await expect.poll(() => asked.filter((u) => u.searchParams.has("cursor")).length).toBe(1);
    await more.click();
    await expect(memberRows(page)).toHaveCount(50);
    await expect(shownLine(page)).toHaveText("Showing 50 of 60");
    await expect(memberRows(page).nth(25).getByRole("link").first()).toBeFocused();
    await expect(page.getByRole("status").filter({ hasText: /more members shown/ })).toHaveText(
      "25 more members shown. Showing 50 of 60.",
    );

    // Rows at a time is the member directory's own.
    const control = page.getByRole("combobox", { name: "Rows at a time" });
    await control.focus();
    await control.selectOption("50");
    await expect(memberRows(page)).toHaveCount(50);
    await expect(control).toBeFocused();
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:members"))).toBe("50");
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:teams"))).toBeNull();
    await control.selectOption("25");
    await expect(memberRows(page)).toHaveCount(25);
    await expect(shownLine(page)).toHaveText("Showing 25 of 60");
    expect(await page.evaluate(() => localStorage.length)).toBe(0);
    await sixty.settled();
  });

  test("searches on the server: ranked, marked, accents folded, close matches, and nothing", async ({
    page,
    browser,
  }) => {
    const org = await membersOrg(page, browser);
    await page.setViewportSize({ width: 1280, height: 900 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isMemberList(org.slug)(r)) asked.push(new URL(r.url()));
    });
    await orgTab(page, "Members").click();
    const main = page.getByRole("main");
    await expect(status(page)).toHaveText("2 members");
    const search = main.getByRole("searchbox", { name: "Search members" });
    await expect(main.getByRole("search", { name: "Search members" })).toBeVisible();

    // By email, on the server, and marked where it matched.
    await search.fill("FABRIKAM");
    await expect(page).toHaveURL(/[?&]q=FABRIKAM(&|$)/);
    await expect(status(page)).toHaveText("1 of 2 members · “FABRIKAM”");
    await expect(memberRows(page).getByRole("link")).toHaveText(["Dana Invitee"]);
    expect(asked.some((u) => u.searchParams.get("q") === "FABRIKAM")).toBe(true);
    const mark = memberRows(page).locator("mark");
    // As the address has it: Dana@Fabrikam.example.
    await expect(mark).toHaveText(/^fabrikam$/i);
    expect(await mark.evaluate((m) => getComputedStyle(m).fontWeight)).toBe("600");
    // The tab counts the whole directory.
    await expect(page.getByRole("tab", { name: "Members, 2", exact: true })).toBeVisible();
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Accents and case are ignored, and words match in any order.
    await search.fill("INVITÉE dana");
    await expect(status(page)).toHaveText("1 of 2 members · “INVITÉE dana”");
    await expect(memberRows(page).getByRole("link")).toHaveText(["Dana Invitee"]);

    // A letter wrong: nothing matches, so the closest, said to be close, not
    // marked, counted or paged.
    await search.fill("operater");
    await expect(
      main.getByText("Nothing matches “operater” exactly. These are close."),
    ).toBeVisible();
    await expect(status(page)).toHaveText("0 of 2 members · “operater” · showing the closest");
    await expect(memberRows(page).getByRole("link")).toHaveText(["Avery Operator"]);
    await expect(main.locator("mark")).toHaveCount(0);
    await expect(shownLine(page)).toHaveCount(0);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Nothing near: say so, and Clear search brings the list back.
    await search.fill("qzxwvk");
    await expect(main.getByText("No member matches “qzxwvk”")).toBeVisible();
    await expect(status(page)).toHaveText("0 of 2 members · “qzxwvk”");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    await main.locator("button", { hasText: "Clear search" }).click();
    await expect(status(page)).toHaveText("2 members");
    await expect(search).toHaveValue("");
    await expect(page).not.toHaveURL(/[?&]q=/);
  });

  test("fits a phone: no sideways scroll, the role and last sign-in under the name, and the foot stacks", async ({
    page,
    browser,
  }) => {
    const org = await membersOrg(page, browser);
    const sixty = await sixtyMembers(page, `/api/v1/orgs/${org.slug}/members`);
    await page.setViewportSize({ width: 390, height: 844 });
    const menu = page.getByRole("button", { name: "Open navigation" });
    if (await menu.isVisible()) await menu.click();
    await orgTab(page, "Members").click();
    await expect(memberRows(page)).toHaveCount(25);
    const table = page.getByRole("table", { name: "Members" });
    await expect(table.getByRole("columnheader", { name: "Role" })).toHaveCount(0);
    await expect(table.getByRole("columnheader", { name: "Last sign-in" })).toHaveCount(0);
    await expect(memberRows(page).filter({ hasText: "Avery Operator" })).toContainText(
      "Organization admin · Last sign-in",
    );
    await expect(memberRows(page).filter({ hasText: "Dana Invitee" })).toContainText(
      "Member · Last sign-in",
    );
    expect(await noSidewaysScroll(page)).toBe(true);

    // The search box is the full width.
    const box = await page.getByRole("searchbox", { name: "Search members" }).boundingBox();
    const main = await page.getByRole("main").boundingBox();
    if (!box || !main) throw new Error("the search box isn't laid out");
    expect(box.width).toBeGreaterThan(main.width - 64);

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
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Searching keeps it so.
    await page.getByRole("searchbox", { name: "Search members" }).fill("dana");
    // Answered, and counted: the rows narrow in the browser before the
    // server answers, and the whole directory is counted as the search begins.
    await expect(status(page)).toHaveText("1 of 60 members · “dana”");
    await expect(memberRows(page)).toHaveCount(1);
    expect(await noSidewaysScroll(page)).toBe(true);
    await page.setViewportSize({ width: 320, height: 700 });
    expect(await noSidewaysScroll(page)).toBe(true);
    await sixty.settled();
  });

  test("Back comes to every row shown, and the window where it was, without asking; once uncached, the first page at the top", async ({
    page,
    browser,
  }) => {
    const org = await membersOrg(page, browser);
    const sixty = await sixtyMembers(page, `/api/v1/orgs/${org.slug}/members`);
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.clock.install();
    await page.goto(`/o/${org.slug}`);
    const list = new RegExp(`/o/${org.slug}/members$`);
    const asked: string[] = [];
    page.on("request", (r) => {
      if (isMemberList(org.slug)(r)) asked.push(r.url());
    });
    await orgTab(page, "Members").click();
    await expect(memberRows(page)).toHaveCount(25);
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await more.click();
    await expect(memberRows(page)).toHaveCount(50);
    // Dana, a real member, so her page opens.
    const target = page.getByRole("main").getByRole("link", { name: "Dana Invitee", exact: true });
    await page
      .getByRole("main")
      .getByRole("link", { name: "Member 40", exact: true })
      .scrollIntoViewIfNeeded();
    const y = await scrollY(page);
    expect(y).toBeGreaterThan(0);

    // Leave by the sidebar, as the window stays where it is.
    await orgTab(page, "Teams").click();
    await expect(page.getByRole("heading", { level: 1, name: "Teams" })).toBeVisible();
    const before = asked.length;
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(memberRows(page)).toHaveCount(50);
    await expect.poll(() => scrollY(page)).toBe(y);
    // Under a minute old, nothing is asked.
    expect(asked.slice(before)).toEqual([]);

    // Once the cache has let it go, the first page, at the top.
    await target.scrollIntoViewIfNeeded();
    await target.click();
    await expect(page.getByRole("heading", { level: 1, name: "Dana Invitee" })).toBeVisible();
    await page.clock.fastForward("31:00");
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(memberRows(page)).toHaveCount(25);
    await expect.poll(() => scrollY(page)).toBe(0);
    await sixty.settled();
  });
});

/** Whether a request is for a Team's member list's rows, rather than its count. */
const isTeamMemberList = (api: string) => (r: Request) => {
  const url = new URL(r.url());
  return url.pathname === `${api}/members` && url.searchParams.get("countOnly") !== "true";
};

const teamMemberRows = (page: Page) =>
  page.getByRole("table", { name: "Members of Payments" }).locator(":scope > tbody > tr");

/**
 * Signs in as Avery, an Organization admin of a new Organization, whose
 * Team Payments has Avery as its Team owner and Dana Invitee as a Team
 * member. Returns the Team's page and its API path.
 */
async function teamMembersOrg(page: Page, browser: Parameters<typeof inviteDana>[1]) {
  const org = unique("E2E Team Members");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const headers = await csrf(page);
  const api = `/api/v1/orgs/${org.slug}`;
  const created = await page.request.post(`${api}/teams`, {
    headers,
    data: { name: "Payments" },
  });
  expect(created.status()).toBe(201);
  const { id } = (await created.json()) as { id: string };
  const found = await page.request.get(`${api}/member-search?q=dana`);
  const { accounts } = (await found.json()) as { accounts: { id: string }[] };
  const added = await page.request.post(`${api}/teams/${id}/members`, {
    headers,
    data: { accountId: accounts[0]?.id, role: "member" },
  });
  expect(added.status()).toBe(201);
  return { org, path: `/o/${org.slug}/teams/${id}`, api: `${api}/teams/${id}` };
}

test.describe("a Team's Members tab", () => {
  test("opens with 25, Team owners first, fetches the next 25 ahead, and Show 25 more shows them at once", async ({
    page,
    browser,
  }) => {
    const team = await teamMembersOrg(page, browser);
    const sixty = await sixtyMembers(page, `${team.api}/members`);
    await page.setViewportSize({ width: 1280, height: 700 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isTeamMemberList(team.api)(r)) asked.push(new URL(r.url()));
    });
    await page.goto(team.path);
    await expect(teamMemberRows(page)).toHaveCount(25);
    await expect(status(page)).toHaveText("60 members");
    await expect(page.getByRole("tab", { name: "Members, 60", exact: true })).toBeVisible();
    await expect(shownLine(page)).toHaveText("Showing 25 of 60");
    // One request opens it.
    expect(asked.map((u) => u.search)).toEqual(["?limit=25"]);
    // The Team owner first, marked as you.
    await expect(teamMemberRows(page).first()).toContainText("Avery Operator You");
    await expect(teamMemberRows(page).first()).toContainText("Team owner");

    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await expect.poll(() => asked.filter((u) => u.searchParams.has("cursor")).length).toBe(1);
    await more.click();
    await expect(teamMemberRows(page)).toHaveCount(50);
    await expect(shownLine(page)).toHaveText("Showing 50 of 60");
    // The rows have no link, so the first new one takes focus itself.
    await expect(teamMemberRows(page).nth(25)).toBeFocused();
    await expect(page.getByRole("status").filter({ hasText: /more members shown/ })).toHaveText(
      "25 more members shown. Showing 50 of 60.",
    );

    // Rows at a time is every Team's Members tab's own.
    const control = page.getByRole("combobox", { name: "Rows at a time" });
    await control.focus();
    await control.selectOption("50");
    await expect(teamMemberRows(page)).toHaveCount(50);
    await expect(control).toBeFocused();
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:team-members"))).toBe("50");
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:members"))).toBeNull();
    await control.selectOption("25");
    await expect(teamMemberRows(page)).toHaveCount(25);
    expect(await page.evaluate(() => localStorage.length)).toBe(0);
    await sixty.settled();
  });

  test("searches on the server: marked, accents folded, close matches, and nothing", async ({
    page,
    browser,
  }) => {
    const team = await teamMembersOrg(page, browser);
    await page.setViewportSize({ width: 1280, height: 900 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isTeamMemberList(team.api)(r)) asked.push(new URL(r.url()));
    });
    await page.goto(team.path);
    const main = page.getByRole("main");
    await expect(status(page)).toHaveText("2 members");
    const search = main.getByRole("searchbox", { name: "Search this Team’s members" });
    await expect(main.getByRole("search", { name: "Search this Team’s members" })).toBeVisible();

    // By email, on the server, and marked where it matched.
    await search.fill("FABRIKAM");
    await expect(page).toHaveURL(/[?&]q=FABRIKAM(&|$)/);
    await expect(status(page)).toHaveText("1 of 2 members · “FABRIKAM”");
    await expect(teamMemberRows(page)).toHaveCount(1);
    await expect(teamMemberRows(page)).toContainText("Dana Invitee");
    expect(asked.some((u) => u.searchParams.get("q") === "FABRIKAM")).toBe(true);
    await expect(teamMemberRows(page).locator("mark")).toHaveText(/^fabrikam$/i);
    // The tab counts the whole Team.
    await expect(page.getByRole("tab", { name: "Members, 2", exact: true })).toBeVisible();
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Accents and case are ignored, and words match in any order.
    await search.fill("INVITÉE dana");
    await expect(status(page)).toHaveText("1 of 2 members · “INVITÉE dana”");

    // A letter wrong: the closest, said to be close, not marked or paged.
    await search.fill("operater");
    await expect(
      main.getByText("Nothing matches “operater” exactly. These are close."),
    ).toBeVisible();
    await expect(status(page)).toHaveText("0 of 2 members · “operater” · showing the closest");
    await expect(teamMemberRows(page)).toHaveCount(1);
    await expect(teamMemberRows(page)).toContainText("Avery Operator");
    await expect(main.locator("mark")).toHaveCount(0);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Nothing near: say so, and Clear search brings the list back.
    await search.fill("qzxwvk");
    await expect(main.getByText("No member matches “qzxwvk”")).toBeVisible();
    await main.locator("button", { hasText: "Clear search" }).click();
    await expect(status(page)).toHaveText("2 members");
    await expect(search).toHaveValue("");
    await expect(page).not.toHaveURL(/[?&]q=/);
  });

  test("fits a phone: no sideways scroll, the Team role under the name, and Leave Team… in the header", async ({
    page,
    browser,
  }) => {
    const team = await teamMembersOrg(page, browser);
    const sixty = await sixtyMembers(page, `${team.api}/members`);
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(team.path);
    await expect(teamMemberRows(page)).toHaveCount(25);
    const table = page.getByRole("table", { name: "Members of Payments" });
    await expect(table.getByRole("columnheader", { name: "Team role" })).toHaveCount(0);
    await expect(table.getByRole("columnheader", { name: "Last sign-in" })).toHaveCount(0);
    const dana = teamMemberRows(page).filter({ hasText: "Dana Invitee" });
    await expect(dana).toContainText("Team member · Last sign-in");
    // The row keeps only its ⋯.
    await expect(dana.getByRole("button", { name: "Make Team owner: Dana Invitee" })).toHaveCount(
      0,
    );
    await expect(dana.getByRole("button", { name: "More actions for Dana Invitee" })).toBeVisible();
    expect(await noSidewaysScroll(page)).toBe(true);
    // The header's group, Leave Team… after the primary, fits.
    await expect(
      page.locator("main > header").getByRole("button", { name: "Leave Team…" }),
    ).toBeInViewport();
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await page.getByRole("searchbox", { name: "Search this Team’s members" }).fill("dana");
    await expect(status(page)).toHaveText("1 of 60 members · “dana”");
    expect(await noSidewaysScroll(page)).toBe(true);
    await page.setViewportSize({ width: 320, height: 700 });
    expect(await noSidewaysScroll(page)).toBe(true);
    await sixty.settled();
  });

  test("Back comes to every row shown, and the window where it was, without asking; once uncached, the first page at the top", async ({
    page,
    browser,
  }) => {
    const team = await teamMembersOrg(page, browser);
    const sixty = await sixtyMembers(page, `${team.api}/members`);
    await page.setViewportSize({ width: 1280, height: 600 });
    await page.clock.install();
    await page.goto(`/o/${team.org.slug}`);
    const list = new RegExp(`${team.path}$`);
    const asked: string[] = [];
    page.on("request", (r) => {
      if (isTeamMemberList(team.api)(r)) asked.push(r.url());
    });
    await orgTab(page, "Teams").click();
    await page.getByRole("main").getByRole("link", { name: "Payments", exact: true }).click();
    await expect(teamMemberRows(page)).toHaveCount(25);
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await more.click();
    await expect(teamMemberRows(page)).toHaveCount(50);
    await teamMemberRows(page).filter({ hasText: "Member 40" }).scrollIntoViewIfNeeded();
    const y = await scrollY(page);
    expect(y).toBeGreaterThan(0);

    // Leave by the sidebar, as the window stays where it is.
    await orgTab(page, "Teams").click();
    await expect(page.getByRole("heading", { level: 1, name: "Teams" })).toBeVisible();
    const before = asked.length;
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(teamMemberRows(page)).toHaveCount(50);
    await expect.poll(() => scrollY(page)).toBe(y);
    // Under a minute old, nothing is asked.
    expect(asked.slice(before)).toEqual([]);

    // Once the cache has let it go, the first page, at the top.
    await orgTab(page, "Teams").click();
    await expect(page.getByRole("heading", { level: 1, name: "Teams" })).toBeVisible();
    await page.clock.fastForward("31:00");
    await page.goBack();
    await expect(page).toHaveURL(list);
    await expect(teamMemberRows(page)).toHaveCount(25);
    await expect.poll(() => scrollY(page)).toBe(0);
    await sixty.settled();
  });
});

/** Whether a request is for one of Requests' lists, rather than its counts. */
const isRequestList = (slug: string) => (r: Request) =>
  new URL(r.url()).pathname === `/api/v1/orgs/${slug}/requests`;

const requestRows = (page: Page, name: string) =>
  page.getByRole("table", { name }).locator(":scope > tbody > tr");

/**
 * Signs in as Avery, an Organization admin of a new Organization with two
 * Teams, Payments Platform and Mobile Pay, that Dana Invitee asked to join:
 * the first is pending, and Avery denied the second.
 */
async function requestsOrg(page: Page, browser: Parameters<typeof inviteDana>[1]) {
  const org = await membersOrg(page, browser);
  const headers = await csrf(page);
  const teams: Record<string, string> = {};
  for (const name of ["Payments Platform", "Mobile Pay"]) {
    const res = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name },
    });
    expect(res.status()).toBe(201);
    teams[name] = ((await res.json()) as { id: string }).id;
  }
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  const danaHeaders = await csrf(dana);
  const asked: Record<string, string> = {};
  for (const [name, id] of Object.entries(teams)) {
    const res = await dana.request.post(
      `/api/v1/orgs/${org.slug}/teams/${id}/membership-requests`,
      {
        headers: danaHeaders,
        data: {},
      },
    );
    expect(res.status()).toBe(201);
    asked[name] = ((await res.json()) as { id: string }).id;
  }
  await danaContext.close();
  const denied = await page.request.post(
    `/api/v1/orgs/${org.slug}/membership-requests/${asked["Mobile Pay"] ?? ""}/deny`,
    { headers, data: { reason: "Not this quarter." } },
  );
  expect(denied.status()).toBe(200);
  // Afresh, so the sidebar counts them.
  await page.goto(`/o/${org.slug}`);
  return org;
}

/**
 * Gives the Decided tab 129 more decided requests, Person 001 to Person
 * 129, after its real one, as the API pages them, and counts them in the
 * tab's count: an Organization this test makes can't submit 130, as each
 * member may submit 10 an hour. A search goes to the API itself. Counting
 * and paging on the server, past 100 of each kind, are the Go tests'
 * (TestRequestsCountTrueAtScale); this is the page's.
 */
async function decidedPadded(page: Page, slug: string) {
  const list = `/api/v1/orgs/${slug}/requests`;
  await page.route(
    (url) =>
      url.pathname === list &&
      url.searchParams.get("tab") === "decided" &&
      !url.searchParams.has("q"),
    async (route) => {
      const url = new URL(route.request().url());
      const real = await route.fetch({ url: `${url.origin}${list}?tab=decided&limit=100` });
      const body = (await real.json()) as {
        requests: { kind: string; membershipRequest?: Record<string, unknown> }[];
      };
      const first = body.requests[0];
      if (!first?.membershipRequest) throw new Error("No decided request to copy");
      const all = [
        ...body.requests,
        ...Array.from({ length: 129 }, (_, i) => {
          const n = String(i + 1).padStart(3, "0");
          return {
            ...first,
            membershipRequest: {
              ...first.membershipRequest,
              id: `00000000-0000-4000-9000-000000000${n}`,
              requestedBy: {
                id: `00000000-0000-4000-a000-000000000${n}`,
                displayName: `Person ${n}`,
              },
              decidedAt: new Date(Date.parse("2026-01-01T00:00:00Z") - i * 60_000).toISOString(),
            },
          };
        }),
      ];
      const limit = Number(url.searchParams.get("limit") ?? 25);
      const from = Number(/^e2e(\d+)$/.exec(url.searchParams.get("cursor") ?? "")?.[1] ?? 0);
      const to = Math.min(all.length, from + limit);
      await route.fulfill({
        json: {
          requests: all.slice(from, to),
          total: all.length,
          nextCursor: to < all.length ? `e2e${String(to)}` : null,
          closeMatches: false,
        },
      });
    },
  );
  await page.route(
    (url) => url.pathname === `${list}/counts` && !url.searchParams.has("q"),
    async (route) => {
      const real = await route.fetch();
      const counts = (await real.json()) as { decided: number };
      await route.fulfill({ json: { ...counts, decided: counts.decided + 129 } });
    },
  );
}

test.describe("Requests", () => {
  test("counts every tab truly, opens with 25, and reaches the last of 130 decided", async ({
    page,
    browser,
  }) => {
    test.setTimeout(90_000);
    const org = await requestsOrg(page, browser);
    await decidedPadded(page, org.slug);
    await page.setViewportSize({ width: 1280, height: 700 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isRequestList(org.slug)(r)) asked.push(new URL(r.url()));
    });
    await orgTab(page, "Requests, 1 to decide").click();
    await expect(page.getByRole("tab", { name: "To decide, 1", exact: true })).toBeVisible();
    await expect(page.getByRole("tab", { name: "Decided, 130", exact: true })).toBeVisible();
    await page.getByRole("tab", { name: "Decided, 130", exact: true }).click();
    const rows = requestRows(page, "Decided requests");
    await expect(rows).toHaveCount(25);
    await expect(status(page)).toHaveText("130 requests");
    await expect(shownLine(page)).toHaveText("Showing 25 of 130");
    await expect(rows.first()).toContainText(/Dana Invitee.*Mobile Pay.*Denied/);

    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();
    await expect
      .poll(
        () =>
          asked.filter(
            (u) => u.searchParams.get("tab") === "decided" && u.searchParams.has("cursor"),
          ).length,
      )
      .toBe(1);
    await more.click();
    await expect(rows).toHaveCount(50);

    // Rows at a time is Requests' own, and the last request can be reached.
    const control = page.getByRole("combobox", { name: "Rows at a time" });
    await control.selectOption("100");
    await expect(rows).toHaveCount(100);
    expect(await page.evaluate(() => localStorage.getItem("lookout-rows:requests"))).toBe("100");
    await page.getByRole("button", { name: "Show 30 more" }).click();
    await expect(rows).toHaveCount(130);
    await expect(rows.last()).toContainText("Person 129");
    await expect(shownLine(page)).toHaveText("Showing all 130");
    await control.selectOption("25");
    await expect(rows).toHaveCount(25);
    expect(await page.evaluate(() => localStorage.length)).toBe(0);
  });

  test("searches who asked, the Team and the app registration on the server, on every tab, and fits a phone", async ({
    page,
    browser,
  }) => {
    test.setTimeout(90_000);
    const org = await requestsOrg(page, browser);
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(`/o/${org.slug}/requests`);
    await expect(requestRows(page, "Requests to decide")).toHaveCount(1);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    const box = page.getByRole("searchbox", { name: "Search requests" });
    await box.fill("mobile");
    await expect(page).toHaveURL(/[?&]q=mobile/);
    await expect(page.getByText("No request matches “mobile”")).toBeVisible();
    await expect(page.getByRole("tab", { name: "To decide, 0", exact: true })).toBeVisible();
    // The search stays as another tab opens, and finds the decided one.
    await page.getByRole("tab", { name: "Decided, 1", exact: true }).click();
    await expect(page).toHaveURL(/tab=decided.*q=mobile|q=mobile.*tab=decided/);
    const decided = requestRows(page, "Decided requests");
    await expect(decided).toHaveCount(1);
    await expect(status(page)).toHaveText("1 of 1 request · “mobile”");
    await expect(decided.first().locator("mark")).toHaveText("Mobile");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    // Words in any order, by who asked and the Team.
    await box.fill("payments dana");
    await page.getByRole("tab", { name: /^To decide/ }).click();
    await expect(requestRows(page, "Requests to decide")).toHaveCount(1);
    await expect(status(page)).toHaveText("1 of 1 request · “payments dana”");

    for (const width of [390, 320]) {
      await page.setViewportSize({ width, height: 800 });
      await expect(requestRows(page, "Requests to decide")).toHaveCount(1);
      // Once the table has measured its new width and stacked its columns.
      await expect.poll(() => noSidewaysScroll(page)).toBe(true);
    }
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });
});

/**
 * Signs in as Avery, an Organization admin of a new Organization, and
 * invites 30 people, person01@fabrikam.example to person29, and Jürgen
 * Müller, a minute apart as the API sends them. Each Invitation's email is
 * a delivery too, failed, as the Organization has no Mail connection.
 */
async function invitationsOrg(page: Page) {
  const org = unique("E2E Invitation List");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const emails = [
    ...Array.from(
      { length: 29 },
      (_, i) => `person${String(i + 1).padStart(2, "0")}@fabrikam.example`,
    ),
    "jürgen.müller@fabrikam.example",
  ];
  for (const email of emails) {
    const res = await page.request.post(`/api/v1/orgs/${org.slug}/invitations`, {
      headers,
      data: { email },
    });
    expect(res.status()).toBe(201);
  }
  return org;
}

const invitationRows = (page: Page) =>
  page.getByRole("table", { name: "Invitations" }).locator(":scope > tbody > tr");

test.describe("the Invitations tab", () => {
  test("opens with 25, newest first, counts those pending, and Show 5 more shows the rest", async ({
    page,
  }) => {
    const org = await invitationsOrg(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      const url = new URL(r.url());
      if (url.pathname === `/api/v1/orgs/${org.slug}/invitations`) asked.push(url);
    });
    await page.goto(`/o/${org.slug}/members?tab=invitations`);
    await expect(page.getByRole("tab", { name: "Invitations, 30 pending" })).toBeVisible();
    await expect(invitationRows(page)).toHaveCount(25);
    await expect(status(page)).toHaveText("30 Invitations");
    await expect(shownLine(page)).toHaveText("Showing 25 of 30");
    // Newest first: Jürgen was invited last.
    await expect(invitationRows(page).first()).toContainText("jürgen.müller@fabrikam.example");
    expect(asked[0]?.searchParams.get("limit")).toBe("25");

    await page.getByRole("button", { name: "Show 5 more" }).click();
    await expect(invitationRows(page)).toHaveCount(30);
    await expect(shownLine(page)).toHaveText("Showing all 30");
    // A row with no link takes focus itself.
    await expect(invitationRows(page).nth(25)).toBeFocused();
    await expect(invitationRows(page).last()).toContainText("person01@fabrikam.example");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });

  test("searches the email address on the server: marked, accents folded, and nothing, and fits a phone", async ({
    page,
  }) => {
    const org = await invitationsOrg(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/o/${org.slug}/members?tab=invitations`);
    await expect(invitationRows(page)).toHaveCount(25);

    const box = page.getByRole("searchbox", { name: "Search Invitations" });
    await box.fill("person07");
    await expect(page).toHaveURL(/tab=invitations&q=person07$/);
    await expect(invitationRows(page)).toHaveCount(1);
    await expect(status(page)).toHaveText("1 of 30 Invitations · “person07”");
    await expect(invitationRows(page).first().locator("mark")).toHaveText("person07");
    // The tab still counts every pending one.
    await expect(page.getByRole("tab", { name: "Invitations, 30 pending" })).toBeVisible();

    // "muller" finds Müller, folded on the server.
    await box.fill("muller");
    await expect(invitationRows(page)).toHaveCount(1);
    await expect(invitationRows(page).first()).toContainText("jürgen.müller@fabrikam.example");

    await box.fill("qzx");
    await expect(page.getByText("No Invitation matches “qzx”")).toBeVisible();
    // The empty state's, which goes with the message, beside the box's ✕.
    await page.getByText("Clear search", { exact: true }).click();
    await expect(box).toBeFocused();
    await expect(invitationRows(page)).toHaveCount(25);
    await expect(page).toHaveURL(/\?tab=invitations$/);

    for (const width of [390, 320]) {
      await page.setViewportSize({ width, height: 800 });
      await expect(invitationRows(page)).toHaveCount(25);
      // Once the table has measured its new width and stacked its columns.
      await expect.poll(() => noSidewaysScroll(page)).toBe(true);
      await expect(invitationRows(page).first()).toContainText("Invited by Avery Operator");
    }
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });
});

test.describe("the email deliveries", () => {
  test("open with 25, and Show 5 more shows the rest", async ({ page }) => {
    const org = await invitationsOrg(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    // The worker records each Invitation's email as it gets to it.
    await expect
      .poll(
        async () => {
          const res = await page.request.get(
            `/api/v1/orgs/${org.slug}/notification-deliveries?limit=1`,
          );
          return ((await res.json()) as { total: number }).total;
        },
        { timeout: 30_000 },
      )
      .toBe(30);
    await page.goto(`/o/${org.slug}/email/deliveries`);
    const rows = page
      .getByRole("table", { name: "Email deliveries" })
      .locator(":scope > tbody > tr");
    await expect(rows).toHaveCount(25);
    await expect(status(page)).toHaveText("30 emails");
    await expect(shownLine(page)).toHaveText("Showing 25 of 30");
    await page.getByRole("button", { name: "Show 5 more" }).click();
    await expect(rows).toHaveCount(30);
    await expect(shownLine(page)).toHaveText("Showing all 30");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });
});

test.describe("the unregistered vaults in use", () => {
  test("open with 25, the most used first, and Show 5 more shows the rest", async ({ page }) => {
    const org = unique("E2E Unregistered Vaults");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    await page.setViewportSize({ width: 1280, height: 800 });
    // An Organization this test makes has no Rotation bindings, which need
    // a synced Entra tenant, so its list is made: 30 vaults, as the API
    // pages them. Paging on the server is TestUnregisteredVaults'.
    const list = `/api/v1/orgs/${org.slug}/unregistered-vaults`;
    const all = Array.from({ length: 30 }, (_, i) => ({
      vaultUri: `https://kv-${String(i + 1).padStart(2, "0")}.vault.azure.net/`,
      registeredVault: null,
      connections: [],
      teams: [],
      bindings: 30 - i,
    }));
    await page.route(
      (url) => url.pathname === list,
      async (route) => {
        const url = new URL(route.request().url());
        const limit = Number(url.searchParams.get("limit") ?? 25);
        const from = Number(/^e2e(\d+)$/.exec(url.searchParams.get("cursor") ?? "")?.[1] ?? 0);
        const to = Math.min(all.length, from + limit);
        await route.fulfill({
          json: {
            vaults: all.slice(from, to),
            total: all.length,
            bindingsTotal: 465,
            nextCursor: to < all.length ? `e2e${String(to)}` : null,
          },
        });
      },
    );
    await page.goto(`/o/${org.slug}/key-vaults`);
    const rows = page
      .getByRole("table", { name: "Unregistered vaults" })
      .locator(":scope > tbody > tr");
    await expect(rows).toHaveCount(25);
    await expect(page.getByRole("status").filter({ hasText: /unregistered vaults/ })).toHaveText(
      "30 unregistered vaults · 465 Rotation bindings",
    );
    await expect(shownLine(page)).toHaveText("Showing 25 of 30");
    await page.getByRole("button", { name: "Show 5 more" }).click();
    await expect(rows).toHaveCount(30);
    await expect(rows.last()).toContainText("kv-30.vault.azure.net");
    await page.unrouteAll({ behavior: "wait" });
  });
});
