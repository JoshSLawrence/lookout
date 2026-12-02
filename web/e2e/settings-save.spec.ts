import { expect, test, type Locator, type Page, type Request } from "@playwright/test";

import { randomUUID } from "node:crypto";

import { axeInEachTheme, axeViolations } from "./axe";
import { createOrganization, createTeam, csrf, orgTab, signIn, unique } from "./helpers";

// One way to save settings (docs/design/direction.md §3, Saving settings): a
// setting changes nothing until it's saved; a page, or a tab, has one save
// bar, there only while something isn't saved; leaving with changes unsaved
// asks first. Each form as its slice moves onto it (#388): Defaults first,
// then Notifications, a Team's Defaults tab and the Mail connection, a
// Team's Notifications tab, and Email › Extra addresses.

/** Signs in as an Organization admin of a new Organization, and opens its Defaults. */
async function openDefaults(page: Page) {
  const org = unique("E2E Save");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  // createOrganization opens the Overview in a page load of its own, and
  // the tests of Back twice need two entries before the form in the app:
  // Teams, then the Overview.
  await orgTab(page, "Teams").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/teams$`));
  await orgTab(page, "Overview").click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await orgTab(page, "Defaults").click();
  const form = page.getByRole("form", { name: "Organization defaults" });
  await expect(form.getByRole("textbox", { name: "Rotation threshold (days)" })).toHaveValue("30");
  await expect(form.getByRole("combobox", { name: "Organization time zone" })).toHaveValue("UTC");
  return { org, form, path: `/o/${org.slug}/defaults`, ...parts(page) };
}

/** The parts of the Defaults page the tests use. */
function parts(page: Page) {
  const form = page.getByRole("form", { name: "Organization defaults" });
  return {
    threshold: form.getByRole("textbox", { name: "Rotation threshold (days)" }),
    timeZone: form.getByRole("combobox", { name: "Organization time zone" }),
    handling: form.getByRole("combobox", { name: "Orphan handling" }),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.getByRole("status"),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

/** Records every request that changes something, from now on. */
function recordWrites(page: Page) {
  const writes: string[] = [];
  const onRequest = (request: Request) => {
    if (request.method() !== "GET" && request.url().includes("/api/")) {
      writes.push(`${request.method()} ${new URL(request.url()).pathname}`);
    }
  };
  page.on("request", onRequest);
  return writes;
}

test("nothing is sent until Save, which sends every change at once", async ({ page }) => {
  const { form, threshold, timeZone, handling, bar, status } = await openDefaults(page);
  const writes = recordWrites(page);
  await expect(bar).toHaveCount(0);

  await threshold.fill("25");
  await timeZone.selectOption("Europe/London");
  await handling.selectOption("report_only");
  await expect(bar).toContainText("3 unsaved changes");
  await expect(threshold).toHaveAccessibleName("Rotation threshold (days) not saved");

  // Reloading drops them: the browser asks first, and nothing was sent.
  page.once("dialog", (dialog) => {
    expect(dialog.type()).toBe("beforeunload");
    void dialog.accept();
  });
  await page.reload();
  await expect(threshold).toHaveValue("30");
  await expect(timeZone).toHaveValue("UTC");
  await expect(handling).toHaveValue("delete");
  await expect(bar).toHaveCount(0);
  expect(writes).toEqual([]);

  await threshold.fill("25");
  await timeZone.selectOption("Europe/London");
  await handling.selectOption("report_only");
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(status).toHaveText("Saved 3 changes.");
  await expect(bar).toContainText("Saved 3 changes.");
  expect([...writes].sort()).toEqual([
    expect.stringMatching(/^PUT .*\/defaults$/),
    expect.stringMatching(/^PUT .*\/orphan-handling$/),
    expect.stringMatching(/^PUT .*\/time-zone$/),
  ]);
  // It says so for 4 seconds, then goes.
  await expect(bar).toHaveCount(0, { timeout: 6000 });

  // Saved, a reload asks nothing, and shows the new values.
  await page.reload();
  await expect(threshold).toHaveValue("25");
  await expect(timeZone).toHaveValue("Europe/London");
  await expect(handling).toHaveValue("report_only");
  await expect(form.getByRole("region", { name: "Unsaved changes" })).toHaveCount(0);
});

test("Discard puts every setting back without asking, and a setting put back isn't a change", async ({
  page,
}) => {
  const { threshold, timeZone, handling, bar, status } = await openDefaults(page);
  const writes = recordWrites(page);

  await threshold.fill("25");
  await expect(bar).toContainText("1 unsaved change");
  await threshold.fill("30");
  await expect(bar).toHaveCount(0);

  await threshold.fill("25");
  await timeZone.selectOption("Europe/London");
  await handling.selectOption("report_only");
  await bar.getByRole("button", { name: "Discard" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(bar).toHaveCount(0);
  await expect(status).toHaveText("Discarded 3 changes.");
  await expect(threshold).toHaveValue("30");
  await expect(timeZone).toHaveValue("UTC");
  await expect(handling).toHaveValue("delete");
  expect(writes).toEqual([]);
});

test("a save that partly fails keeps what failed, and the next Save sends only that", async ({
  page,
}) => {
  const { threshold, timeZone, bar, status } = await openDefaults(page);
  await page.route("**/api/v1/orgs/*/time-zone", async (route) => {
    if (route.request().method() !== "PUT") return route.fallback();
    await route.fulfill({
      status: 503,
      json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
    });
  });
  await threshold.fill("25");
  await timeZone.selectOption("Europe/London");
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(bar.getByRole("alert")).toHaveText(
    "Saved 1 of 2 changes.The time zone didn’t save: Lookout couldn’t reach its database. Try again.",
  );
  await expect(timeZone).toHaveAccessibleName("Organization time zone not saved");
  await expect(timeZone).toHaveAccessibleDescription(/couldn’t reach its database/);
  await expect(threshold).toHaveAccessibleName("Rotation threshold (days)");
  await expect(bar).toContainText("1 unsaved change");

  await page.unroute("**/api/v1/orgs/*/time-zone");
  const writes = recordWrites(page);
  await bar.getByRole("button", { name: "Save" }).click();
  await expect(status).toHaveText("Saved 1 change.");
  expect(writes).toEqual([expect.stringMatching(/^PUT .*\/time-zone$/)]);
});

test("a reload of the Organization that fails keeps the page and its changes, with why under its title", async ({
  page,
}) => {
  const { org, threshold, bar, form } = await openDefaults(page);
  await threshold.fill("25");
  await expect(bar).toContainText("1 unsaved change");
  await page.route(`**/api/v1/orgs/${org.slug}`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({
      status: 503,
      json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
    });
  });
  // As the window regains focus, which reloads the Organization.
  await page.evaluate(() => {
    document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
  });
  const why = page.getByText("Lookout couldn’t reach its database. Try again.");
  // It's retried first, as a 503 may pass.
  await expect(why).toBeVisible({ timeout: 20_000 });
  await expect(why).toHaveCount(1);
  const main = page.getByRole("main");
  await expect(
    main.getByRole("alert").filter({ hasText: "couldn’t reach its database" }),
  ).toBeVisible();
  const placed = await why.evaluate((el) => {
    const h1 = document.querySelector("main h1");
    return {
      inMain: el.closest("main") !== null,
      afterTitle:
        h1 !== null && (h1.compareDocumentPosition(el) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0,
    };
  });
  expect(placed).toEqual({ inMain: true, afterTitle: true });
  await expect(threshold).toHaveValue("25");
  await expect(form).toBeVisible();
  for (const violation of await axeInEachTheme(page, {})) {
    expect(violation, "axe, with the Organization's error").toBeUndefined();
  }
  expect(await axeViolations(page, { rules: ["region"] }), "content outside a landmark").toEqual(
    [],
  );
});

test.describe("leaving with changes unsaved", () => {
  test("a link asks: Keep editing stays, Discard changes goes, and coming back shows what's saved", async ({
    page,
  }) => {
    const { org, path, threshold, bar, leave } = await openDefaults(page);
    await threshold.fill("25");

    await orgTab(page, "Teams").click();
    await expect(leave).toBeVisible();
    await expect(leave).toContainText(
      "You have 1 unsaved change on Organization defaults. If you leave, they’re discarded.",
    );
    await expect(leave.getByRole("button", { name: "Keep editing" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(threshold).toHaveValue("25");

    await orgTab(page, "Teams").click();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/teams$`));
    await orgTab(page, "Defaults").click();
    await expect(threshold).toHaveValue("30");
    await expect(bar).toHaveCount(0);
  });

  test("Save and leave saves, then goes; with a setting it can't save, it stays on it", async ({
    page,
  }) => {
    const { org, path, threshold, bar, leave } = await openDefaults(page);
    await threshold.fill("abc");
    await orgTab(page, "Teams").click();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(threshold).toBeFocused();
    await expect(bar.getByRole("alert")).toContainText(
      "1 setting needs fixing before this can save.",
    );

    await threshold.fill("25");
    await orgTab(page, "Teams").click();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/teams$`));
    await orgTab(page, "Defaults").click();
    await expect(threshold).toHaveValue("25");
  });

  test("Back and Forward ask; Keep editing leaves the history and the scroll as they were", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    const { org, path, threshold, handling, bar, leave } = await openDefaults(page);
    const teams = new RegExp(`/o/${org.slug}/teams$`);
    const defaults = new RegExp(`${path}$`);
    // Defaults, with Teams after it and the Overview before it.
    await orgTab(page, "Teams").click();
    await expect(page).toHaveURL(teams);
    await page.goBack();
    await expect(page).toHaveURL(defaults);
    const entries = await page.evaluate(() => window.history.length);

    await handling.selectOption("report_only");
    await handling.scrollIntoViewIfNeeded();
    const scrolled = await page.evaluate(() => window.scrollY);
    expect(scrolled).toBeGreaterThan(0);

    for (const [go, label] of [
      [() => page.goBack(), "Back"],
      [() => page.goForward(), "Forward"],
    ] as const) {
      await test.step(label, async () => {
        await go();
        await expect(leave).toBeVisible();
        await leave.getByRole("button", { name: "Keep editing" }).click();
        await expect(leave).toHaveCount(0);
        await expect(page).toHaveURL(defaults);
        await expect(handling).toHaveValue("report_only");
        expect(await page.evaluate(() => window.history.length)).toBe(entries);
        expect(await page.evaluate(() => window.scrollY)).toBe(scrolled);
      });
    }

    // Forward still goes where it did, once the changes are discarded.
    await page.goForward();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page).toHaveURL(teams);
    // And Back shows what's saved, never the draft.
    await page.goBack();
    await expect(page).toHaveURL(defaults);
    await expect(handling).toHaveValue("delete");
    await expect(threshold).toHaveValue("30");
    await expect(bar).toHaveCount(0);
    // Back again, clean, asks nothing.
    await page.goBack();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await expect(leave).toHaveCount(0);
  });

  /** The history entry the browser is on, as the router numbers it. */
  function entryIndex(page: Page) {
    return page.evaluate(
      () => (window.history.state as { __TSR_index?: number } | null)?.__TSR_index,
    );
  }

  /** Presses Back twice, the second time while the question is open. */
  async function backTwice(page: Page, leave: ReturnType<typeof parts>["leave"]) {
    await page.goBack();
    await expect(leave).toBeVisible();
    await page.goBack();
    // The browser has gone two entries back, under the question.
    await expect(leave).toBeVisible();
  }

  test("Back twice, then Keep editing, stays on the form's entry, with a Forward entry after it", async ({
    page,
  }) => {
    const { org, path, handling, leave } = await openDefaults(page);
    const defaults = new RegExp(`${path}$`);
    const teams = new RegExp(`/o/${org.slug}/teams$`);
    const overview = new RegExp(`/o/${org.slug}$`);
    await orgTab(page, "Teams").click();
    await expect(page).toHaveURL(teams);
    await page.goBack();
    await expect(page).toHaveURL(defaults);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    await handling.selectOption("report_only");

    await backTwice(page, leave);
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(leave).toHaveCount(0);
    await expect(page).toHaveURL(defaults);
    expect(await entryIndex(page)).toBe(at);
    expect(await page.evaluate(() => window.history.length)).toBe(entries);
    await expect(
      page.getByRole("heading", { level: 1, name: "Organization defaults" }),
    ).toBeVisible();
    await expect(handling).toHaveValue("report_only");

    // The next Back isn't swallowed: it asks, and then goes.
    await page.goBack();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page).toHaveURL(overview);
    await expect(page.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
    // Forward still goes where it did: Defaults, as saved, then Teams.
    await page.goForward();
    await expect(page).toHaveURL(defaults);
    await expect(handling).toHaveValue("delete");
    await page.goForward();
    await expect(page).toHaveURL(teams);
    await expect(page.getByRole("heading", { level: 1, name: "Teams" })).toBeVisible();
  });

  test("Back twice, then Keep editing, stays on the form's entry, with no Forward entry", async ({
    page,
  }) => {
    const { org, path, handling, leave } = await openDefaults(page);
    const defaults = new RegExp(`${path}$`);
    const at = await entryIndex(page);
    await handling.selectOption("report_only");

    await backTwice(page, leave);
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(defaults);
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");

    // The next Back isn't swallowed: it asks again.
    await page.goBack();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(defaults);
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");
    // And one more, to leave: it goes back one entry, to the Overview.
    await page.goBack();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await expect(page.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
  });

  test("Back twice, then Discard changes, goes where Back took the browser", async ({ page }) => {
    const { org, path, handling, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    await handling.selectOption("report_only");

    await backTwice(page, leave);
    await leave.getByRole("button", { name: "Discard changes" }).click();
    // Two entries back: Teams, from which openDefaults opened the Overview.
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/teams$`));
    await expect(page.getByRole("form", { name: "Organization defaults" })).toHaveCount(0);
    expect(await entryIndex(page)).toBe((at ?? 0) - 2);
    // Forward twice: Defaults, as saved.
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(handling).toHaveValue("delete");
  });

  /**
   * Holds each PUT of the Orphan handling until release, then sends it on,
   * or answers 503 with fail.
   */
  async function holdOrphanHandling(page: Page, { fail = false } = {}) {
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let puts = 0;
    await page.route("**/api/v1/orgs/*/orphan-handling", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      puts++;
      await held;
      if (fail) {
        await route.fulfill({
          status: 503,
          json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
        });
        return;
      }
      await route.continue();
    });
    return {
      release,
      get puts() {
        return puts;
      },
    };
  }

  /** Expects the browser and the page to agree they're on the Overview, one entry before at. */
  async function expectOnOverview(
    page: Page,
    org: { name: string; slug: string },
    at: number | undefined,
    entries: number,
  ) {
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
    await expect(page.getByRole("heading", { level: 1, name: org.name })).toBeVisible();
    await expect(page.getByRole("form", { name: "Organization defaults" })).toHaveCount(0);
    expect(await entryIndex(page)).toBe((at ?? 0) - 1);
    expect(await page.evaluate(() => window.history.length)).toBe(entries);
  }

  test("a link, then Back, then Discard changes: Back wins, and the URL and the page agree", async ({
    page,
  }) => {
    const { org, path, handling, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    await handling.selectOption("report_only");
    await orgTab(page, "Teams").click();
    await expect(leave).toBeVisible();
    await page.goBack();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expectOnOverview(page, org, at, entries);
    // Forward is Defaults, as saved, and Back the Overview again.
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(handling).toHaveValue("delete");
    expect(await entryIndex(page)).toBe(at);
    await page.goBack();
    await expectOnOverview(page, org, at, entries);
  });

  test("a link, then Back while Save and leave saves: it saves, Back wins, and the URL and the page agree", async ({
    page,
  }) => {
    const { org, path, handling, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page);
    await handling.selectOption("report_only");
    await orgTab(page, "Teams").click();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect.poll(() => put.puts).toBe(1);
    await page.goBack();
    put.release();
    await expectOnOverview(page, org, at, entries);
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(handling).toHaveValue("report_only");
    expect(await entryIndex(page)).toBe(at);
  });

  test("Back during a Save waits for it, and goes without asking once everything saved", async ({
    page,
  }) => {
    const { org, form, handling, bar, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page);
    await handling.selectOption("report_only");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saving 1 change…");
    await page.goBack();
    // Nothing asks about changes that are saving.
    await expect(form).toBeVisible();
    await expect(leave).toHaveCount(0);
    put.release();
    await expectOnOverview(page, org, at, entries);
    await expect(leave).toHaveCount(0);
    await page.goForward();
    await expect(handling).toHaveValue("report_only");
  });

  test("Back during a Save that fails asks once it has, and Keep editing stays with the change", async ({
    page,
  }) => {
    const { path, handling, bar, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page, { fail: true });
    await handling.selectOption("report_only");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saving 1 change…");
    await page.goBack();
    await expect(leave).toHaveCount(0);
    put.release();
    // It failed, so something is unsaved: now it asks.
    await expect(leave).toBeVisible();
    await expect(leave).toContainText("You have 1 unsaved change");
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    expect(await entryIndex(page)).toBe(at);
    expect(await page.evaluate(() => window.history.length)).toBe(entries);
    await expect(handling).toHaveValue("report_only");
    await expect(bar.getByRole("alert")).toContainText("Nothing was saved.");
  });

  test("P1: during a save from the bar, a link, then Back: Back wins once it saves", async ({
    page,
  }) => {
    const { org, path, handling, bar, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page);
    await handling.selectOption("report_only");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saving 1 change…");
    await orgTab(page, "Teams").click();
    await page.goBack();
    await expect(leave).toHaveCount(0);
    put.release();
    await expectOnOverview(page, org, at, entries);
    await expect(leave).toHaveCount(0);
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");
  });

  test("a link during a save, then Back once the PUT has answered: Back wins", async ({ page }) => {
    const { org, path, handling, bar, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page);
    await handling.selectOption("report_only");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saving 1 change…");
    await orgTab(page, "Teams").click();
    // The save's one reload, of the overrides, waits, so Back lands after
    // the PUT has answered and before the save has ended.
    let releaseReload = () => {};
    const reloadHeld = new Promise<void>((resolve) => {
      releaseReload = resolve;
    });
    let reloads = 0;
    await page.route("**/api/v1/orgs/*/defaults/overrides", async (route) => {
      reloads++;
      await reloadHeld;
      await route.continue();
    });
    put.release();
    await expect.poll(() => reloads).toBeGreaterThan(0);
    await page.goBack();
    await expect(leave).toHaveCount(0);
    releaseReload();
    await expectOnOverview(page, org, at, entries);
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");
  });

  test("P2 and P14: during a save, Back, then a link: Back wins; then Back twice and Keep editing return to the form", async ({
    page,
  }) => {
    const { org, path, handling, bar, leave } = await openDefaults(page);
    const defaults = new RegExp(`${path}$`);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    const put = await holdOrphanHandling(page);
    await handling.selectOption("report_only");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar).toContainText("Saving 1 change…");
    await page.goBack();
    // The browser is on the Overview's entry; the page still says Saving.
    await expect(bar).toContainText("Saving 1 change…");
    await orgTab(page, "Teams").click();
    put.release();
    await expectOnOverview(page, org, at, entries);
    await page.goForward();
    await expect(page).toHaveURL(defaults);
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");

    await test.step("P14: then Defaults again, Back twice, and Keep editing", async () => {
      await page.goBack();
      await expectOnOverview(page, org, at, entries);
      await orgTab(page, "Defaults").click();
      await expect(page).toHaveURL(defaults);
      expect(await entryIndex(page)).toBe(at);
      await handling.selectOption("delete");
      await page.goBack();
      await expect(leave).toBeVisible();
      await page.goBack();
      await expect(leave).toBeVisible();
      await leave.getByRole("button", { name: "Keep editing" }).click();
      await expect(leave).toHaveCount(0);
      await expect(page).toHaveURL(defaults);
      expect(await entryIndex(page)).toBe(at);
      await expect(
        page.getByRole("heading", { level: 1, name: "Organization defaults" }),
      ).toBeVisible();
      await expect(handling).toHaveValue("delete");
    });
  });

  /** Makes the page's history.go do nothing, as if the browser never got there; returns the undo. */
  async function breakHistoryGo(page: Page) {
    await page.evaluate(() => {
      const w = window as unknown as { realGo?: History["go"] };
      w.realGo = window.history.go.bind(window.history);
      window.history.go = () => undefined;
    });
    return () =>
      page.evaluate(() => {
        const w = window as unknown as { realGo?: History["go"] };
        if (w.realGo) window.history.go = w.realGo;
      });
  }

  test("if Keep editing can't bring the browser back, the question opens again, and Keep editing then can", async ({
    page,
  }) => {
    const { path, handling, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    await handling.selectOption("report_only");
    await page.goBack();
    await expect(leave).toBeVisible();
    const repair = await breakHistoryGo(page);
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(leave).toHaveCount(0);
    // After 2 seconds without getting back, it asks again, over the form,
    // whose changes are checked once the question has closed.
    await expect(leave).toBeVisible({ timeout: 5000 });
    await expect(leave).toContainText("You have 1 unsaved change");
    await repair();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    expect(await entryIndex(page)).toBe(at);
    await expect(handling).toHaveValue("report_only");
    // And the next Back asks, as it should.
    await page.goBack();
    await expect(leave).toBeVisible();
  });

  test("if Keep editing can't bring the browser back, Discard changes on the question again goes where the browser is", async ({
    page,
  }) => {
    const { org, handling, leave } = await openDefaults(page);
    const at = await entryIndex(page);
    const entries = await page.evaluate(() => window.history.length);
    await handling.selectOption("report_only");
    await page.goBack();
    await expect(leave).toBeVisible();
    await breakHistoryGo(page);
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(leave).toBeVisible({ timeout: 5000 });
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expectOnOverview(page, org, at, entries);
  });

  test("on a phone, closing the question asked from the drawer gives focus back to the setting", async ({
    page,
  }) => {
    const { path, threshold, leave } = await openDefaults(page);
    await page.setViewportSize({ width: 390, height: 760 });
    await threshold.fill("25");
    await page.getByRole("button", { name: "Open navigation" }).click();
    const drawer = page.getByRole("dialog", { name: "Navigation" });
    await drawer.getByRole("link", { name: "Teams" }).click();
    await expect(leave).toBeVisible();
    // The drawer closed under it, taking the link that had focus.
    await expect(drawer).toHaveCount(0);
    await page.keyboard.press("Escape");
    await expect(leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    await expect(threshold).toBeFocused();
  });

  test("Sign out asks before it ends the session", async ({ page }) => {
    const { threshold, leave } = await openDefaults(page);
    const writes = recordWrites(page);
    await threshold.fill("25");
    const signOut = async () => {
      await page.getByRole("button", { name: "Account menu" }).click();
      await page.getByRole("menuitem", { name: "Sign out" }).click();
    };
    await signOut();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
    await expect(threshold).toHaveValue("25");
    expect(writes).toEqual([]);

    await signOut();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();

    // It saved before the session ended.
    expect(writes).toEqual([
      expect.stringMatching(/^PUT .*\/defaults$/),
      expect.stringMatching(/^POST .*\/auth\/logout$/),
    ]);
  });
});

