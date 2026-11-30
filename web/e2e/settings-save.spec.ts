import { expect, test, type Page, type Request } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// One way to save settings (docs/design/direction.md §3, Saving settings): a
// setting changes nothing until it's saved; a page, or a tab, has one save
// bar, there only while something isn't saved; leaving with changes unsaved
// asks first. Each form as its slice moves onto it (#388): Defaults first.

/** Signs in as an Organization admin of a new Organization, and opens its Defaults. */
async function openDefaults(page: Page) {
  const org = unique("E2E Save");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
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
    // Two entries back: the operator console, which opened the Organization.
    await expect(page).toHaveURL(/\/platform$/);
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
  async function scrollThrough(page: Page) {
    return page.evaluate(async () => {
      const form = document.querySelector('form[aria-label="Organization defaults"]');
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
