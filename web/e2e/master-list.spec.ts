import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

const DAY_MS = 24 * 60 * 60 * 1000;

/**
 * How many days the master list, its clock fixed at now, says Contoso
 * Build Pipeline's client secret expires in. The fake Graph seeds it 6
 * days after the start of the UTC day it first sees the tenant
 * (fakegraph.go), which may be an earlier day, and the list rounds to
 * whole days (labels.ts), so the count comes from the expiry the API
 * returns.
 */
async function buildPipelineDays(page: Page, slug: string, now: number) {
  const res = await page.request.get(
    `/api/v1/orgs/${slug}/app-registrations?q=${encodeURIComponent("Contoso Build Pipeline")}`,
  );
  expect(res.status()).toBe(200);
  const { appRegistrations } = (await res.json()) as {
    appRegistrations: { displayName: string; nextExpiryAt: string | null }[];
  };
  const app = appRegistrations.find((a) => a.displayName === "Contoso Build Pipeline");
  if (!app?.nextExpiryAt) throw new Error("Contoso Build Pipeline has no next expiry");
  return Math.round((Date.parse(app.nextExpiryAt) - now) / DAY_MS);
}

// The fake Graph's connections. In fake mode any tenant ID works with one,
// as a copy of that fake tenant, so each run registers Entra tenants of its
// own. Contoso is Tenant-wide, with six app registrations; Fabrikam is
// Owned-only, with three.
const fakeContoso = {
  name: "Contoso",
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};
const fakeFabrikam = {
  name: "Fabrikam",
  clientId: "6c1d2e3f-4051-4b62-9c73-d8e9f0a1b2c3",
  clientSecret: "fake-fabrikam-connection-secret",
};

/**
 * Registers a copy of a fake tenant in the Organization open in page, and
 * waits on the master list until the worker has synced it, so the list has
 * total app registrations.
 */
async function registerFakeTenant(
  page: Page,
  org: { slug: string },
  tenant: typeof fakeContoso,
  total: number,
) {
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(randomUUID());
  await form.getByLabel("Display name").fill(`${tenant.name} ${org.slug}`);
  await form.getByLabel("Client ID").fill(tenant.clientId);
  await form.getByLabel("Client secret").fill(tenant.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();

  // The worker syncs it within seconds.
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText(`${String(total)} app registrations`, {
      timeout: 2_000,
    });
  }).toPass({ timeout: 45_000 });
}

/** Registers a copy of fake Contoso, with its six app registrations. */
async function registerFakeContoso(page: Page, org: { slug: string }) {
  await registerFakeTenant(page, org, fakeContoso, 6);
}