test("with the keyboard only: Tab reaches Discard, then Save, after the settings; Enter saves", async ({
  page,
}) => {
  const { form, threshold, handling, bar, status } = await openDefaults(page);
  await threshold.fill("25");
  await expect(threshold).toBeFocused();
  await handling.focus();
  await page.keyboard.press("Tab");
  await expect(bar.getByRole("button", { name: "Discard" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(bar.getByRole("button", { name: "Save" })).toBeFocused();

  const headsUp = form.getByRole("textbox", { name: "Heads-up offset (days)" });
  await headsUp.fill("45");
  await headsUp.press("Enter");
  await expect(status).toHaveText("Saved 2 changes.");
});

test.describe("the bar's place", () => {
  /**
   * Scrolls the window from top to bottom and, at each stop, measures the
   * window, the form, the top bar, the bar and the element with focus.
   */
  async function scrollThrough(page: Page, label = "Organization defaults") {
    return page.evaluate(async (name) => {
      const form = document.querySelector(`form[aria-label="${name}"]`);
      const header = document.querySelector("header");
      if (!form || !header) throw new Error("No form or top bar");
      const max = document.documentElement.scrollHeight - window.innerHeight;
      const stops: {
        y: number;
        form: { top: number; bottom: number };
        bar: { top: number; bottom: number } | null;
      }[] = [];
      for (let y = 0; ; y = Math.min(max, y + 37)) {
        window.scrollTo(0, y);
        await new Promise((r) => requestAnimationFrame(r));
        const bar = form.querySelector("[data-save-bar]")?.getBoundingClientRect();
        const f = form.getBoundingClientRect();
        stops.push({
          y,
          form: { top: f.top, bottom: f.bottom },
          bar: bar ? { top: bar.top, bottom: bar.bottom } : null,
        });
        if (y === max) break;
      }
      return {
        height: window.innerHeight,
        headerBottom: header.getBoundingClientRect().bottom,
        stops,
      };
    }, label);
  }

  /**
   * Checks the bar at each stop where any of the form is on screen: wholly
   * in the window, under the top bar and inside the form, while the form
   * runs at least the bar's height past both edges of what's visible. These
   * pages go on after the form, so its end, where the bar rests, scrolls
   * under the top bar, and the bar goes with it, as sticky does; at those
   * stops, and while only the form's first pixels show, some of it shows.
   */
  function expectInView({
    height,
    headerBottom,
    stops,
  }: Awaited<ReturnType<typeof scrollThrough>>) {
    let whole = 0;
    for (const { y, form, bar: b } of stops) {
      const formOnScreen = form.bottom > headerBottom && form.top < height;
      if (!formOnScreen) continue;
      expect(b, `the bar at ${String(y)}`).not.toBeNull();
      if (!b) continue;
      expect(b.bottom, `some of the bar at ${String(y)}`).toBeGreaterThan(headerBottom);
      expect(b.top, `some of the bar at ${String(y)}`).toBeLessThan(height);
      expect(b.bottom).toBeLessThanOrEqual(form.bottom + 0.5);
      const barHeight = b.bottom - b.top;
      if (form.bottom < headerBottom + barHeight || form.top > height - barHeight) continue;
      whole++;
      expect(b.top, `the bar's top at ${String(y)}`).toBeGreaterThanOrEqual(headerBottom);
      expect(b.bottom, `the bar's bottom at ${String(y)}`).toBeLessThanOrEqual(height);
    }
    expect(whole, "stops with the bar wholly in view").toBeGreaterThan(0);
  }

  /** Waits for the bar to finish arriving: it rises 8px as it does. */
  async function arrived(bar: Locator) {
    await expect(bar).toBeVisible();
    await bar.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
  }

  for (const width of [1280, 390]) {
    test(`stays in view on a Team's Defaults tab and on the Mail connection, at ${String(width)}px`, async ({
      page,
    }) => {
      const { form } = await openTeamDefaults(page);
      await page.setViewportSize({ width, height: 667 });
      await form.getByRole("textbox", { name: "Rotation threshold (days)" }).fill("25");
      await arrived(form.getByRole("region", { name: "Unsaved changes" }));
      const team = await scrollThrough(page, await formLabel(form));
      expectInView(team);
      // At the end of the page it rests at the form's end, under its last line.
      const last = await form
        .getByText("Not saved yet.")
        .evaluate((el) => el.getBoundingClientRect().bottom);
      const end = team.stops.at(-1)?.bar;
      expect(end).toBeDefined();
      expect(last).toBeLessThanOrEqual(end?.top ?? 0);

      await page.setViewportSize({ width: 1280, height: 800 });
      const mail = await openMail(page, { signedIn: true });
      await page.setViewportSize({ width, height: 667 });
      await mail.tenant.fill(randomUUID());
      await arrived(mail.bar);
      expectInView(await scrollThrough(page, "Mail connection"));
    });
  }

  for (const width of [1280, 390]) {
    test(`stays in view on a Team's Notifications tab, and covers no switch that has focus, at ${String(width)}px`, async ({
      page,
    }) => {
      // Signed in at the usual width, as the sidebar is a drawer on a phone.
      const t = await openTeamNotifications(page);
      await page.setViewportSize({ width, height: 667 });
      // A change at the top of the form.
      await t.often.selectOption("daily");
      await arrived(t.bar);
      const stops = await scrollThrough(page, await formLabel(t.form));
      expectInView(stops);
      // A change to the last address, at the end of the form: its switch
      // stays clear of the bar.
      const last = t.addressSwitch(t.b, "Needs attention");
      await last.scrollIntoViewIfNeeded();
      await last.click();
      await expect(t.bar).toContainText("2 unsaved changes");
      await expect(last).toBeFocused();
      const switchBox = await last.boundingBox();
      const barBox = await t.bar.boundingBox();
      expect((switchBox?.y ?? 0) + (switchBox?.height ?? 0)).toBeLessThanOrEqual(barBox?.y ?? 0);
      await expect(t.bar).toBeInViewport({ ratio: 1 });
      if (width === 390) {
        // One row on a phone: the count, Discard and Save.
        const rows = await t.bar.evaluate((el) =>
          [...el.querySelectorAll("p, button")].map((c) => {
            const r = c.getBoundingClientRect();
            return Math.round(r.top + r.height / 2);
          }),
        );
        expect(rows).toHaveLength(3);
        for (const middle of rows) expect(Math.abs(middle - (rows[0] ?? 0))).toBeLessThanOrEqual(2);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
      }
    });
  }

  for (const width of [1280, 390]) {
    test(`stays in view while any of a form taller than the window is on screen, at ${String(width)}px`, async ({
      page,
    }) => {
      // Signed in at the usual width, as the sidebar is a drawer on a phone.
      const { threshold, bar } = await openDefaults(page);
      await page.setViewportSize({ width, height: 560 });
      // A change at the top of the form.
      await threshold.fill("25");
      await expect(bar).toBeVisible();

      const { height, headerBottom, stops } = await scrollThrough(page);
      const formHeight = (stops[0]?.form.bottom ?? 0) - (stops[0]?.form.top ?? 0);
      expect(formHeight, "the form is taller than the window").toBeGreaterThan(height * 1.5);
      expect(stops.length).toBeGreaterThan(5);
      for (const { y, form, bar: b } of stops) {
        const formOnScreen = form.bottom > headerBottom && form.top < height;
        if (!formOnScreen) continue;
        expect(b, `the bar at ${String(y)}`).not.toBeNull();
        if (!b) continue;
        // Wholly in the window, under the top bar, and inside the form.
        expect(b.top, `the bar's top at ${String(y)}`).toBeGreaterThanOrEqual(headerBottom);
        expect(b.bottom, `the bar's bottom at ${String(y)}`).toBeLessThanOrEqual(height);
        expect(b.bottom).toBeLessThanOrEqual(form.bottom + 0.5);
      }
      // At the end of the page it rests at the form's end, under the last setting.
      const last = await page
        .getByRole("combobox", { name: "Orphan handling" })
        .evaluate((el) => el.getBoundingClientRect().bottom);
      const end = stops.at(-1)?.bar;
      expect(end).toBeDefined();
      expect(last).toBeLessThanOrEqual(end?.top ?? 0);
    });
  }

  test("never covers the setting that has focus", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 560 });
    const { threshold, bar } = await openDefaults(page);
    await threshold.fill("25");
    await expect(bar).toBeVisible();
    await page.evaluate(() => {
      window.scrollTo(0, 0);
    });
    await threshold.focus();
    // Tab through every setting down to the bar.
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press("Tab");
      const where = await page.evaluate(() => {
        const el = document.activeElement;
        const barEl = document.querySelector("[data-save-bar]");
        if (!el || !barEl || barEl.contains(el)) return null;
        const r = el.getBoundingClientRect();
        return { bottom: r.bottom, barTop: barEl.getBoundingClientRect().top, name: el.id };
      });
      if (where === null) break;
      expect(where.bottom, `focus on ${where.name}`).toBeLessThanOrEqual(where.barTop);
    }
    await expect(bar.getByRole("button", { name: "Discard" })).toBeFocused();
  });

  test("is one row on a phone, the count, Discard and Save", async ({ page }) => {
    const { threshold, bar } = await openDefaults(page);
    await page.setViewportSize({ width: 390, height: 760 });
    await threshold.fill("25");
    const rows = await bar.evaluate((el) =>
      [...el.querySelectorAll("p, button")].map((c) => {
        const r = c.getBoundingClientRect();
        return Math.round(r.top + r.height / 2);
      }),
    );
    expect(rows).toHaveLength(3);
    for (const middle of rows) expect(Math.abs(middle - (rows[0] ?? 0))).toBeLessThanOrEqual(2);
    // Each button is in reach of a thumb.
    for (const name of ["Discard", "Save"]) {
      const box = await bar.getByRole("button", { name }).boundingBox();
      expect(box?.height).toBeGreaterThanOrEqual(34);
    }
  });
});

