import { randomUUID } from "node:crypto";

import { expect, test, type Page, type Request } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { expectStacked } from "./stacked";
import { createOrganization, csrf, orgTab, registerFakeContoso, signIn, unique } from "./helpers";

// The foot under a list that pages (lists-at-scale.md §4.2, §4.4): how
// many are shown, Show more with the next page fetched ahead, and Rows at
// a time, on the audit log, whose entries are real, and on the master
// list, whose extra rows the test makes.

/** Signs in as an Organization admin of a new Organization with 60 Teams, so its audit log has 61 entries. */
async function auditOrg(page: Page) {
  const org = unique("E2E Foot");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  for (let i = 1; i <= 60; i++) {
    const res = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name: `Team ${String(i).padStart(2, "0")}` },
    });
    expect(res.status()).toBe(201);
  }
  return org;
}

const isAudit = (slug: string) => (r: Request) =>
  new URL(r.url()).pathname === `/api/v1/orgs/${slug}/audit`;

const auditRows = (page: Page) =>
  page.getByRole("table", { name: "Audit log" }).locator(":scope > tbody > tr");

/** The foot's visible line, how many are shown, and not its hidden status line. */
const shownLine = (page: Page) =>
  page.getByText(/^Showing /).and(page.locator(":not([role='status'])"));

test.describe("a list's foot", () => {
  test("the audit log opens with 25, fetches the next page ahead, and shows it at once", async ({
    page,
  }) => {
    const org = await auditOrg(page);
    await page.setViewportSize({ width: 1280, height: 600 });
    const asked: URL[] = [];
    page.on("request", (r) => {
      if (isAudit(org.slug)(r)) asked.push(new URL(r.url()));
    });
    await orgTab(page, "Audit log").click();
    await expect(auditRows(page)).toHaveCount(25);
    await expect(shownLine(page)).toHaveText("Showing 25, the newest");
    expect(asked[0]?.searchParams.get("limit")).toBe("25");

    // Once the foot is within a screen of the window, the next page comes.
    const ahead = page.waitForResponse(
      (r) => isAudit(org.slug)(r.request()) && new URL(r.url()).searchParams.has("cursor"),
    );
    const more = page.getByRole("button", { name: "Load 25 older" });
    await more.scrollIntoViewIfNeeded();
    await ahead;

    // So the press waits on nothing: the page after it is held, and the
    // rows are there anyway.
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    await page.route(
      (url) => url.pathname === `/api/v1/orgs/${org.slug}/audit` && url.searchParams.has("cursor"),
      async (route) => {
        await held;
        await route.continue();
      },
    );
    await more.click();
    await expect(auditRows(page)).toHaveCount(50);
    await expect(shownLine(page)).toHaveText("Showing 50, the newest");
    // Focus is on the first new row, where the button was.
    await expect(auditRows(page).nth(25).getByRole("link").first()).toBeFocused();
    await expect(page.getByRole("status").filter({ hasText: /older entries shown/ })).toHaveText(
      "25 older entries shown. Showing 50.",
    );
    release();
    await page.unrouteAll({ behavior: "wait" });

    // The last page names how many it adds, and then all are shown.
    await page.getByRole("button", { name: "Load 11 older" }).click();
    await expect(auditRows(page)).toHaveCount(61);
    await expect(shownLine(page)).toHaveText("Showing all 61");
    await expect(page.getByRole("button", { name: /^Load/ })).toHaveCount(0);

    // At 390px the table stacks, with the foot under it (#365).
    await page.setViewportSize({ width: 390, height: 844 });
    await expectStacked(
      page,
      page.getByRole("table", { name: "Audit log" }),
      auditRows(page).first(),
      "Audit log",
    );
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  });

  test("Rows at a time changes the rows, keeps focus, is remembered for that kind of table only, and 25 isn't stored", async ({
    page,
  }) => {
    const org = await auditOrg(page);
    await orgTab(page, "Audit log").click();
    await expect(auditRows(page)).toHaveCount(25);

    const control = page.getByRole("combobox", { name: "Rows at a time" });
    const fresh = page.waitForRequest(
      (r) =>
        isAudit(org.slug)(r) &&
        new URL(r.url()).searchParams.get("limit") === "50" &&
        !new URL(r.url()).searchParams.has("cursor"),
    );
    // As a press or the keyboard would, which selectOption doesn't.
    await control.focus();
    await control.selectOption("50");
    await fresh;
    await expect(auditRows(page)).toHaveCount(50);
    await expect(control).toBeFocused();
    await expect(shownLine(page)).toHaveText("Showing 50, the newest");
    expect(
      await page.evaluate(() =>
        Object.fromEntries(
          Array.from({ length: localStorage.length }, (_, i) => {
            const key = localStorage.key(i) ?? "";
            return [key, localStorage.getItem(key)];
          }),
        ),
      ),
    ).toEqual({
      "lookout-rows:audit": "50",
    });

    // Remembered in this browser.
    await page.reload();
    await expect(auditRows(page)).toHaveCount(50);
    await expect(control).toHaveValue("50");

    // Every Activity is the same kind of table; the master list isn't.
    const list = page.waitForRequest(
      (r) => new URL(r.url()).pathname === `/api/v1/orgs/${org.slug}/app-registrations`,
    );
    await orgTab(page, "App registrations").click();
    expect(new URL((await list).url()).searchParams.get("limit")).toBe("25");

    await orgTab(page, "Audit log").click();
    await page.getByRole("combobox", { name: "Rows at a time" }).selectOption("25");
    await expect(auditRows(page)).toHaveCount(25);
    expect(await page.evaluate(() => localStorage.length)).toBe(0);
  });

  test("the audit log still pages with storage blocked", async ({ page }) => {
    await auditOrg(page);
    await page.addInitScript(() => {
      for (const method of ["getItem", "setItem", "removeItem"] as const) {
        Storage.prototype[method] = () => {
          throw new DOMException("blocked", "SecurityError");
        };
      }
    });
    await page.reload();
    await orgTab(page, "Audit log").click();
    await expect(auditRows(page)).toHaveCount(25);
    await page.getByRole("combobox", { name: "Rows at a time" }).selectOption("100");
    await expect(auditRows(page)).toHaveCount(61);
  });

  test("the master list asks for 25, and its foot fits a phone and passes axe in both themes", async ({
    page,
  }) => {
    const org = unique("E2E Foot list");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    await registerFakeContoso(page, { tenantId: randomUUID(), displayName: `Contoso ${org.slug}` });
    await serveSixtyAppRegistrations(page, org.slug);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.reload();
    const table = page.getByRole("main").getByRole("table");
    await expect(table.locator(":scope > tbody > tr")).toHaveCount(25);
    await expect(shownLine(page)).toHaveText("Showing 25 of 60");
    const more = page.getByRole("button", { name: "Show 25 more" });
    await more.scrollIntoViewIfNeeded();

    // Three centred lines: the count, a full-width button, Rows at a time.
    const line = await shownLine(page).boundingBox();
    const button = await more.boundingBox();
    const control = await page.getByText("Rows at a time").boundingBox();
    const main = await page.getByRole("main").boundingBox();
    if (!line || !button || !control || !main) throw new Error("the foot isn't laid out");
    expect(line.y + line.height).toBeLessThanOrEqual(button.y);
    expect(button.y + button.height).toBeLessThanOrEqual(control.y);
    expect(button.width).toBeGreaterThan(main.width - 64);
    // The page doesn't scroll sideways.
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
    ).toBe(true);

    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    await page.setViewportSize({ width: 1280, height: 900 });
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    await page.unrouteAll({ behavior: "wait" });
  });
});