test("filter the master list, open an app registration, edit its Note and refresh it", async ({
  page,
}) => {
  const org = unique("E2E Master");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await registerFakeContoso(page, org);
  const status = page.getByRole("status");

  // Filter: only the payroll API has an expired client secret.
  const moreFilters = page.getByRole("button", { name: "More filters" });
  await moreFilters.click();
  // Its controls line up in each row, however their labels wrap (#405).
  const more = page.locator(`[id="${(await moreFilters.getAttribute("aria-controls")) ?? ""}"]`);
  const boxes = await more
    .locator("input, select")
    .evaluateAll((els) => els.map((e) => e.getBoundingClientRect().toJSON() as DOMRect));
  expect(boxes.length).toBeGreaterThan(1);
  for (const a of boxes) {
    for (const b of boxes) {
      if (a.top < b.bottom && b.top < a.bottom) {
        expect(Math.abs(a.bottom - b.bottom), "controls in a row end at one line").toBeLessThan(1);
      }
    }
  }
  await page.getByRole("combobox", { name: "Expired client secrets" }).selectOption("yes");
  await expect(status).toHaveText("1 app registration · matching these filters");
  await expect(page).toHaveURL(/hasExpiredClientSecrets=true/);
  const row = page.getByRole("row", { name: /Contoso Payroll API/ });
  await expect(row).toContainText("Unclaimed");
  await row.getByRole("button", { name: "Show the client secrets of Contoso Payroll API" }).click();
  await expect(page.getByRole("cell", { name: "payroll-old", exact: true })).toBeVisible();

  // The filter survives a reload, so it can be shared.
  await page.reload();
  await expect(status).toHaveText("1 app registration · matching these filters");

  // Open it and write its Note.
  await row.getByRole("link", { name: "Contoso Payroll API", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
  await page.getByRole("tab", { name: "Details" }).click();
  await page.getByRole("button", { name: "Add a Note on Contoso Payroll API" }).click();
  const editor = page.getByRole("form", { name: "Edit the Note on Contoso Payroll API" });
  await editor.getByRole("textbox").fill("Ask **the payroll team** first. <b>not bold</b>");
  await editor.getByRole("button", { name: "Save Note" }).click();
  const note = page.getByRole("region", { name: "Note on Contoso Payroll API" });
  await expect(note.locator("strong")).toHaveText("the payroll team");
  await expect(note.locator("b")).toHaveCount(0);
  await expect(note).toContainText("by Avery Operator");

  // Refresh it from Entra, once.
  const refresh = async () => {
    await page.getByRole("button", { name: "More actions for Contoso Payroll API" }).click();
    await page.getByRole("menuitem", { name: "Refresh from Entra" }).click();
  };
  await refresh();
  await expect(page.getByText("Refreshed from Entra.")).toBeVisible();
  await expect(page.getByText("Last refreshed")).toBeVisible();
  await refresh();
  await expect(page.getByText(/at most once every 10 seconds/)).toBeVisible();

  // The edit is audited.
  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row").filter({ hasText: /Edited the Note on Contoso Payroll API/ }),
  ).toBeVisible();
});

test("search the master list: words in any order, accents, an application ID, and the closest to a typo", async ({
  page,
}) => {
  const org = unique("E2E Master search");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await registerFakeContoso(page, org);
  const status = page.getByRole("status");
  const box = page.getByRole("searchbox", { name: "Search app registrations" });
  const sort = page.getByRole("combobox", { name: "Sort" });

  // Every word, in any order, ignoring case and accents, each marked.
  await box.fill("api PÄYROLL");
  await expect(status).toHaveText("1 of 6 app registrations · “api PÄYROLL”");
  const payroll = page.getByRole("link", { name: "Contoso Payroll API", exact: true });
  await expect(payroll.locator("mark")).toHaveText(["Payroll", "API"]);
  await expect(sort).toHaveValue("best");

  // An application (client) ID, or part of it, in any case.
  const res = await page.request.get(
    `/api/v1/orgs/${org.slug}/app-registrations?name=${encodeURIComponent("HR Portal")}`,
  );
  expect(res.status()).toBe(200);
  const { appRegistrations } = (await res.json()) as { appRegistrations: { appId: string }[] };
  const appId = appRegistrations[0]?.appId;
  if (!appId) throw new Error("Contoso HR Portal has no application ID");
  const part = appId.slice(0, 13).toUpperCase();
  await box.fill(part);
  await expect(status).toHaveText(`1 of 6 app registrations · “${part}”`);
  await expect(page.getByRole("link", { name: "Contoso HR Portal", exact: true })).toBeVisible();

  // A typo: nothing matches, so the closest, said to be close, not counted.
  await box.fill("payrolk");
  await expect(page.getByText("Nothing matches “payrolk” exactly. These are close.")).toBeVisible();
  await expect(status).toHaveText("0 of 6 app registrations · “payrolk” · showing the closest");
  await expect(payroll).toBeVisible();
  await expect(payroll.locator("mark")).toHaveCount(0);

  // Nothing close: Clear search empties the box, and focus goes back to it.
  await box.fill("qzxwv");
  await expect(page.getByText("No app registration matches “qzxwv”")).toBeVisible();
  await page.getByRole("button", { name: "Clear search", exact: true }).last().click();
  await expect(status).toHaveText("6 app registrations");
  await expect(box).toHaveValue("");
  await expect(box).toBeFocused();
  await expect(page).not.toHaveURL(/[?&]name=/);
});

test("a claimed app registration with an unbound client secret is Partially managed, wherever it's counted", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const org = unique("E2E Management");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  await registerFakeContoso(page, org);

  // Payroll API has one client secret that works and one that's expired,
  // which doesn't count. Claimed, with neither bound, it's Partially
  // managed by the one.
  const row = page.getByRole("row", { name: /Contoso Payroll API/ });
  await expect(row).toContainText("Unmanaged");
  await row.getByRole("button", { name: "Claim Contoso Payroll API" }).click();
  await page
    .getByRole("dialog", { name: "Claim the app registration Contoso Payroll API" })
    .getByRole("button", { name: "Claim for this Team" })
    .click();
  await expect(row.getByRole("button", { name: "Release Contoso Payroll API" })).toBeVisible();
  await expect(row).toContainText("Partially managed");
  await expect(row).toContainText("No Rotation bindings · 1 unmanaged");

  // The Management filter keeps it alone.
  const status = page.getByRole("status");
  await page.getByRole("combobox", { name: "Management" }).selectOption("Partially managed");
  await expect(status).toHaveText("1 app registration · matching these filters");
  await expect(
    page.getByRole("button", { name: "Remove filter: Partially managed" }),
  ).toBeVisible();
  await page.reload();
  await expect(status).toHaveText("1 app registration · matching these filters");
  // Managed keeps only the Entra connection's, by its Self-rotation.
  await page.getByRole("combobox", { name: "Management" }).selectOption("Managed");
  await expect(status).toHaveText("1 app registration · matching these filters");
  await expect(row).toHaveCount(0);
  await page.getByRole("combobox", { name: "Management" }).selectOption("Partially managed");

  // Its count opens its client secrets, where the header says how many.
  await row.getByRole("link", { name: "1 unmanaged client secret of Contoso Payroll API" }).click();
  await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
  await expect(page.getByRole("tab", { name: /^Client secrets/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(page.getByRole("main").locator("header").first()).toContainText(
    "Partially managed · 1 unmanaged",
  );
  await expect(
    page.getByRole("tabpanel", { name: /^Client secrets/ }).getByRole("status"),
  ).toHaveText("2 client secrets · 1 unmanaged, working · 1 unmanaged, expired");

  // The Overview counts it, and the Team's header its expired client secret.
  await orgTab(page, "Overview").click();
  await expect(
    page.getByRole("link", { name: /^Unmanaged app registrations\b/ }),
  ).toHaveAccessibleName(/, 1 of them Partially managed$/);
  await orgTab(page, "Teams").click();
  await page.getByRole("link", { name: team }).click();
  await page
    .getByRole("main")
    .locator("header")
    .first()
    .getByRole("link", { name: /^1 expired unmanaged client secret, / })
    .click();
  await expect(status).toHaveText(/^1 app registration · /);
  await expect(page.getByRole("row", { name: /Contoso Payroll API/ })).toBeVisible();
});

test.describe("at 1280px", () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  test("every master list row is its name over one line of its Pills and Entra tenant, with a claimed one’s Rotation bindings after them", async ({
    page,
  }) => {
    test.setTimeout(90_000);
    const org = unique("E2E Rows");
    const team = `Payments ${org.suffix.slice(-6)}`;
    // The browser's clock stays at now, so each "Expires in" counts from
    // the same moment as the expected one (buildPipelineDays).
    const now = Date.now();
    await page.clock.setFixedTime(now);
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    await orgTab(page, "Teams").click();
    await page.getByRole("button", { name: "Create a Team" }).click();
    await page.getByRole("textbox", { name: "Team name" }).fill(team);
    await page.getByRole("button", { name: "Create Team" }).click();
    await expect(page.getByRole("heading", { name: team })).toBeVisible();
    // Both write modes, so Write access has its longer values too.
    await registerFakeContoso(page, org);
    await registerFakeTenant(page, org, fakeFabrikam, 9);

    // Avery, an Organization admin, claims one, so the list has both kinds.
    const claimed = page.getByRole("row", { name: /Contoso Payroll API/ });
    await claimed.getByRole("button", { name: "Claim Contoso Payroll API" }).click();
    await page
      .getByRole("dialog", { name: "Claim the app registration Contoso Payroll API" })
      .getByRole("button", { name: "Claim for this Team" })
      .click();
    await expect(
      claimed.getByRole("button", { name: "Release Contoso Payroll API" }),
    ).toBeVisible();
    const unclaimed = page.getByRole("row", { name: /Contoso HR Portal/ });
    await expect(unclaimed.getByRole("button", { name: "Claim Contoso HR Portal" })).toBeVisible();
    await expect(
      unclaimed.getByRole("button", { name: "Request Contoso HR Portal" }),
    ).toBeVisible();

    const rows = page.getByRole("table").locator("tbody > tr");
    await expect(rows).toHaveCount(9);
    // Only a claimed one says it has no Rotation bindings.
    await expect(claimed).toContainText("No Rotation bindings");
    const others = rows.filter({ hasNotText: "No Rotation bindings" });
    await expect(others).toHaveCount(8);
    const heights = await others.evaluateAll((trs) =>
      trs.map((tr) => tr.getBoundingClientRect().height),
    );
    const heightOf = async (row: typeof claimed) => {
      const box = await row.boundingBox();
      if (!box) throw new Error("the row isn't rendered");
      return box.height;
    };
    // Two lines: the name, of 20px, and under it the line of 22px Pills
    // and the Entra tenant (direction.md, Detail page layout), 64px. This
    // test names its Entra tenants with its Organization's slug, about 30
    // characters, so a tenant can take the line after the Pills: three
    // lines, but never four.
    for (const h of heights) expect(h).toBeLessThanOrEqual(64 + 18 + 2);
    expect(Math.min(...heights)).toBeLessThanOrEqual(64 + 2);
    // The claimed one, Partially managed, says so after its Entra tenant,
    // each part of it one line of 16px: "No Rotation bindings · 1 unmanaged".
    await expect(claimed).toContainText("No Rotation bindings · 1 unmanaged");
    const part = claimed.getByText(/^No Rotation bindings/);
    expect((await part.boundingBox())?.height).toBeLessThanOrEqual(16 + 2);
    // Its Entra tenant and its Rotation bindings take a line each at most,
    // so it's no more than two lines taller.
    expect((await heightOf(claimed)) - (await heightOf(unclaimed))).toBeLessThanOrEqual(
      2 * (18 + 2),
    );
    expect(await heightOf(claimed)).toBeLessThanOrEqual(64 + 2 * (18 + 2));

    // Beside the sidebar, every column fits: nothing scrolls sideways.
    await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
    const table = page.getByRole("table");
    const fit = await table.evaluate((t) => {
      const wrap = t.parentElement as HTMLElement;
      return { scrollWidth: wrap.scrollWidth, clientWidth: wrap.clientWidth };
    });
    expect(fit.scrollWidth).toBeLessThanOrEqual(fit.clientWidth);
    // Every name is whole: on a line of its own, nothing takes its room. A
    // name is its Name's one link (direction.md, Names), which has a title
    // only while it's cut.
    // The name's cell is marked, wherever the box and the expander put it.
    const names = table.locator('tbody > tr > td[data-cell="name"] > [data-name]');
    await expect(names).toHaveCount(9);
    const cut = await names.evaluateAll((spans) =>
      spans
        .filter((n) => n.hasAttribute("title") || n.firstElementChild?.tagName !== "A")
        .map((n) => n.textContent),
    );
    expect(cut).toEqual([]);
    // Every pill in the rows shows its text whole, none cut short or cut
    // off by its cell, and none on its name's line.
    const pills = table.locator("tbody .rounded-pill");
    expect(await pills.count()).toBeGreaterThanOrEqual(18);
    const cutPills = await pills.evaluateAll((els) =>
      els
        .filter((p) => {
          const cell = p.closest("td") as HTMLElement;
          const box = p.getBoundingClientRect();
          const cellBox = cell.getBoundingClientRect();
          const name = cell.querySelector(":scope > [data-name]");
          return (
            p.scrollWidth > p.clientWidth + 1 ||
            box.right > cellBox.right + 1 ||
            box.left < cellBox.left - 1 ||
            (name !== null && box.top < name.getBoundingClientRect().bottom - 1)
          );
        })
        .map((p) => p.textContent),
    );
    expect(cutPills).toEqual([]);
    const overflowing = await names.evaluateAll((spans) =>
      spans
        .map((n) => n.closest("td") as HTMLElement)
        .filter((cell) => cell.scrollWidth > cell.clientWidth + 1)
        .map((cell) => cell.textContent),
    );
    expect(overflowing).toEqual([]);

    // Narrower, as on a tablet (the sidebar still shows) and a phone (it's a
    // drawer), the page never scrolls sideways, even with Owned-only
    // answers in the rows, and each row's next expiry and actions show
    // without scrolling the table.
    const days = await buildPipelineDays(page, org.slug, now);
    for (const width of [1024, 390, 320]) {
      // Tall enough for every row, so nothing needs scrolling into view.
      await page.setViewportSize({ width, height: 1600 });
      await expect
        .poll(() => page.evaluate(() => document.documentElement.scrollWidth))
        .toBe(width);
      // The actions stay put while a table scrolls sideways, so each row's
      // name, and everything under it, is clear of them, with room to spare
      // for fonts that render wider, as Linux's do in CI.
      // Every row's name cell is found, by its mark, so no row passes for
      // want of one.
      const covered = () =>
        page
          .getByRole("table")
          .first()
          .evaluate((t) => {
            const rows = [...t.querySelectorAll(":scope > tbody > tr")].filter(
              (tr) => tr.children.length >= 3,
            );
            const names = rows.map((tr) => tr.querySelector(':scope > td[data-cell="name"]'));
            return {
              rows: rows.length,
              names: names.filter((n) => n !== null).length,
              tight: rows.flatMap((tr, i) => {
                const actions = (tr.lastElementChild as HTMLElement).getBoundingClientRect().left;
                return [...(names[i]?.querySelectorAll("a, span, button") ?? [])]
                  .filter((el) => el.getClientRects().length > 0)
                  .map((el) => ({
                    text: el.textContent,
                    spare: Math.round(actions - el.getBoundingClientRect().right),
                  }))
                  .filter((el) => el.spare < 8);
              }),
            };
          });
      // Polled, as the list lays itself out again for its new width.
      await expect
        .poll(covered, { message: `at ${String(width)}px` })
        .toEqual({ rows: 9, names: 9, tight: [] });
      const soonest = page.getByRole("row", { name: /Contoso Build Pipeline/ });
      await expect(soonest.getByText(`Expires in ${String(days)} days`)).toBeInViewport({
        ratio: 1,
      });
      await expect(
        soonest.getByRole("button", { name: "Claim Contoso Build Pipeline" }),
      ).toBeInViewport({ ratio: 1 });
      await expect(
        soonest.getByRole("button", { name: "Request Contoso Build Pipeline" }),
      ).toBeInViewport({ ratio: 1 });
      const fabrikam = page.getByRole("row", { name: /Fabrikam Website/ });
      await expect(fabrikam.getByText(/^Expires in/)).toBeInViewport({ ratio: 1 });
      // The Entra tenant shows under the name, at every width, so the same
      // name in two tenants reads as two rows.
      await expect(soonest.getByText(`Contoso ${org.slug}`)).toBeInViewport({ ratio: 1 });
      await expect(fabrikam.getByText(`Fabrikam ${org.slug}`)).toBeInViewport({ ratio: 1 });
    }

    // On the phone, expanding a row never widens the table: its wide
    // client secrets table scrolls on its own, and every row's pills stay
    // whole, clear of the actions.
    const pipeline = page.getByRole("row", { name: /Contoso Build Pipeline/ });
    await pipeline
      .getByRole("button", { name: "Show the client secrets of Contoso Build Pipeline" })
      .click();
    const outer = page.getByRole("table").first();
    await expect(outer.locator("table")).toBeVisible();
    const outerFit = await outer.evaluate((t) => {
      const wrap = t.parentElement as HTMLElement;
      return { scrollWidth: wrap.scrollWidth, clientWidth: wrap.clientWidth };
    });
    expect(outerFit.scrollWidth).toBeLessThanOrEqual(outerFit.clientWidth);
    // Every row's name cell, by its mark: on a phone the second, as the
    // expander is under the box (bulk-actions.md §11.2).
    const nameCells = outer.locator(':scope > tbody > tr > td[data-cell="name"]');
    await expect(nameCells).toHaveCount(9);
    const rowPills = nameCells.locator(".rounded-pill");
    expect(await rowPills.count()).toBeGreaterThanOrEqual(18);
    const cutOnPhone = await rowPills.evaluateAll((els) =>
      els
        .filter((p) => {
          const cell = p.closest("td") as HTMLElement;
          const box = p.getBoundingClientRect();
          const cellBox = cell.getBoundingClientRect();
          return p.scrollWidth > p.clientWidth + 1 || box.right > cellBox.right + 1;
        })
        .map((p) => p.textContent),
    );
    expect(cutOnPhone).toEqual([]);
    await pipeline
      .getByRole("button", { name: "Hide the client secrets of Contoso Build Pipeline" })
      .click();

    // On the phone, +N shows the rest of a row's pills when tapped.
    const connection = page.getByRole("row", { name: /Lookout Entra connection/ }).first();
    await connection.getByRole("button", { name: /^2 more:/ }).click();
    await expect(
      page.getByRole("dialog", { name: /^More about Lookout Entra connection/ }),
    ).toBeVisible();
  });
});