/** The accessible name a form was given, as its aria-label. */
async function formLabel(form: Locator) {
  return (await form.getAttribute("aria-label")) ?? "";
}

/**
 * Signs in as an Organization admin of a new Organization, creates a Team,
 * which makes them its Team owner, and opens its Defaults tab.
 */
async function openTeamDefaults(page: Page) {
  const org = unique("E2E Team save");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const teamPath = await createTeam(page, team);
  await page.getByRole("tab", { name: "Defaults" }).click();
  const form = page.getByRole("form", { name: `Team defaults of ${team}` });
  await expect(form.getByRole("textbox", { name: "Rotation threshold (days)" })).toHaveValue("");
  return {
    org,
    team,
    teamPath,
    teamId: teamPath.split("/").at(-1) ?? "",
    form,
    threshold: form.getByRole("textbox", { name: "Rotation threshold (days)" }),
    lifetime: form.getByRole("combobox", { name: /^Lifetime/ }),
    deletion: form.getByRole("textbox", { name: /^Deletion-warning offset/ }),
    lockLifetime: form.getByRole("checkbox", { name: /^Lock the Lifetime/ }),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.getByRole("status"),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

test.describe("a Team's Defaults tab", () => {
  test("saves several settings with one Save, as one request; Discard sends nothing", async ({
    page,
  }) => {
    const { form, threshold, lifetime, deletion, lockLifetime, bar, status } =
      await openTeamDefaults(page);
    const writes = recordWrites(page);
    await expect(bar).toHaveCount(0);
    // No Save of its own in the card.
    await expect(form.getByRole("button", { name: /^Save/ })).toHaveCount(0);

    await threshold.fill("25");
    await lifetime.selectOption("365");
    await lockLifetime.check();
    await expect(bar).toContainText("3 unsaved changes");
    await bar.getByRole("button", { name: "Discard" }).click();
    await expect(status).toHaveText("Discarded 3 changes.");
    await expect(threshold).toHaveValue("");
    await expect(lockLifetime).not.toBeChecked();
    expect(writes).toEqual([]);

    await threshold.fill("25");
    await lifetime.selectOption("365");
    await deletion.fill("10");
    await lockLifetime.check();
    await expect(bar).toContainText("4 unsaved changes");
    for (const violation of await axeInEachTheme(page, {})) {
      expect(violation, "axe, with the bar").toBeUndefined();
    }
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(status).toHaveText("Saved 4 changes.");
    expect(writes).toEqual([expect.stringMatching(/^PUT .*\/teams\/[^/]+\/rotation-defaults$/)]);

    // Saved, a reload asks nothing, and shows them.
    await page.reload();
    await expect(threshold).toHaveValue("25");
    await expect(lifetime).toHaveValue("365");
    await expect(deletion).toHaveValue("10");
    await expect(lockLifetime).toBeChecked();
    await expect(form).toContainText("Last changed by Avery Operator");
  });

  test("a refusal goes under its setting, and the bar links to it; a failed save keeps the change", async ({
    page,
  }) => {
    const { lifetime, threshold, bar } = await openTeamDefaults(page);
    await page.route("**/api/v1/orgs/*/teams/*/rotation-defaults", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await route.fulfill({
        status: 422,
        json: {
          code: "invalid_team_defaults",
          message: "The Team defaults break a rule.",
          violations: [
            {
              field: "lifetimeDays",
              rule: "lifetime_policy_cap",
              message:
                "The app management policy of Entra tenant “Contoso” limits client secrets to 180 days (passwordLifetime), so a Lifetime of 365 days would be refused.",
            },
          ],
        },
      });
    });
    await lifetime.selectOption("365");
    await bar.getByRole("button", { name: "Save" }).click();
    const alert = bar.getByRole("alert");
    await expect(alert).toHaveText("1 setting needs fixing before this can save.Lifetime");
    await expect(lifetime).toHaveAccessibleDescription(/limits client secrets to 180 days/);
    await expect(lifetime).toBeFocused();
    for (const violation of await axeInEachTheme(page, {})) {
      expect(violation, "axe, with the refusal").toBeUndefined();
    }
    await threshold.focus();
    await alert.getByRole("link", { name: "Lifetime" }).click();
    await expect(lifetime).toBeFocused();

    await page.unroute("**/api/v1/orgs/*/teams/*/rotation-defaults");
    await page.route("**/api/v1/orgs/*/teams/*/rotation-defaults", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar.getByRole("alert")).toHaveText(
      "Nothing was saved.The Team defaults didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.",
    );
    await expect(lifetime).toHaveValue("365");
    await expect(bar).toContainText("1 unsaved change");
  });

  test("a failed reload of the Team keeps the page, with why 20px above its tabs", async ({
    page,
  }) => {
    const { org, teamId, threshold, bar } = await openTeamDefaults(page);
    await threshold.fill("25");
    await page.route(`**/api/v1/orgs/${org.slug}/teams/${teamId}`, async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      await route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    // As the window regains focus, which reloads the Team.
    await page.evaluate(() => {
      document.dispatchEvent(new Event("visibilitychange", { bubbles: true }));
    });
    const why = page
      .getByRole("main")
      .getByRole("alert")
      .filter({ hasText: "couldn’t reach its database" });
    // It's retried first, as a 503 may pass.
    await expect(why).toBeVisible({ timeout: 20_000 });
    const alertBottom = await why.evaluate((el) => el.getBoundingClientRect().bottom);
    const tabsTop = await page
      .getByRole("tablist", { name: "Team" })
      .evaluate((el) => el.getBoundingClientRect().top);
    expect(Math.round(tabsTop - alertBottom)).toBe(20);
    await expect(threshold).toHaveValue("25");
    await expect(bar).toContainText("1 unsaved change");
  });

  test("someone else's save first: the bar says who, and Discard mine and show theirs shows theirs", async ({
    page,
  }) => {
    const { org, teamId, threshold, lifetime, bar, form } = await openTeamDefaults(page);
    // Someone saves the Team's defaults after this tab opened them.
    const put = await page.request.put(
      `/api/v1/orgs/${org.slug}/teams/${teamId}/rotation-defaults`,
      {
        headers: await csrf(page),
        data: { own: { rotationThresholdDays: 20, lifetimeDays: 90 }, version: 0 },
      },
    );
    expect(put.ok(), await put.text()).toBe(true);
    await lifetime.selectOption("365");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar.getByRole("alert")).toHaveText(
      /^Avery Operator changed the Team defaults at \d{1,2}:\d{2}.*, after you opened them\.Your 1 change wasn’t saved\. Discard yours to see theirs, then change what you still need\.$/,
    );
    // What this tab didn't touch is theirs already.
    await expect(threshold).toHaveValue("20");
    await expect(lifetime).toHaveValue("365");
    await bar.getByRole("button", { name: "Discard mine and show theirs" }).click();
    await expect(lifetime).toHaveValue("90");
    await expect(bar).toHaveCount(0);
    await expect(form.getByRole("status")).toHaveText("");
  });

  test("asks before another tab, Back, a link and Sign out", async ({ page }) => {
    const { team, threshold, bar, leave } = await openTeamDefaults(page);
    const members = page.getByRole("tab", { name: /^Members/ });
    const defaults = page.getByRole("tab", { name: "Defaults" });
    await threshold.fill("25");

    // Another tab: the question, over Defaults, which stays.
    await members.click();
    await expect(leave).toBeVisible();
    await expect(leave).toContainText(
      `You have 1 unsaved change on the ${team} Team’s Defaults tab.`,
    );
    // The question hides the page from the accessibility tree while it's open.
    await expect(page.getByRole("tab", { name: "Defaults", includeHidden: true })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page.getByLabel("Rotation threshold (days)")).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(defaults).toHaveAttribute("aria-selected", "true");
    await expect(page).toHaveURL(/\?tab=defaults$/);
    await expect(threshold).toHaveValue("25");

    // Back, to the Members tab it came from: Keep editing stays, then Discard goes.
    await page.goBack();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(/\?tab=defaults$/);
    await expect(defaults).toHaveAttribute("aria-selected", "true");
    await expect(threshold).toHaveValue("25");
    await page.goBack();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(members).toHaveAttribute("aria-selected", "true");
    await expect(page).not.toHaveURL(/tab=/);
    await defaults.click();
    await expect(threshold).toHaveValue("");
    await expect(bar).toHaveCount(0);

    // A link: Save and leave saves, then goes.
    await threshold.fill("21");
    await orgTab(page, "Defaults").click();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Organization defaults" }),
    ).toBeVisible();
    await page.goBack();
    await expect(threshold).toHaveValue("21");

    // Sign out: Keep editing stays signed in.
    await threshold.fill("22");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(threshold).toHaveValue("22");
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  });
});