/**
 * Makes the master list 60 app registrations, copies of the Organization's
 * first, Contoso copy 01 to 60, served a page at a time as the API would:
 * the limit asked for, from the cursor, with the total.
 */
async function serveSixtyAppRegistrations(page: Page, slug: string) {
  await page.route(
    (url) =>
      url.pathname === `/api/v1/orgs/${slug}/app-registrations` &&
      url.searchParams.get("limit") !== "1",
    async (route) => {
      const url = new URL(route.request().url());
      const limit = Number(url.searchParams.get("limit") ?? "25");
      const from = Number(url.searchParams.get("cursor") ?? "0");
      url.searchParams.delete("cursor");
      url.searchParams.set("limit", "1");
      const response = await route.fetch({ url: url.toString() });
      const body = (await response.json()) as {
        appRegistrations: { id: string; displayName: string }[];
        nextCursor: string | null;
        total: number;
      };
      const template = body.appRegistrations[0];
      if (!template) throw new Error("the master list has no app registration to copy");
      const all = Array.from({ length: 60 }, (_, i) => ({
        ...template,
        id: `00000000-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
        displayName: `Contoso copy ${String(i + 1).padStart(2, "0")}`,
      }));
      const to = Math.min(all.length, from + limit);
      await route.fulfill({
        response,
        json: {
          ...body,
          appRegistrations: all.slice(from, to),
          nextCursor: to < all.length ? String(to) : null,
          total: all.length,
        },
      });
    },
  );
}