/**
 * Signs in as an Organization admin of a new Organization with a Mail
 * connection, creates a Team, which makes them its Team owner, gives it
 * two extra addresses, the first getting only the Team digest and the
 * second nothing, and opens its Notifications tab.
 */
async function openTeamNotifications(page: Page) {
  const org = unique("E2E Team notif");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const api = `/api/v1/orgs/${org.slug}`;
  // Extra addresses must be in the Mail connection's sender's domain.
  const mail = await page.request.put(`${api}/mail-connection`, {
    headers,
    data: {
      tenantId: randomUUID(),
      clientId: randomUUID(),
      senderMailbox: `lookout-${org.suffix}@contoso.example`,
      clientSecret: "fake-mode-ignores-this-value",
    },
  });
  expect(mail.ok(), await mail.text()).toBe(true);
  const created = await page.request.post(`${api}/teams`, { headers, data: { name: team } });
  expect(created.status()).toBe(201);
  const teamId = ((await created.json()) as { id: string }).id;
  const addresses = [
    `alerts-${org.suffix}@contoso.example`,
    `oncall-${org.suffix}@contoso.example`,
  ];
  const ids: string[] = [];
  for (const [i, address] of addresses.entries()) {
    const res = await page.request.post(`${api}/teams/${teamId}/email/addresses`, {
      headers,
      data: { address, receives: { digest: i === 0, routine: false, attention: false } },
    });
    expect(res.status(), await res.text()).toBe(201);
    ids.push(((await res.json()) as { extraAddress: { id: string } }).extraAddress.id);
  }
  const teamPath = `/o/${org.slug}/teams/${teamId}`;
  await page.goto(`${teamPath}?tab=notifications`);
  const form = page.getByRole("form", { name: `Team notifications of ${team}` });
  const digest = form.getByRole("region", { name: "Team digest" });
  const often = digest.getByRole("combobox", { name: /^How often/ });
  await expect(often).toHaveValue("weekly");
  const row = (address: string) =>
    form.getByRole("list", { name: "Extra addresses" }).getByRole("listitem", { name: address });
  await expect(row(addresses[1] ?? "")).toBeVisible();
  const [a = "", b = ""] = addresses;
  const [idA = "", idB = ""] = ids;
  return {
    org,
    team,
    teamId,
    teamPath,
    form,
    digest,
    often,
    a,
    b,
    idA,
    idB,
    row,
    addressSwitch: (address: string, group: string) =>
      row(address).getByRole("switch", {
        name: new RegExp(`^${group} to ${address.replaceAll(".", "\\.")}( not saved)?$`),
      }),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.locator(':scope > p[role="status"]'),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

test.describe("a Team's Notifications tab", () => {
  test("nothing is sent until Save, which sends the Team digest and a request for each address changed", async ({
    page,
  }) => {
    const t = await openTeamNotifications(page);
    const writes = recordWrites(page);
    await expect(t.bar).toHaveCount(0);
    // No Save of its own in the Team digest's card.
    await expect(t.digest.getByRole("button", { name: /^Save/ })).toHaveCount(0);

    await t.addressSwitch(t.a, "Routine updates").click();
    await t.addressSwitch(t.b, "Team digest").click();
    await t.often.selectOption("daily");
    await expect(t.bar).toContainText("3 unsaved changes");
    await expect(t.addressSwitch(t.a, "Routine updates")).toHaveAccessibleName(
      `Routine updates to ${t.a} not saved`,
    );
    await expect(t.often).toHaveAccessibleName("How often not saved");
    await expect(t.digest).toContainText("Not saved yet.");

    // Reloading drops them: the browser asks first, and nothing was sent.
    page.once("dialog", (dialog) => {
      expect(dialog.type()).toBe("beforeunload");
      void dialog.accept();
    });
    await page.reload();
    await expect(t.addressSwitch(t.a, "Routine updates")).not.toBeChecked();
    await expect(t.often).toHaveValue("weekly");
    await expect(t.bar).toHaveCount(0);

    // Discard puts them back, and sends nothing.
    await t.addressSwitch(t.a, "Routine updates").click();
    await t.often.selectOption("off");
    await t.bar.getByRole("button", { name: "Discard" }).click();
    await expect(t.status).toHaveText("Discarded 2 changes.");
    await expect(t.addressSwitch(t.a, "Routine updates")).not.toBeChecked();
    await expect(t.often).toHaveValue("weekly");
    expect(writes).toEqual([]);

    await t.addressSwitch(t.a, "Routine updates").click();
    await t.addressSwitch(t.b, "Team digest").click();
    await t.often.selectOption("daily");
    for (const violation of await axeInEachTheme(page, { include: "main" })) {
      expect(violation, "axe, with the bar").toBeUndefined();
    }
    await t.bar.getByRole("button", { name: "Save" }).click();
    await expect(t.status).toHaveText("Saved 3 changes.");
    const api = `/api/v1/orgs/${t.org.slug}/teams/${t.teamId}`;
    expect([...writes].sort()).toEqual(
      [
        `PUT ${api}/digest`,
        `PATCH ${api}/email/addresses/${t.idA}`,
        `PATCH ${api}/email/addresses/${t.idB}`,
      ].sort(),
    );
    // No toast: the bar is the one place it says so.
    await expect(page.getByText(/turned on\./)).toHaveCount(0);
    await expect(t.bar).toHaveCount(0, { timeout: 6000 });

    // #385's case, kept: two groups of one address in one Save, both kept.
    await t.addressSwitch(t.b, "Routine updates").click();
    await t.addressSwitch(t.b, "Needs attention").click();
    await t.bar.getByRole("button", { name: "Save" }).click();
    await expect(t.status).toHaveText("Saved 2 changes.");

    // Saved, a reload asks nothing, and shows the new values.
    await page.reload();
    await expect(t.addressSwitch(t.a, "Routine updates")).toBeChecked();
    await expect(t.addressSwitch(t.b, "Team digest")).toBeChecked();
    await expect(t.addressSwitch(t.b, "Routine updates")).toBeChecked();
    await expect(t.addressSwitch(t.b, "Needs attention")).toBeChecked();
    await expect(t.row(t.b)).toContainText("Gets 3 of 3.");
    await expect(t.often).toHaveValue("daily");
    await expect(t.bar).toHaveCount(0);
  });

  test("a save that partly fails keeps the address that failed, and the next Save sends only it", async ({
    page,
  }) => {
    const t = await openTeamNotifications(page);
    const route = `**/api/v1/orgs/*/teams/*/email/addresses/${t.idB}`;
    await page.route(route, async (r) => {
      if (r.request().method() !== "PATCH") return r.fallback();
      await r.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await t.addressSwitch(t.a, "Routine updates").click();
    await t.addressSwitch(t.b, "Team digest").click();
    await t.bar.getByRole("button", { name: "Save" }).click();
    await expect(t.bar.getByRole("alert")).toHaveText(
      `Saved 1 of 2 changes.What ${t.b} gets didn’t save: Lookout couldn’t reach its database. Try again.`,
    );
    await expect(t.addressSwitch(t.a, "Routine updates")).toHaveAccessibleName(
      `Routine updates to ${t.a}`,
    );
    await expect(t.addressSwitch(t.b, "Team digest")).toHaveAccessibleName(
      `Team digest to ${t.b} not saved`,
    );
    await expect(t.addressSwitch(t.b, "Team digest")).toBeChecked();
    await expect(t.row(t.b).getByRole("alert")).toContainText("couldn’t reach its database");
    await expect(t.bar).toContainText("1 unsaved change");

    await page.unroute(route);
    const writes = recordWrites(page);
    await t.bar.getByRole("button", { name: "Save" }).click();
    await expect(t.status).toHaveText("Saved 1 change.");
    expect(writes).toEqual([
      `PATCH /api/v1/orgs/${t.org.slug}/teams/${t.teamId}/email/addresses/${t.idB}`,
    ]);
  });

  test("Add and Remove happen at once in their dialogs, and keep the other changes unsaved", async ({
    page,
  }) => {
    const t = await openTeamNotifications(page);
    await t.addressSwitch(t.a, "Routine updates").click();
    await t.addressSwitch(t.b, "Team digest").click();
    await expect(t.bar).toContainText("2 unsaved changes");
    const writes = recordWrites(page);

    // Removing one takes its change with it.
    await t.form.getByRole("button", { name: `Remove ${t.b}` }).click();
    await page
      .getByRole("dialog", { name: `Remove ${t.b}?` })
      .getByRole("button", { name: `Remove ${t.b}` })
      .click();
    await expect(page.getByText(`Removed ${t.b}.`)).toBeVisible();
    await expect(t.row(t.b)).toHaveCount(0);
    await expect(t.bar).toContainText("1 unsaved change");

    // Adding one saves only itself.
    const added = `desk-${t.org.suffix}@contoso.example`;
    await t.form.getByRole("button", { name: "Add an address" }).click();
    const dialog = page.getByRole("dialog", {
      name: `Add an address to the ${t.team} Team’s email`,
    });
    await dialog.getByRole("textbox", { name: "Email address" }).fill(added);
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${added}.`)).toBeVisible();
    await expect(t.row(added)).toBeVisible();
    await expect(t.bar).toContainText("1 unsaved change");
    await expect(t.addressSwitch(t.a, "Routine updates")).toBeChecked();
    const api = `/api/v1/orgs/${t.org.slug}/teams/${t.teamId}`;
    expect(writes).toEqual([
      `DELETE ${api}/email/addresses/${t.idB}`,
      `POST ${api}/email/addresses`,
    ]);
  });

  test("asks before another tab, Back, a link and Sign out", async ({ page }) => {
    const t = await openTeamNotifications(page);
    const members = page.getByRole("tab", { name: /^Members/ });
    const notifications = page.getByRole("tab", { name: "Notifications" });
    // Back is to the Members tab, an entry of the app's own.
    await members.click();
    await notifications.click();
    await t.addressSwitch(t.a, "Routine updates").click();

    // Another tab: the question, over Notifications, which stays.
    await members.click();
    await expect(t.leave).toBeVisible();
    await expect(t.leave).toContainText(
      `You have 1 unsaved change on the ${t.team} Team’s Notifications tab.`,
    );
    await t.leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(notifications).toHaveAttribute("aria-selected", "true");
    await expect(page).toHaveURL(/\?tab=notifications$/);
    await expect(t.addressSwitch(t.a, "Routine updates")).toBeChecked();

    // Back, to the Members tab: Keep editing stays, then Discard goes.
    await page.goBack();
    await expect(t.leave).toBeVisible();
    await t.leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(/\?tab=notifications$/);
    await expect(t.addressSwitch(t.a, "Routine updates")).toBeChecked();
    await members.click();
    await t.leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(members).toHaveAttribute("aria-selected", "true");
    await notifications.click();
    await expect(t.addressSwitch(t.a, "Routine updates")).not.toBeChecked();
    await expect(t.bar).toHaveCount(0);

    // A link: Save and leave saves, then goes.
    await t.addressSwitch(t.a, "Routine updates").click();
    await orgTab(page, "Defaults").click();
    await t.leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(
      page.getByRole("heading", { level: 1, name: "Organization defaults" }),
    ).toBeVisible();
    await page.goBack();
    await expect(t.addressSwitch(t.a, "Routine updates")).toBeChecked();

    // Sign out: Keep editing stays signed in, then Discard changes signs out.
    await t.addressSwitch(t.b, "Team digest").click();
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await t.leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(t.addressSwitch(t.b, "Team digest")).toBeChecked();
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await t.leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  });
});

/** Opens the Email page's Mail connection, in a new Organization unless told it's signed in to one. */
async function openMail(page: Page, { signedIn = false }: { signedIn?: boolean } = {}) {
  const org = unique("E2E Mail save");
  if (!signedIn) await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Email").click();
  const form = page.getByRole("form", { name: "Mail connection" });
  await expect(form).toContainText("Not set up");
  return {
    org,
    form,
    tenant: form.getByRole("textbox", { name: /^Tenant ID/ }),
    clientId: form.getByRole("textbox", { name: /^Client ID/ }),
    sender: form.getByRole("textbox", { name: /^Sender mailbox/ }),
    secret: form.getByLabel(/^Client secret/),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.getByRole("status"),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

test.describe("the Mail connection", () => {
  test("is set up with one Save; then several changes save as one request, and Discard sends nothing", async ({
    page,
  }) => {
    const { org, form, tenant, clientId, sender, secret, bar, status } = await openMail(page);
    const writes = recordWrites(page);
    // No Save until something is typed, and nothing says it's wrong.
    await expect(bar).toHaveCount(0);
    await expect(tenant).not.toHaveAttribute("aria-invalid");
    const tenantId = randomUUID();
    await tenant.fill(tenantId);
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar.getByRole("alert")).toHaveText(
      "3 settings need fixing before this can save.Client IDSender mailboxClient secret",
    );
    await expect(clientId).toBeFocused();
    expect(writes).toEqual([]);

    await clientId.fill(randomUUID());
    await sender.fill(`lookout-${org.suffix}@contoso.example`);
    await secret.fill("fake-mode-ignores-this-value");
    await expect(bar).toContainText("4 unsaved changes");
    for (const violation of await axeInEachTheme(page, {})) {
      expect(violation, "axe, with the bar").toBeUndefined();
    }
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(status).toHaveText("Saved 4 changes.");
    await expect(form.getByText("Set up", { exact: true })).toBeVisible();
    await expect(secret).toHaveValue("");
    expect(writes).toEqual([expect.stringMatching(/\/mail-connection$/)]);
    await expect(page.getByRole("button", { name: "Send test email" })).toBeVisible();

    // Two changes, then Discard: nothing is sent.
    await sender.fill(`alerts-${org.suffix}@contoso.example`);
    await secret.fill("another-value");
    await expect(bar).toContainText("2 unsaved changes");
    const throughSaved = page.getByText(
      "Sends through the saved Mail connection, not your unsaved changes.",
    );
    await expect(throughSaved).toBeVisible();
    await bar.getByRole("button", { name: "Discard" }).click();
    await expect(status).toHaveText("Discarded 2 changes.");
    await expect(throughSaved).toHaveCount(0);
    await expect(sender).toHaveValue(`lookout-${org.suffix}@contoso.example`);
    await expect(secret).toHaveValue("");
    expect(writes).toHaveLength(1);

    // Two, then Save: one request; a reload shows them.
    await sender.fill(`alerts-${org.suffix}@contoso.example`);
    await secret.fill("another-value");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(status).toHaveText("Saved 2 changes.");
    expect(writes).toHaveLength(2);
    await page.reload();
    await expect(sender).toHaveValue(`alerts-${org.suffix}@contoso.example`);
    await expect(tenant).toHaveValue(tenantId);
    await expect(secret).toHaveValue("");
  });

  test("a refusal goes under its setting, which the bar links to; a failed save keeps every change", async ({
    page,
  }) => {
    const { org, tenant, clientId, sender, secret, bar, status } = await openMail(page);
    await tenant.fill(randomUUID());
    await clientId.fill(randomUUID());
    await sender.fill(`lookout-${org.suffix}@contoso.example`);
    await secret.fill("fake-mode-ignores-this-value");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(status).toHaveText("Saved 4 changes.");

    // The API refuses an address that isn't one.
    await sender.fill("not an address");
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar.getByRole("alert")).toHaveText(
      "1 setting needs fixing before this can save.Sender mailbox",
    );
    await expect(sender).toHaveAccessibleDescription(/Enter the shared mailbox's address/);
    await expect(sender).toBeFocused();
    for (const violation of await axeInEachTheme(page, {})) {
      expect(violation, "axe, with the refusal").toBeUndefined();
    }

    await sender.fill(`alerts-${org.suffix}@contoso.example`);
    await page.route("**/api/v1/orgs/*/mail-connection", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await bar.getByRole("button", { name: "Save" }).click();
    await expect(bar.getByRole("alert")).toHaveText(
      "Nothing was saved.The Mail connection didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.",
    );
    await expect(sender).toHaveValue(`alerts-${org.suffix}@contoso.example`);
    await expect(bar).toContainText("1 unsaved change");
  });

  test("asks before the Email page's other tab, Back, a link and Sign out", async ({ page }) => {
    const { org, tenant, clientId, sender, secret, bar, leave } = await openMail(page);
    const deliveries = page
      .getByRole("navigation", { name: "Email" })
      .getByRole("link", { name: "Deliveries" });
    const tenantId = randomUUID();
    await tenant.fill(tenantId);

    await deliveries.click();
    await expect(leave).toContainText("You have 1 unsaved change on the Mail connection.");
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email$`));
    await expect(tenant).toHaveValue(tenantId);

    await page.goBack();
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email$`));
    await expect(tenant).toHaveValue(tenantId);

    // Save and leave, by the other tab.
    await clientId.fill(randomUUID());
    await sender.fill(`lookout-${org.suffix}@contoso.example`);
    await secret.fill("fake-mode-ignores-this-value");
    await deliveries.click();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email/deliveries$`));
    await page.goBack();
    await expect(tenant).toHaveValue(tenantId);
    await expect(bar).toHaveCount(0);

    // Discard changes, by Sign out.
    await sender.fill(`alerts-${org.suffix}@contoso.example`);
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  });
});

// Email › Extra addresses (#388, slice 5): the addresses' versions, the
// Allowed domains, Any domain and the Notification contact are one form,
// whose Save sends the settings if they changed, after a dry run if they
// narrow, and a request for each address whose version did.

/** The extra-address settings' version now. */
async function settingsVersion(page: Page, api: string) {
  const res = await page.request.get(`${api}/extra-address-settings`);
  expect(res.ok(), await res.text()).toBe(true);
  return ((await res.json()) as { version: number }).version;
}

/**
 * Signs in as an Organization admin of a new Organization with a Mail
 * connection at contoso.example, fabrikam.example allowed too, and an extra
 * address on the Organization digest at each, and opens Extra addresses.
 */
async function openExtraAddresses(page: Page) {
  const org = unique("E2E Save Extra");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const api = `/api/v1/orgs/${org.slug}`;
  const mail = await page.request.put(`${api}/mail-connection`, {
    headers,
    data: {
      tenantId: randomUUID(),
      clientId: randomUUID(),
      senderMailbox: `lookout-${org.suffix}@contoso.example`,
      clientSecret: "fake-mode-ignores-this-value",
    },
  });
  expect(mail.ok(), await mail.text()).toBe(true);
  const allow = await page.request.put(`${api}/extra-address-settings`, {
    headers,
    data: {
      anyDomain: false,
      domains: ["contoso.example", "fabrikam.example"],
      version: await settingsVersion(page, api),
    },
  });
  expect(allow.ok(), await allow.text()).toBe(true);
  const leaders = `leaders-${org.suffix}@contoso.example`;
  const vendor = `vendor-${org.suffix}@fabrikam.example`;
  for (const address of [leaders, vendor]) {
    const res = await page.request.post(`${api}/organization-digest/extra/addresses`, {
      headers,
      data: { address, version: "member" },
    });
    expect(res.status(), await res.text()).toBe(201);
  }
  await page.goto(`/o/${org.slug}/email/extra-addresses`);
  const form = page.getByRole("form", { name: "Extra addresses" });
  const digest = form.getByRole("region", { name: "Organization digest" });
  const domains = form.getByRole("region", { name: "Allowed domains" });
  const version = (address: string) =>
    digest.getByRole("combobox", {
      name: new RegExp(`^Version for ${address.replaceAll(".", "\\.")}( not saved)?$`),
    });
  await expect(version(vendor)).toHaveValue("member");
  return {
    org,
    api,
    form,
    digest,
    domains,
    leaders,
    vendor,
    version,
    anyDomain: domains.getByRole("switch", { name: /^Any domain/ }),
    allowed: domains.getByRole("list", { name: /^Allowed domains/ }),
    contact: form.getByRole("textbox", { name: /^Address for readers of extra addresses/ }),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.locator(':scope > p[role="status"]'),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

test.describe("Email › Extra addresses", () => {
  for (const width of [1280, 390]) {
    test(`nothing is sent until Save, which sends the settings and each version changed; Discard sends nothing, at ${String(width)}px`, async ({
      page,
    }) => {
      const x = await openExtraAddresses(page);
      await page.setViewportSize({ width, height: 760 });
      const writes = recordWrites(page);
      await x.version(x.leaders).selectOption("admin");
      // The Admin version warns under the table, and nothing asks.
      await expect(x.digest).toContainText(
        `The Admin version names your Entra connections and their problems. Everyone who can read ${x.leaders} will see them.`,
      );
      await expect(page.getByRole("dialog")).toHaveCount(0);
      await x.anyDomain.click();
      await x.contact.fill(`lookout-admins-${x.org.suffix}@contoso.example`);
      await expect(x.bar).toContainText("3 unsaved changes");
      await expect(x.version(x.leaders)).toHaveAccessibleName(`Version for ${x.leaders} not saved`);
      await expect(x.anyDomain).toHaveAccessibleName("Any domain not saved");
      expect(writes).toEqual([]);

      await x.bar.getByRole("button", { name: "Discard" }).click();
      await expect(x.status).toHaveText("Discarded 3 changes.");
      await expect(x.version(x.leaders)).toHaveValue("member");
      await expect(x.anyDomain).not.toBeChecked();
      await expect(x.contact).toHaveValue("");
      await expect(x.digest).not.toContainText("Everyone who can read");
      expect(writes).toEqual([]);

      await x.version(x.leaders).selectOption("admin");
      await x.anyDomain.click();
      await x.contact.fill(`lookout-admins-${x.org.suffix}@contoso.example`);
      // The last setting, with focus, is clear of the bar.
      const covered = await x.contact.evaluate((el) => {
        const bar = document.querySelector("[data-save-bar]");
        return bar ? el.getBoundingClientRect().bottom > bar.getBoundingClientRect().top : true;
      });
      expect(covered).toBe(false);
      if (width === 390) {
        // One row: the count, Discard and Save.
        const rows = await x.bar.evaluate((el) =>
          [...el.querySelectorAll("p, button")].map((c) => {
            const r = c.getBoundingClientRect();
            return Math.round(r.top + r.height / 2);
          }),
        );
        expect(rows).toHaveLength(3);
        for (const middle of rows) expect(Math.abs(middle - (rows[0] ?? 0))).toBeLessThanOrEqual(2);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
      }
      await x.bar.getByRole("button", { name: "Save" }).click();
      await expect(x.status).toHaveText("Saved 3 changes.");
      // Turning Any domain on narrows nothing: no dry run.
      expect(writes.toSorted()).toEqual(
        [
          expect.stringMatching(/\/organization-digest\/extra\/addresses\/[0-9a-f-]+$/),
          expect.stringMatching(/\/extra-address-settings$/),
        ].toSorted(),
      );
      expect(writes).toHaveLength(2);
      await expect(x.digest).not.toContainText("Everyone who can read");
      await page.reload();
      await expect(x.version(x.leaders)).toHaveValue("admin");
      await expect(x.anyDomain).toBeChecked();
      await expect(x.contact).toHaveValue(`lookout-admins-${x.org.suffix}@contoso.example`);
    });
  }

  test("a Save that narrows the domains asks after its dry run; Cancel sends nothing, and Block saves every change", async ({
    page,
  }) => {
    const x = await openExtraAddresses(page);
    const settingsPuts: { dryRun?: boolean }[] = [];
    page.on("request", (r) => {
      if (r.method() === "PUT" && r.url().endsWith("/extra-address-settings")) {
        settingsPuts.push(r.postDataJSON() as { dryRun?: boolean });
      }
    });
    await x.domains.getByRole("button", { name: "Remove fabrikam.example" }).click();
    await x.version(x.leaders).selectOption("admin");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(x.bar).toContainText("2 unsaved changes");
    const save = x.bar.getByRole("button", { name: "Save" });
    await save.click();
    const confirm = page.getByRole("dialog", { name: "Remove fabrikam.example?" });
    await expect(confirm).toContainText("This blocks 1 extra address");
    // Behind the question, nothing is being saved yet.
    await expect(page.locator("[data-save-bar]")).toContainText("Checking 2 changes…");
    expect(settingsPuts.map((b) => b.dryRun)).toEqual([true]);
    for (const violation of await axeInEachTheme(page, { include: '[role="dialog"]' })) {
      expect(violation, "axe, the question").toBeUndefined();
    }
    await confirm.getByRole("button", { name: "Cancel" }).click();
    await expect(confirm).toHaveCount(0);
    // Nothing was sent but the dry run, and the changes are still there.
    await expect(save).toBeFocused();
    await expect(x.bar).toContainText("2 unsaved changes");
    await expect(x.version(x.leaders)).toHaveValue("admin");
    await expect(x.allowed.getByRole("listitem")).toHaveText(["contoso.example · sender"]);
    expect(settingsPuts.map((b) => b.dryRun)).toEqual([true]);

    await save.click();
    await confirm.getByRole("button", { name: "Block 1 extra address" }).click();
    // The bar keeps how many the save blocked, as the API counted them.
    await expect(x.status).toHaveText(
      "Saved 2 changes. 1 extra address now gets nothing until its domain is allowed again.",
    );
    await expect(x.bar).toContainText("1 extra address now gets nothing");
    expect(settingsPuts.map((b) => b.dryRun)).toEqual([true, true, false]);
    const vendorRow = page.getByRole("row").filter({ hasText: x.vendor });
    await expect(vendorRow).toContainText("Blocked: domain not allowed");
    await expect(x.version(x.vendor)).toBeDisabled();
    await page.reload();
    await expect(x.version(x.leaders)).toHaveValue("admin");
    await expect(x.allowed.getByRole("listitem")).toHaveText(["contoso.example · sender"]);
  });

  test("someone else's save first is a conflict: Discard mine and show theirs shows theirs", async ({
    page,
  }) => {
    const x = await openExtraAddresses(page);
    // Another Organization admin saves after this page opened them.
    const put = await page.request.put(`${x.api}/extra-address-settings`, {
      headers: await csrf(page),
      data: {
        anyDomain: false,
        domains: ["contoso.example", "fabrikam.example"],
        notificationContact: `theirs-${x.org.suffix}@contoso.example`,
        version: await settingsVersion(page, x.api),
      },
    });
    expect(put.ok(), await put.text()).toBe(true);
    await x.anyDomain.click();
    await x.bar.getByRole("button", { name: "Save" }).click();
    await expect(x.bar.getByRole("alert")).toHaveText(
      "Someone changed the Allowed domains or the Notification contact after you opened them.Your 1 change wasn’t saved. Discard yours to see theirs, then change what you still need.",
    );
    // What this page didn't touch is theirs already.
    await expect(x.contact).toHaveValue(`theirs-${x.org.suffix}@contoso.example`);
    await expect(x.anyDomain).toBeChecked();
    await x.bar.getByRole("button", { name: "Discard mine and show theirs" }).click();
    await expect(x.anyDomain).not.toBeChecked();
    await expect(x.bar).toHaveCount(0);
  });

  test("the API's refusal of the Notification contact goes under it, and the bar links to it", async ({
    page,
  }) => {
    const x = await openExtraAddresses(page);
    await x.contact.fill("two@contoso.example, three@contoso.example");
    await x.contact.press("Enter");
    await expect(x.bar.getByRole("alert")).toHaveText(
      "1 setting needs fixing before this can save.Address for readers of extra addresses",
    );
    await expect(x.contact).toHaveAttribute("aria-invalid", "true");
    await expect(x.contact).toBeFocused();
    for (const violation of await axeInEachTheme(page, {})) {
      expect(violation, "axe, with the refusal").toBeUndefined();
    }
  });

  test("with the keyboard: Enter in Add a domain adds it; Tab from the last setting reaches Discard, then Save", async ({
    page,
  }) => {
    const x = await openExtraAddresses(page);
    const writes = recordWrites(page);
    const add = x.domains.getByRole("textbox", { name: "Add a domain" });
    await add.fill("tailspin.example");
    await add.press("Enter");
    await expect(x.allowed.getByRole("listitem")).toHaveText([
      "contoso.example · sender",
      "fabrikam.example",
      "tailspin.example",
    ]);
    await expect(x.bar).toContainText("1 unsaved change");
    expect(writes).toEqual([]);
    // Removing a chip gives focus to the next one's ×.
    await x.domains.getByRole("button", { name: "Remove fabrikam.example" }).click();
    await expect(x.domains.getByRole("button", { name: "Remove tailspin.example" })).toBeFocused();
    await x.contact.focus();
    await page.keyboard.press("Tab");
    await expect(x.bar.getByRole("button", { name: "Discard" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(x.bar.getByRole("button", { name: "Save" })).toBeFocused();
    expect(writes).toEqual([]);
  });

  test("asks before the Email page's other tab, Back, a link and Sign out; Save and leave asks what it blocks first", async ({
    page,
  }) => {
    const x = await openExtraAddresses(page);
    const email = page.getByRole("navigation", { name: "Email" });
    const deliveries = email.getByRole("link", { name: "Deliveries" });
    // Back is to Deliveries, an entry of the app's own.
    await deliveries.click();
    await email.getByRole("link", { name: "Extra addresses" }).click();
    await x.version(x.leaders).selectOption("admin");

    await deliveries.click();
    await expect(x.leave).toContainText("You have 1 unsaved change on Extra addresses.");
    await x.leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${x.org.slug}/email/extra-addresses$`));
    await expect(x.version(x.leaders)).toHaveValue("admin");

    await page.goBack();
    await expect(x.leave).toBeVisible();
    await x.leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${x.org.slug}/email/extra-addresses$`));

    // Save and leave, narrowing the domains: the dry run's question first.
    // Cancel there stays, with the changes; Block saves, then goes.
    await x.domains.getByRole("button", { name: "Remove fabrikam.example" }).click();
    await deliveries.click();
    await x.leave.getByRole("button", { name: "Save and leave" }).click();
    const confirm = page.getByRole("dialog", { name: "Remove fabrikam.example?" });
    await confirm.getByRole("button", { name: "Cancel" }).click();
    await expect(x.leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`/o/${x.org.slug}/email/extra-addresses$`));
    await expect(x.bar).toContainText("2 unsaved changes");
    await deliveries.click();
    await x.leave.getByRole("button", { name: "Save and leave" }).click();
    await confirm.getByRole("button", { name: "Block 1 extra address" }).click();
    await expect(page).toHaveURL(new RegExp(`/o/${x.org.slug}/email/deliveries$`));
    await page.goBack();
    await expect(x.version(x.leaders)).toHaveValue("admin");
    await expect(x.allowed.getByRole("listitem")).toHaveText(["contoso.example · sender"]);
    await expect(x.bar).toHaveCount(0);

    // Discard changes, by Sign out.
    await x.anyDomain.click();
    await page.getByRole("button", { name: "Account menu" }).click();
    await page.getByRole("menuitem", { name: "Sign out" }).click();
    await x.leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  });
});

// Notifications (#388, slice 2): the Organization digest and From your Teams
// are one form, whose Save sends the digest if it changed and a request for
// each Team that did.

/**
 * Signs in as an Organization admin of a new Organization with count Teams,
 * each with them as its Team owner, and opens Notifications.
 */
async function openNotifications(page: Page, count = 2) {
  const org = unique("E2E Save Notif");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const teams: { id: string; name: string }[] = [];
  for (let i = 1; i <= count; i++) {
    const name = `Team ${String(i).padStart(2, "0")} ${org.suffix.slice(-6)}`;
    const res = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name },
    });
    expect(res.status()).toBe(201);
    teams.push({ id: ((await res.json()) as { id: string }).id, name });
  }
  await orgTab(page, "Notifications").click();
  const form = page.getByRole("form", { name: "Notifications" });
  await expect(form.getByRole("listitem", { name: teams[0]?.name, exact: true })).toBeVisible();
  const row = (team: string) => form.getByRole("listitem", { name: team, exact: true });
  return {
    org,
    form,
    teams,
    path: `/o/${org.slug}/notifications`,
    row,
    teamSwitch: (team: string, group: string) =>
      row(team).getByRole("switch", { name: `${group} from ${team}` }),
    often: form.getByRole("combobox", { name: "How often" }),
    bar: form.getByRole("region", { name: "Unsaved changes" }),
    status: form.locator(':scope > p[role="status"]'),
    leave: page.getByRole("dialog", { name: "Leave without saving?" }),
  };
}

test.describe("Notifications", () => {
  test("nothing is sent until Save, which sends the digest and a request for each Team changed", async ({
    page,
  }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams.map((t) => t.name);
    if (!a || !b) throw new Error("two Teams");
    const writes = recordWrites(page);
    await expect(n.bar).toHaveCount(0);

    await n.teamSwitch(a, "Routine updates").click();
    await n.teamSwitch(b, "Team digest").click();
    await n.often.selectOption("daily");
    await expect(n.bar).toContainText("3 unsaved changes");
    await expect(n.teamSwitch(a, "Routine updates")).toHaveAccessibleName(
      `Routine updates from ${a} not saved`,
    );
    await expect(n.often).toHaveAccessibleName("How often not saved");

    // Reloading drops them: the browser asks first, and nothing was sent.
    page.once("dialog", (dialog) => {
      expect(dialog.type()).toBe("beforeunload");
      void dialog.accept();
    });
    await page.reload();
    await expect(n.teamSwitch(a, "Routine updates")).toBeChecked();
    await expect(n.often).toHaveValue("off");
    await expect(n.bar).toHaveCount(0);
    expect(writes).toEqual([]);

    await n.teamSwitch(a, "Routine updates").click();
    await n.teamSwitch(b, "Team digest").click();
    await n.often.selectOption("daily");
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.status).toHaveText("Saved 3 changes.");
    const [idA, idB] = n.teams.map((t) => t.id);
    expect([...writes].sort()).toEqual(
      [
        `PUT /api/v1/orgs/${n.org.slug}/organization-digest`,
        `PUT /api/v1/orgs/${n.org.slug}/teams/${idA ?? ""}/email/me`,
        `PUT /api/v1/orgs/${n.org.slug}/teams/${idB ?? ""}/email/me`,
      ].sort(),
    );
    await expect(n.bar).toHaveCount(0, { timeout: 6000 });

    // #385's case, kept: two groups of one Team in one Save, both kept.
    await n.teamSwitch(b, "Team digest").click();
    await n.teamSwitch(b, "Routine updates").click();
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.status).toHaveText("Saved 2 changes.");

    // Saved, a reload asks nothing, and shows the new values.
    await page.reload();
    await expect(n.teamSwitch(a, "Routine updates")).not.toBeChecked();
    await expect(n.teamSwitch(b, "Team digest")).toBeChecked();
    await expect(n.teamSwitch(b, "Routine updates")).not.toBeChecked();
    await expect(n.often).toHaveValue("daily");
    await expect(n.bar).toHaveCount(0);
  });

  test("Discard puts every setting back without asking", async ({ page }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams.map((t) => t.name);
    if (!a || !b) throw new Error("two Teams");
    const writes = recordWrites(page);
    await n.teamSwitch(a, "Routine updates").click();
    await n.teamSwitch(b, "Team digest").click();
    await n.often.selectOption("weekly");
    await n.bar.getByRole("button", { name: "Discard" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(n.bar).toHaveCount(0);
    await expect(n.status).toHaveText("Discarded 3 changes.");
    await expect(n.teamSwitch(a, "Routine updates")).toBeChecked();
    await expect(n.teamSwitch(b, "Team digest")).toBeChecked();
    await expect(n.often).toHaveValue("off");
    expect(writes).toEqual([]);
  });

  test("a save that partly fails keeps the Team that failed, and the next Save sends only it", async ({
    page,
  }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams;
    if (!a || !b) throw new Error("two Teams");
    const refused = `**/api/v1/orgs/*/teams/${b.id}/email/me`;
    await page.route(refused, async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await n.teamSwitch(a.name, "Routine updates").click();
    await n.teamSwitch(b.name, "Routine updates").click();
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.bar.getByRole("alert")).toHaveText(
      `Saved 1 of 2 changes.Your email from the ${b.name} Team didn’t save: Lookout couldn’t reach its database. Try again.`,
    );
    await expect(n.teamSwitch(b.name, "Routine updates")).toHaveAccessibleName(
      `Routine updates from ${b.name} not saved`,
    );
    await expect(n.row(b.name)).toContainText("couldn’t reach its database");
    await expect(n.teamSwitch(a.name, "Routine updates")).toHaveAccessibleName(
      `Routine updates from ${a.name}`,
    );
    await expect(n.bar).toContainText("1 unsaved change");

    await page.unroute(refused);
    const writes = recordWrites(page);
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.status).toHaveText("Saved 1 change.");
    expect(writes).toEqual([`PUT /api/v1/orgs/${n.org.slug}/teams/${b.id}/email/me`]);
  });

  test("an email's stop link still saves at once, from its dialog", async ({ page }) => {
    const n = await openNotifications(page, 1);
    const [a] = n.teams;
    if (!a) throw new Error("a Team");
    await page.goto(`${n.path}?team=${a.id}&stop=routine`);
    const dialog = page.getByRole("dialog", {
      name: `Turn off Routine updates from the ${a.name} Team?`,
    });
    await expect(dialog).toBeVisible();
    const writes = recordWrites(page);
    await dialog.getByRole("button", { name: "Turn off" }).click();
    await expect(n.status).toHaveText("Saved 1 change.");
    // From an email, a toast says what stopped, as well as the bar.
    await expect(
      page.getByText(`Routine updates from the ${a.name} Team turned off.`),
    ).toBeVisible();
    expect(writes).toEqual([`PUT /api/v1/orgs/${n.org.slug}/teams/${a.id}/email/me`]);
    await expect(n.teamSwitch(a.name, "Routine updates")).toBeFocused();
    await expect(n.teamSwitch(a.name, "Routine updates")).toHaveAccessibleName(
      `Routine updates from ${a.name}`,
    );
    // Nothing unsaved: leaving doesn't ask.
    await orgTab(page, "Teams").click();
    await expect(page).toHaveURL(new RegExp(`/o/${n.org.slug}/teams$`));
    await expect(n.leave).toHaveCount(0);
    await page.goBack();
    await expect(n.teamSwitch(a.name, "Routine updates")).not.toBeChecked();
  });

  test.describe("a page's own clean-up of its URL while Back waits on the question", () => {
    /**
     * From App registrations' "Subscribe to this filter" to Notifications,
     * with the digest changed: Subscribe, held, then Back, which asks; then
     * the Subscription saves, and its draft's clean-up comes while the
     * browser is on App registrations' entry (#388).
     */
    async function backDuringCleanUp(page: Page) {
      const org = unique("E2E Save Cleanup");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);
      await orgTab(page, "App registrations").click();
      const registrations = new RegExp(`/o/${org.slug}/app-registrations`);
      await expect(page).toHaveURL(registrations);
      await page.getByRole("link", { name: "Subscribe to this filter" }).click();
      await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/notifications\\?`));
      const subscription = page.getByRole("form", { name: "New Subscription" });
      await expect(subscription).toBeVisible();
      const form = page.getByRole("form", { name: "Notifications" });
      const bar = form.getByRole("region", { name: "Unsaved changes" });
      await form.getByRole("combobox", { name: "How often" }).selectOption("daily");
      await expect(bar).toContainText("1 unsaved change");
      let release = () => {};
      const gate = new Promise<void>((resolve) => {
        release = resolve;
      });
      await page.route("**/api/v1/orgs/*/subscriptions", async (route) => {
        if (route.request().method() !== "POST") return route.fallback();
        await gate;
        return route.fallback();
      });
      await subscription.getByRole("button", { name: "Subscribe" }).click();
      await page.goBack();
      const leave = page.getByRole("dialog", { name: "Leave without saving?" });
      await expect(leave).toBeVisible();
      const asking = page.url();
      release();
      // The Subscription saves, its form closes, and its clean-up waits.
      await expect(subscription).toHaveCount(0);
      await page.waitForTimeout(300);
      // The entry Back reached isn't rewritten as Notifications.
      expect(page.url()).toBe(asking);
      await expect(page).toHaveURL(registrations);
      return { org, leave, bar, registrations };
    }

    test("Discard changes goes where Back went", async ({ page }) => {
      const { leave, registrations } = await backDuringCleanUp(page);
      await leave.getByRole("button", { name: "Discard changes" }).click();
      await expect(page).toHaveURL(registrations);
      await expect(
        page.getByRole("heading", { level: 1, name: "App registrations" }),
      ).toBeVisible();
    });

    test("Keep editing comes back, cleans up there, and the next Back reaches App registrations", async ({
      page,
    }) => {
      const { org, leave, bar, registrations } = await backDuringCleanUp(page);
      await leave.getByRole("button", { name: "Keep editing" }).click();
      // Back on Notifications' entry, the draft's clean-up runs there.
      await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/notifications$`));
      await expect(bar).toContainText("1 unsaved change");
      await bar.getByRole("button", { name: "Discard" }).click();
      await page.goBack();
      await expect(page).toHaveURL(registrations);
    });
  });

  /**
   * From Teams, through a stop link, with the Team list slow: the digest
   * changed, then "Leave without saving?" opened by Back or by a link; the
   * Teams load, the stop link's dialog opens over the question, and Turn
   * off is pressed there. Its PUT fails a second later, the first time
   * only, or never answers.
   */
  async function turnOffOverTheQuestion(
    page: Page,
    {
      by,
      turnOff,
      focusDiscard = false,
    }: { by: "Back" | "a link"; turnOff: "fails" | "hangs"; focusDiscard?: boolean },
  ) {
    const org = unique("E2E Save Stop Over");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const headers = await csrf(page);
    const name = `Team 01 ${org.suffix.slice(-6)}`;
    const created = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name },
    });
    expect(created.status()).toBe(201);
    const teamId = ((await created.json()) as { id: string }).id;
    const path = `/o/${org.slug}/notifications`;
    const teamsUrl = new RegExp(`/o/${org.slug}/teams$`);

    let releaseList = () => {};
    const listGate = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    await page.route("**/api/v1/orgs/*/team-email", async (route) => {
      await listGate;
      return route.fallback();
    });
    const teamPuts: string[] = [];
    await page.route(`**/api/v1/orgs/*/teams/${teamId}/email/me`, async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      teamPuts.push(route.request().postData() ?? "");
      if (turnOff === "hangs") return new Promise<void>(() => {});
      if (teamPuts.length > 1) return route.fallback();
      await new Promise((r) => setTimeout(r, 1000));
      return route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    const writes = recordWrites(page);

    // From Teams, through the stop link, as a link would, in the page.
    await orgTab(page, "Teams").click();
    await expect(page).toHaveURL(teamsUrl);
    await page.evaluate((to) => {
      window.history.pushState(null, "", to);
    }, `${path}?team=${teamId}&stop=routine`);
    const form = page.getByRole("form", { name: "Notifications" });
    const often = form.getByRole("combobox", { name: "How often" });
    await often.selectOption("daily");
    if (by === "Back") await page.goBack();
    else await orgTab(page, "Overview").click();
    const leave = page.getByRole("dialog", { name: "Leave without saving?" });
    await expect(leave).toBeVisible();
    const keep = leave.getByRole("button", { name: "Keep editing" });
    await expect(keep).toBeFocused();
    // Discard changes has focus as the stop link's dialog opens over it.
    if (focusDiscard) {
      await leave.getByRole("button", { name: "Discard changes" }).focus();
      await expect(leave.getByRole("button", { name: "Discard changes" })).toBeFocused();
    }

    // The Teams load, and the stop link's dialog opens over the question.
    releaseList();
    const stop = page.getByRole("dialog", {
      name: `Turn off Routine updates from the ${name} Team?`,
    });
    await stop.getByRole("button", { name: "Turn off" }).click();
    await expect(stop).toHaveCount(0);
    // While Turn off saves, only Keep editing can be pressed, and has focus,
    // and the question says what's happening.
    await expect(leave.getByRole("button", { name: "Discard changes" })).toBeDisabled();
    await expect(leave.getByRole("button", { name: "Save and leave" })).toBeDisabled();
    await expect(keep).toBeEnabled();
    await expect(keep).toBeFocused();
    await expect(leave.getByRole("status")).toHaveText("Saving your change…");
    const routine = form
      .getByRole("listitem", { name, exact: true })
      .getByRole("switch", { name: `Routine updates from ${name}` });
    return { org, path, teamsUrl, name, leave, keep, form, often, routine, teamPuts, writes };
  }

  /** Waits for Turn off to fail: the question stays, saying why, over the bar. */
  async function turnOffFailed(
    page: Page,
    { leave, keep, name }: { leave: Locator; keep: Locator; name: string },
  ) {
    const why = `Your email from the ${name} Team didn’t save: Lookout couldn’t reach its database. Try again.`;
    await expect(leave.getByRole("status")).toHaveText(why, { timeout: 10_000 });
    await expect(leave.getByRole("button", { name: "Discard changes" })).toBeEnabled();
    await expect(keep).toBeFocused();
    await expect(page.locator('[data-save-bar] [role="alert"]')).toHaveText(
      `${why}Your other changes aren’t saved yet.`,
    );
  }

  for (const answer of ["Discard changes", "Save and leave"] as const) {
    test(`a stop link's Turn off over the question on Back: ${answer} waits for its save`, async ({
      page,
    }) => {
      const t = await turnOffOverTheQuestion(page, { by: "Back", turnOff: "fails" });
      await turnOffFailed(page, t);
      expect(t.teamPuts).toHaveLength(1);
      await t.leave.getByRole("button", { name: answer }).click();
      await expect(page).toHaveURL(t.teamsUrl);
      await orgTab(page, "Notifications").click();
      if (answer === "Discard changes") {
        // Nothing more was sent, and nothing saved.
        expect(t.writes.filter((w) => w.includes("organization-digest"))).toEqual([]);
        expect(t.teamPuts).toHaveLength(1);
        await expect(t.routine).toBeChecked();
        await expect(t.often).toHaveValue("off");
      } else {
        // Both saved, then it went.
        expect(t.writes.filter((w) => w.includes("organization-digest"))).toHaveLength(1);
        expect(t.teamPuts).toHaveLength(2);
        await expect(t.routine).not.toBeChecked();
        await expect(t.often).toHaveValue("daily");
      }
    });
  }

  for (const answer of ["Keep editing", "Discard changes"] as const) {
    test(`a stop link's Turn off over the question from a link: ${answer}, once it has failed`, async ({
      page,
    }) => {
      const t = await turnOffOverTheQuestion(page, { by: "a link", turnOff: "fails" });
      await turnOffFailed(page, t);
      await t.leave.getByRole("button", { name: answer }).click();
      if (answer === "Keep editing") {
        await expect(t.leave).toHaveCount(0);
        await expect(page).toHaveURL(new RegExp(`${t.path}$`));
        await expect(t.routine).toHaveAccessibleName(`Routine updates from ${t.name} not saved`);
        await expect(t.often).toHaveValue("daily");
        await expect(t.form.getByRole("region", { name: "Unsaved changes" })).toContainText(
          "2 unsaved changes",
        );
      } else {
        await expect(page).toHaveURL(new RegExp(`/o/${t.org.slug}$`));
      }
    });
  }

  for (const turnOffFails of [true, false]) {
    test(`Save and leave, then a stop link's Turn off over the question: it waits for both, and ${turnOffFails ? "stays when Turn off fails" : "goes once Turn off saves"}`, async ({
      page,
    }) => {
      const org = unique("E2E Save Leave Stop");
      await signIn(page, /Avery Operator/);
      await createOrganization(page, org);
      const headers = await csrf(page);
      const name = `Team 01 ${org.suffix.slice(-6)}`;
      const created = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
        headers,
        data: { name },
      });
      expect(created.status()).toBe(201);
      const teamId = ((await created.json()) as { id: string }).id;
      const path = `/o/${org.slug}/notifications`;

      let releaseList = () => {};
      const listGate = new Promise<void>((resolve) => {
        releaseList = resolve;
      });
      await page.route("**/api/v1/orgs/*/team-email", async (route) => {
        await listGate;
        return route.fallback();
      });
      let releaseDigest = () => {};
      const digestGate = new Promise<void>((resolve) => {
        releaseDigest = resolve;
      });
      await page.route("**/api/v1/orgs/*/organization-digest", async (route) => {
        if (route.request().method() !== "PUT") return route.fallback();
        await digestGate;
        return route.fallback();
      });
      const teamPuts: string[] = [];
      await page.route(`**/api/v1/orgs/*/teams/${teamId}/email/me`, async (route) => {
        if (route.request().method() !== "PUT") return route.fallback();
        teamPuts.push(route.request().postData() ?? "");
        await new Promise((r) => setTimeout(r, 1500));
        if (!turnOffFails) return route.fallback();
        return route.fulfill({
          status: 503,
          json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
        });
      });

      // From Teams, through the stop link, as a link would, in the page.
      await orgTab(page, "Teams").click();
      await page.evaluate((to) => {
        window.history.pushState(null, "", to);
      }, `${path}?team=${teamId}&stop=routine`);
      const form = page.getByRole("form", { name: "Notifications" });
      await form.getByRole("combobox", { name: "How often" }).selectOption("daily");
      await orgTab(page, "Overview").click();
      const leave = page.getByRole("dialog", { name: "Leave without saving?" });
      await expect(leave).toBeVisible();
      // Save and leave, the digest slow; the Teams load, and Turn off is
      // pressed in the stop link's dialog over the question.
      await leave.getByRole("button", { name: "Save and leave" }).click();
      releaseList();
      const stop = page.getByRole("dialog", {
        name: `Turn off Routine updates from the ${name} Team?`,
      });
      await stop.getByRole("button", { name: "Turn off" }).click();
      releaseDigest();
      // The digest saves; Turn off's save is still out: the question waits.
      await expect(leave.getByRole("status")).toHaveText("Saving your change…");
      await expect(leave.getByRole("button", { name: "Keep editing" })).toBeFocused();
      await expect(page).toHaveURL(new RegExp(path));
      if (turnOffFails) {
        await expect(leave.getByRole("status")).toHaveText(
          `Your email from the ${name} Team didn’t save: Lookout couldn’t reach its database. Try again.`,
          { timeout: 10_000 },
        );
        await expect(leave).toBeVisible();
        await expect(page).toHaveURL(new RegExp(`${path}$`));
        // Keep editing: the digest saved, and Turn off's change is still there.
        await leave.getByRole("button", { name: "Keep editing" }).click();
        await expect(leave).toHaveCount(0);
        await expect(form.getByRole("combobox", { name: "How often" })).toHaveValue("daily");
        await expect(
          form
            .getByRole("listitem", { name, exact: true })
            .getByRole("switch", { name: `Routine updates from ${name} not saved` }),
        ).not.toBeChecked();
        await expect(form.getByRole("region", { name: "Unsaved changes" })).toContainText(
          "1 unsaved change",
        );
      } else {
        await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`), { timeout: 10_000 });
        await expect(leave).toHaveCount(0);
      }
      expect(teamPuts).toHaveLength(1);
    });
  }

  test("Save and leave that fails, then a stop link's Turn off over the question that saves: it closes, and the bar says the digest didn't save", async ({
    page,
  }) => {
    const org = unique("E2E Save Leave Fails");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const headers = await csrf(page);
    const name = `Team 01 ${org.suffix.slice(-6)}`;
    const created = await page.request.post(`/api/v1/orgs/${org.slug}/teams`, {
      headers,
      data: { name },
    });
    expect(created.status()).toBe(201);
    const teamId = ((await created.json()) as { id: string }).id;
    const path = `/o/${org.slug}/notifications`;

    let releaseList = () => {};
    const listGate = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    await page.route("**/api/v1/orgs/*/team-email", async (route) => {
      await listGate;
      return route.fallback();
    });
    let releaseDigest = () => {};
    const digestGate = new Promise<void>((resolve) => {
      releaseDigest = resolve;
    });
    await page.route("**/api/v1/orgs/*/organization-digest", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await digestGate;
      return route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await page.route(`**/api/v1/orgs/*/teams/${teamId}/email/me`, async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await new Promise((r) => setTimeout(r, 1000));
      return route.fallback();
    });

    await orgTab(page, "Teams").click();
    await page.evaluate((to) => {
      window.history.pushState(null, "", to);
    }, `${path}?team=${teamId}&stop=routine`);
    const form = page.getByRole("form", { name: "Notifications" });
    const often = form.getByRole("combobox", { name: "How often" });
    await often.selectOption("daily");
    await orgTab(page, "Overview").click();
    const leave = page.getByRole("dialog", { name: "Leave without saving?" });
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Save and leave" }).click();
    releaseList();
    const stop = page.getByRole("dialog", {
      name: `Turn off Routine updates from the ${name} Team?`,
    });
    await stop.getByRole("button", { name: "Turn off" }).click();
    releaseDigest();
    // The digest doesn't save; Turn off saves: then the question closes, and
    // the bar says what didn't save.
    await expect(leave).toHaveCount(0, { timeout: 10_000 });
    await expect(page).toHaveURL(new RegExp(`${path}$`));
    const bar = form.getByRole("region", { name: "Unsaved changes" });
    await expect(bar.getByRole("alert")).toHaveText(
      "The Organization digest didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.",
    );
    await expect(often).toHaveValue("daily");
    await expect(
      form
        .getByRole("listitem", { name, exact: true })
        .getByRole("switch", { name: `Routine updates from ${name}` }),
    ).not.toBeChecked();
    // Focus is back in the form, on the setting that last had it.
    await expect(form.locator(":focus")).toHaveCount(1);
  });

  test("a stop link's Turn off over the question, with Discard changes focused: focus, and Tab, stay in the question", async ({
    page,
  }) => {
    const t = await turnOffOverTheQuestion(page, {
      by: "a link",
      turnOff: "hangs",
      focusDiscard: true,
    });
    // Discard changes is disabled while Turn off saves: Keep editing has focus.
    await expect(t.keep).toBeFocused();
    for (let i = 0; i < 3; i++) {
      await page.keyboard.press("Tab");
      await expect(t.leave.locator(":focus")).toHaveCount(1);
    }
    await page.keyboard.press("Shift+Tab");
    await expect(t.leave.locator(":focus")).toHaveCount(1);
  });

  test("a stop link's Turn off over the question that never answers: Keep editing still gets out", async ({
    page,
  }) => {
    const t = await turnOffOverTheQuestion(page, { by: "a link", turnOff: "hangs" });
    await t.keep.click();
    await expect(t.leave).toHaveCount(0);
    await expect(page).toHaveURL(new RegExp(`${t.path}$`));
    await expect(t.form.getByRole("region", { name: "Unsaved changes" })).toContainText(
      "Saving 1 change…",
    );
  });

  /**
   * The stop link's page, its Teams held, with the digest changed and
   * saving, held; then, in order, Turn off and a link to Teams, either way
   * round. Turn off's PUT fails, or not, a second after it's sent.
   */
  async function turnOffAndALink(
    page: Page,
    { linkFirst, turnOffFails }: { linkFirst: boolean; turnOffFails: boolean },
  ) {
    const n = await openNotifications(page, 1);
    const [a] = n.teams;
    if (!a) throw new Error("a Team");
    let releaseList = () => {};
    const listGate = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    await page.route("**/api/v1/orgs/*/team-email", async (route) => {
      await listGate;
      return route.fallback();
    });
    let releaseDigest = () => {};
    const digestGate = new Promise<void>((resolve) => {
      releaseDigest = resolve;
    });
    await page.route("**/api/v1/orgs/*/organization-digest", async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      await digestGate;
      return route.fallback();
    });
    const teamPuts: string[] = [];
    await page.route(`**/api/v1/orgs/*/teams/${a.id}/email/me`, async (route) => {
      if (route.request().method() !== "PUT") return route.fallback();
      teamPuts.push(route.request().postData() ?? "");
      await new Promise((r) => setTimeout(r, 1000));
      if (!turnOffFails) return route.fallback();
      return route.fulfill({
        status: 503,
        json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
      });
    });
    await page.goto(`${n.path}?team=${a.id}&stop=routine`);
    await n.often.selectOption("daily");
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.bar).toContainText("Saving 1 change");
    const dialog = page.getByRole("dialog", {
      name: `Turn off Routine updates from the ${a.name} Team?`,
    });
    // The link waits on the digest's save, as does the page behind it.
    if (linkFirst) await orgTab(page, "Teams").click();
    releaseList();
    await dialog.getByRole("button", { name: "Turn off" }).click();
    await expect(dialog).toHaveCount(0);
    if (!linkFirst) await orgTab(page, "Teams").click();
    releaseDigest();
    return { n, a, teamPuts };
  }

  for (const linkFirst of [false, true]) {
    const order = linkFirst
      ? "a link during a save, then Turn off"
      : "Turn off during a save, then a link";
    test(`${order}: it waits for both, and asks when Turn off fails`, async ({ page }) => {
      const { n, a, teamPuts } = await turnOffAndALink(page, { linkFirst, turnOffFails: true });
      // The digest saves, then Turn off's own save fails: the link waits for
      // both, then asks, as Turn off's change isn't saved.
      await expect(n.leave).toBeVisible({ timeout: 10_000 });
      expect(teamPuts).toHaveLength(1);
      await n.leave.getByRole("button", { name: "Keep editing" }).click();
      await expect(page).toHaveURL(new RegExp(`${n.path}$`));
      await expect(n.bar.getByRole("alert")).toHaveText(
        `Your email from the ${a.name} Team didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.`,
      );
      await expect(n.teamSwitch(a.name, "Routine updates")).toHaveAccessibleName(
        `Routine updates from ${a.name} not saved`,
      );
      await expect(
        page.getByText(`Routine updates from the ${a.name} Team turned off.`),
      ).toHaveCount(0);
    });

    test(`${order}: it waits for both, then goes without asking when Turn off saves`, async ({
      page,
    }) => {
      const { n, a, teamPuts } = await turnOffAndALink(page, { linkFirst, turnOffFails: false });
      await expect(page).toHaveURL(new RegExp(`/o/${n.org.slug}/teams$`), { timeout: 10_000 });
      await expect(n.leave).toHaveCount(0);
      expect(teamPuts).toHaveLength(1);
      // Saved before the page went, and said so.
      await expect(
        page.getByText(`Routine updates from the ${a.name} Team turned off.`),
      ).toBeVisible();
      await page.goBack();
      await expect(n.teamSwitch(a.name, "Routine updates")).not.toBeChecked();
      await expect(n.often).toHaveValue("daily");
    });
  }

  test("leaving asks: a link, Back, and Sign out", async ({ page }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams.map((t) => t.name);
    if (!a || !b) throw new Error("two Teams");
    const teamsUrl = new RegExp(`/o/${n.org.slug}/teams$`);
    const here = new RegExp(`${n.path}$`);
    const writes = recordWrites(page);

    await test.step("a link: Keep editing stays, Discard changes goes", async () => {
      await n.teamSwitch(a, "Routine updates").click();
      await n.teamSwitch(b, "Team digest").click();
      await orgTab(page, "Teams").click();
      await expect(n.leave).toContainText(
        "You have 2 unsaved changes on Notifications. If you leave, they’re discarded.",
      );
      await expect(n.leave.getByRole("button", { name: "Keep editing" })).toBeFocused();
      await page.keyboard.press("Enter");
      await expect(n.leave).toHaveCount(0);
      await expect(page).toHaveURL(here);
      await expect(n.teamSwitch(a, "Routine updates")).not.toBeChecked();

      await orgTab(page, "Teams").click();
      await n.leave.getByRole("button", { name: "Discard changes" }).click();
      await expect(page).toHaveURL(teamsUrl);
      expect(writes).toEqual([]);
    });

    await test.step("Back: Keep editing stays on the form's entry, Discard changes goes back", async () => {
      await orgTab(page, "Notifications").click();
      await expect(n.teamSwitch(a, "Routine updates")).toBeChecked();
      await n.teamSwitch(a, "Routine updates").click();
      await page.goBack();
      await expect(n.leave).toBeVisible();
      await n.leave.getByRole("button", { name: "Keep editing" }).click();
      await expect(page).toHaveURL(here);
      await expect(n.teamSwitch(a, "Routine updates")).not.toBeChecked();
      await page.goBack();
      await n.leave.getByRole("button", { name: "Discard changes" }).click();
      await expect(page).toHaveURL(teamsUrl);
      await page.goForward();
      await expect(n.teamSwitch(a, "Routine updates")).toBeChecked();
      await expect(n.bar).toHaveCount(0);
      expect(writes).toEqual([]);
    });

    await test.step("Save and leave saves every change, then goes", async () => {
      await n.teamSwitch(a, "Routine updates").click();
      await n.teamSwitch(b, "Routine updates").click();
      await orgTab(page, "Teams").click();
      await n.leave.getByRole("button", { name: "Save and leave" }).click();
      await expect(page).toHaveURL(teamsUrl);
      expect(writes).toHaveLength(2);
      await orgTab(page, "Notifications").click();
      await expect(n.teamSwitch(a, "Routine updates")).not.toBeChecked();
      await expect(n.teamSwitch(b, "Routine updates")).not.toBeChecked();
    });

    await test.step("Sign out asks before it ends the session", async () => {
      await n.teamSwitch(a, "Team digest").click();
      const signOut = async () => {
        await page.getByRole("button", { name: "Account menu" }).click();
        await page.getByRole("menuitem", { name: "Sign out" }).click();
      };
      await signOut();
      await expect(n.leave).toBeVisible();
      await n.leave.getByRole("button", { name: "Keep editing" }).click();
      await expect(n.teamSwitch(a, "Team digest")).not.toBeChecked();
      expect(writes).toHaveLength(2);
      await signOut();
      await n.leave.getByRole("button", { name: "Save and leave" }).click();
      await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
      expect(writes.slice(2)).toEqual([
        expect.stringMatching(/\/email\/me$/),
        expect.stringMatching(/^POST .*\/auth\/logout$/),
      ]);
    });
  });

  test("with the keyboard only: Tab from the last Team reaches Discard, then Save", async ({
    page,
  }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams.map((t) => t.name);
    if (!a || !b) throw new Error("two Teams");
    await n.teamSwitch(a, "Routine updates").click();
    // The last setting: the last Team's last switch, locked on but focusable.
    await n.teamSwitch(b, "Needs attention").focus();
    await page.keyboard.press("Tab");
    await expect(n.bar.getByRole("button", { name: "Discard" })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(n.bar.getByRole("button", { name: "Save" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(n.status).toHaveText("Saved 1 change.");
  });

  test("has no axe violations with changes unsaved, or after a save that partly failed, in either theme", async ({
    page,
  }) => {
    const n = await openNotifications(page);
    const [a, b] = n.teams;
    if (!a || !b) throw new Error("two Teams");
    await n.teamSwitch(a.name, "Routine updates").click();
    await n.often.selectOption("weekly");
    await expect(n.bar).toContainText("2 unsaved changes");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await page.route(`**/api/v1/orgs/*/teams/${b.id}/email/me`, (route) =>
      route.request().method() === "PUT"
        ? route.fulfill({
            status: 503,
            json: { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          })
        : route.fallback(),
    );
    await n.teamSwitch(b.name, "Team digest").click();
    await n.bar.getByRole("button", { name: "Save" }).click();
    await expect(n.bar.getByRole("alert")).toContainText("Saved 2 of 3 changes.");
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });

  // The owner's first worry: a long list of Teams, and the Save out of sight.
  for (const width of [1280, 390]) {
    test(`the bar stays in view down a long list of Teams, at ${String(width)}px`, async ({
      page,
    }) => {
      test.setTimeout(90_000);
      // Signed in at the usual width, as the sidebar is a drawer on a phone.
      const n = await openNotifications(page, 30);
      await page.setViewportSize({ width, height: 640 });
      const first = n.teams[0]?.name ?? "";
      const last = n.teams.at(-1)?.name ?? "";
      await expect(n.row(last)).toBeAttached();
      // A change at the top of the list.
      await n.teamSwitch(first, "Routine updates").click();
      await expect(n.bar).toBeVisible();

      const { height, headerBottom, stops } = await page.evaluate(async () => {
        const form = document.querySelector('form[aria-label="Notifications"]');
        const header = document.querySelector("header");
        if (!form || !header) throw new Error("No form or top bar");
        const max = document.documentElement.scrollHeight - window.innerHeight;
        const out: {
          y: number;
          form: { top: number; bottom: number };
          bar: { top: number; bottom: number; height: number } | null;
        }[] = [];
        for (let y = 0; ; y = Math.min(max, y + 61)) {
          window.scrollTo(0, y);
          await new Promise((r) => requestAnimationFrame(r));
          const bar = form.querySelector("[data-save-bar]")?.getBoundingClientRect();
          const f = form.getBoundingClientRect();
          out.push({
            y,
            form: { top: f.top, bottom: f.bottom },
            bar: bar ? { top: bar.top, bottom: bar.bottom, height: bar.height } : null,
          });
          if (y === max) break;
        }
        return {
          height: window.innerHeight,
          headerBottom: header.getBoundingClientRect().bottom,
          stops: out,
        };
      });
      const formHeight = (stops[0]?.form.bottom ?? 0) - (stops[0]?.form.top ?? 0);
      expect(formHeight, "the list is several windows long").toBeGreaterThan(height * 3);
      let checked = 0;
      for (const { y, form, bar: b } of stops) {
        if (!(form.top < height && form.bottom > headerBottom)) continue;
        expect(b, `the bar at ${String(y)}`).not.toBeNull();
        if (!b) continue;
        // Inside the form, which it never leaves.
        expect(b.bottom).toBeLessThanOrEqual(form.bottom + 0.5);
        // Wherever enough of the form is on screen to hold it, it's wholly
        // in the window, under the top bar. (Sticky can't do more as the
        // form's last pixels scroll away under the top bar: there, the
        // Subscriptions are what's on screen.)
        if (form.bottom - headerBottom < b.height) continue;
        expect(b.top, `the bar's top at ${String(y)}`).toBeGreaterThanOrEqual(headerBottom - 0.5);
        expect(b.bottom, `the bar's bottom at ${String(y)}`).toBeLessThanOrEqual(height + 0.5);
        checked++;
      }
      expect(checked, "stops down the list").toBeGreaterThan(10);

      // A change at the end of the list: its switch stays clear of the bar.
      const lastSwitch = n.teamSwitch(last, "Team digest");
      await lastSwitch.scrollIntoViewIfNeeded();
      await lastSwitch.click();
      await expect(n.bar).toContainText("2 unsaved changes");
      const switchBox = await lastSwitch.boundingBox();
      const barBox = await n.bar.boundingBox();
      expect((switchBox?.y ?? 0) + (switchBox?.height ?? 0)).toBeLessThanOrEqual(barBox?.y ?? 0);
      await expect(n.bar).toBeInViewport({ ratio: 1 });
      if (width === 390) {
        // One row on a phone: the count, Discard and Save.
        const rows = await n.bar.evaluate((el) =>
          [...el.querySelectorAll("p, button")].map((c) => {
            const r = c.getBoundingClientRect();
            return Math.round(r.top + r.height / 2);
          }),
        );
        expect(rows).toHaveLength(3);
        for (const middle of rows) expect(Math.abs(middle - (rows[0] ?? 0))).toBeLessThanOrEqual(2);
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
      }
    });
  }
});
