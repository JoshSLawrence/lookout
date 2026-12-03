import { randomUUID } from "node:crypto";

import { expect, test, type Browser, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, csrf, fakeContoso, inviteDana, signIn, unique } from "./helpers";

// Selection and bulk actions on the app registration lists (#400, slice 3
// of docs/design/proposals/bulk-actions.md): tick rows, select all that
// match, clean up their expired client secrets in one action, watch it run
// and read each row's result. The fake Graph's Contoso has six app
// registrations, one of them, its Payroll API, with an expired client
// secret; each Organization registers five copies, so its master list has
// 30, more than a page, and five expired client secrets, which the test
// claims for a Team so they can be cleaned up.

interface AppRegistrations {
  appRegistrations: { id: string; displayName: string }[];
  total: number;
}

/** Copies of fake Contoso each Organization registers. */
const COPIES = 5;

/**
 * Signs in as an Organization admin of a new Organization with a Team,
 * Payments, and five synced copies of fake Contoso, whose Payroll APIs
 * Payments has claimed, unless claimPayrolls is false. Set up through the
 * API.
 */
async function setUp(page: Page, { claimPayrolls = true } = {}) {
  const org = unique("E2E Bulk");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const api = `/api/v1/orgs/${org.slug}`;
  const headers = await csrf(page);
  const team = await page.request.post(`${api}/teams`, { headers, data: { name: "Payments" } });
  expect(team.status()).toBe(201);
  const { id: teamId } = (await team.json()) as { id: string };
  for (let i = 1; i <= COPIES; i++) {
    const registered = await page.request.post(`${api}/entra-tenants`, {
      headers,
      data: {
        tenantId: randomUUID(),
        displayName: `Contoso ${String(i)}`,
        clientId: fakeContoso.clientId,
        clientSecret: fakeContoso.clientSecret,
      },
    });
    expect(registered.status()).toBe(201);
  }
  const list = async (query = "") =>
    (await (
      await page.request.get(`${api}/app-registrations?limit=100${query}`)
    ).json()) as AppRegistrations;
  // The worker syncs them within seconds.
  await expect.poll(async () => (await list()).total, { timeout: 60_000 }).toBe(6 * COPIES);
  const payrolls = (await list("&name=Payroll")).appRegistrations;
  expect(payrolls).toHaveLength(COPIES);
  for (const p of claimPayrolls ? payrolls : []) {
    const claimed = await page.request.post(`${api}/app-registrations/${p.id}/claim`, {
      headers,
      data: { teamId },
    });
    expect(claimed.status()).toBe(200);
  }
  return { org, api, list, o: `/o/${org.slug}`, teamId };
}

/** The master list's status line, which counts it: the first, before the selection's. */
const listStatus = (page: Page) => page.getByRole("main").getByRole("status").first();

/** The selection toolbar. */
const bar = (page: Page) =>
  page.getByRole("toolbar", { name: "Actions for the selected app registrations" });

/** The master list's rows, without the heading's. */
const rows = (page: Page) => page.getByRole("main").locator("table > tbody > tr");

async function openList(page: Page, o: string, query = "") {
  await page.goto(`${o}/app-registrations${query}`);
  await expect(rows(page).first().getByRole("checkbox")).toBeVisible();
}

test("tick rows, and the bar takes the status line's place without moving the table", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { o } = await setUp(page);
  await openList(page, o);
  await expect(listStatus(page)).toHaveText("30 app registrations");
  const firstRow = rows(page).first();
  const before = await firstRow.boundingBox();

  await rows(page).nth(0).getByRole("checkbox").check();
  await rows(page).nth(2).getByRole("checkbox").check();
  // Shift and a click ticks the rows between.
  await rows(page)
    .nth(4)
    .getByRole("checkbox")
    .click({ modifiers: ["Shift"] });
  await expect(bar(page)).toContainText("4 selected");
  await expect(rows(page).nth(3).getByRole("checkbox")).toBeChecked();
  await expect(rows(page).nth(1).getByRole("checkbox")).not.toBeChecked();
  // Nothing moved.
  expect((await firstRow.boundingBox())?.y).toBe(before?.y);
  // The heading's box is a dash.
  const heading = page.getByRole("checkbox", { name: "Select all 25 shown" });
  expect(await heading.evaluate((el) => (el as HTMLInputElement).indeterminate)).toBe(true);
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  await bar(page).getByRole("button", { name: "Clear" }).click();
  await expect(bar(page)).toBeHidden();
  await expect(listStatus(page)).toHaveText("30 app registrations");
});

test("select all that match, clean up their expired client secrets, and see each result", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { o, list } = await setUp(page);
  await openList(page, o);

  // The heading's box: the rows shown. Then the rest, by number.
  await page.getByRole("checkbox", { name: "Select all 25 shown" }).check();
  await expect(bar(page)).toContainText("All 25 shown are selected.");
  await bar(page).getByRole("button", { name: "Select all 30 app registrations" }).click();
  await expect(bar(page)).toContainText("All 30 app registrations are selected.");
  // Show 25 more: the new rows arrive ticked.
  await page.getByRole("button", { name: "Show 5 more" }).click();
  await expect(rows(page)).toHaveCount(30);
  await expect(rows(page).nth(29).getByRole("checkbox")).toBeChecked();

  await bar(page).getByRole("button", { name: "Clean up expired…" }).click();
  const dialog = page.getByRole("dialog", { name: "Clean up expired client secrets" });
  const phrase = dialog.getByRole("textbox", {
    name: /Type clean up 5 expired client secrets to confirm/,
  });
  await expect(phrase).toBeFocused();
  await expect(dialog).toContainText(
    "Lookout deletes 5 expired client secrets from 5 app registrations in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.",
  );
  await expect(dialog).toContainText("25 of the 30 selected are skipped");
  // A count opens the names behind it.
  await dialog
    .getByRole("button", { name: /^5 app registrations: A connection's app registration/ })
    .click();
  const names = page.getByRole("dialog", { name: /^The 5 app registrations skipped/ });
  await expect(names.getByText("Lookout Entra connection")).toHaveCount(5);
  await page.keyboard.press("Escape");
  await expect(names).toBeHidden();
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);

  // Enter does nothing until the phrase is typed.
  const verb = dialog.getByRole("button", { name: "Delete 5 client secrets" });
  await expect(verb).toHaveAttribute("aria-disabled", "true");
  await phrase.press("Enter");
  await expect(dialog).toBeVisible();
  await phrase.fill("Clean up 5 expired client SECRETS");
  await phrase.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(bar(page)).toBeHidden();

  // The line counts it, and becomes its result.
  // The line, rather than its words in the hidden status line.
  await expect(
    page.locator("b", { hasText: "Cleaned up 5 expired client secrets on 5 app registrations." }),
  ).toBeVisible({
    timeout: 60_000,
  });
  // The list's filter falls with it.
  await expect
    .poll(async () => (await list("&hasExpiredUnmanagedClientSecrets=true")).total)
    .toBe(0);

  await page.getByRole("link", { name: "See each result" }).click();
  await expect(
    page.getByRole("heading", { level: 1, name: "Clean up expired client secrets" }),
  ).toBeVisible();
  await expect(page.getByRole("main")).toContainText("Finished");
  await expect(listStatus(page)).toHaveText("30 app registrations · 5 done · 25 skipped");
  await page.getByRole("button", { name: "Done, 5" }).click();
  await expect(page).toHaveURL(/\?outcome=done$/);
  const done = page
    .getByRole("table", { name: "Each row of the bulk action" })
    .locator("tbody > tr");
  await expect(done).toHaveCount(COPIES);
  await expect(done.first()).toContainText("Contoso Payroll API");
  await expect(done.first()).toContainText("Deleted 1 client secret.");
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
});

test("the owner's workflow: select all, claim them for a Team, then clean up from the Team's", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { o, list } = await setUp(page, { claimPayrolls: false });
  await openList(page, o);
  await page.getByRole("checkbox", { name: "Select all 25 shown" }).check();
  await bar(page).getByRole("button", { name: "Select all 30 app registrations" }).click();

  // Before they're claimed, Clean up expired skips them, saying to claim first.
  await bar(page).getByRole("button", { name: "Clean up expired…" }).click();
  const before = page.getByRole("dialog", { name: "None of the 30 selected can be cleaned up" });
  await expect(before).toContainText("Not claimed by a Team. Claim it first.");
  await before.getByRole("button", { name: "Close" }).click();

  // An Organization admin claims them all for Payments: no ownership checked.
  await bar(page).getByRole("button", { name: "Claim…" }).click();
  const claim = page.getByRole("dialog", { name: "Claim 25 app registrations" });
  await expect(claim).toContainText(
    "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied.",
  );
  await expect(claim).toContainText("5 of the 30 selected are skipped");
  // No Team is chosen for them: the phrase names the one chosen.
  const team = claim.getByRole("combobox", { name: "Team" });
  await expect(team).toBeFocused();
  await expect(team).toHaveValue("");
  await expect(claim.getByRole("button", { name: "Claim 25 app registrations" })).toHaveAttribute(
    "aria-disabled",
    "true",
  );
  await team.fill("Payments");
  await claim.getByRole("option", { name: "Payments" }).click();
  const phrase = claim.getByRole("textbox", {
    name: "Type claim 25 app registrations for Payments to confirm",
  });
  const verb = claim.getByRole("button", { name: "Claim 25 app registrations for Payments" });
  await expect(verb).toHaveAttribute("aria-disabled", "true");
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await phrase.fill("claim 25 app registrations for Payments");
  await verb.click();
  await expect(claim).toBeHidden();

  // The result line offers the next step.
  await expect(
    page.locator("b", { hasText: "Claimed 25 app registrations for the Payments Team." }),
  ).toBeVisible({ timeout: 60_000 });
  await expect.poll(async () => (await list("&claimed=false")).total).toBe(5);
  await page.getByRole("link", { name: "Open the Team’s app registrations" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Payments" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "App registrations", selected: true })).toBeVisible();
  await expect(page.getByRole("checkbox", { name: /^Select Contoso / })).toHaveCount(25);

  // Select all, and clean up: the Payroll APIs it claimed now are cleaned up.
  await page.getByRole("checkbox", { name: "Select all 25 shown" }).check();
  await bar(page)
    .getByRole("button", { name: /^Clean up expired/ })
    .click();
  const cleanUp = page.getByRole("dialog", { name: "Clean up expired client secrets" });
  await cleanUp
    .getByRole("textbox", { name: /Type clean up 5 expired client secrets to confirm/ })
    .fill("clean up 5 expired client secrets");
  await cleanUp.getByRole("button", { name: "Delete 5 client secrets" }).click();
  await expect(cleanUp).toBeHidden();
  await expect(
    page.locator("b", { hasText: "Cleaned up 5 expired client secrets on 5 app registrations." }),
  ).toBeVisible({ timeout: 60_000 });
  await expect
    .poll(async () => (await list("&hasExpiredUnmanagedClientSecrets=true")).total)
    .toBe(0);
});

// Request, in bulk (slice 5): one justification for every row, one Request
// from the hour's ten, and one email to the Organization admins.
test("request all that match for a Team, with one justification, counted once", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { o, api } = await setUp(page);
  await openList(page, o);
  await page.getByRole("checkbox", { name: "Select all 25 shown" }).check();
  await bar(page).getByRole("button", { name: "Select all 30 app registrations" }).click();
  // Claim, then Request, then the one that deletes, last.
  await expect(bar(page).getByRole("button")).toHaveText([
    "Clear",
    "Claim…",
    "Request…",
    "Clean up expired…",
  ]);
  await bar(page).getByRole("button", { name: "Request…" }).click();
  const request = page.getByRole("dialog", { name: "Request 20 app registrations" });
  await expect(request).toContainText(
    "Organization admins get one email about them once it’s done, and decide each one.",
  );
  await expect(request).toContainText("10 of the 30 selected are skipped");
  await expect(request).toContainText("Already claimed by Payments.");
  await expect(request).toContainText("A connection's app registration can't be claimed.");
  const team = request.getByRole("combobox", { name: "Team" });
  await expect(team).toBeFocused();
  await expect(team).toHaveValue("");
  const verb = request.getByRole("button", { name: "Request 20 app registrations" });
  await expect(verb).toHaveAttribute("aria-disabled", "true");
  await team.fill("Payments");
  await request.getByRole("option", { name: "Payments" }).click();
  await request
    .getByRole("textbox", { name: "Justification" })
    .fill("Payments runs the Contoso integrations.");
  // The phrase doesn't name the Team.
  await request
    .getByRole("textbox", { name: "Type request 20 app registrations to confirm" })
    .fill("request 20 app registrations");
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await verb.click();
  await expect(request).toBeHidden();
  await expect(
    page.locator("b", { hasText: "Requested 20 app registrations for the Payments Team." }),
  ).toBeVisible({ timeout: 60_000 });

  // Each is a pending claim request with the one justification.
  const requests = (await (
    await page.request.get(`${api}/claim-requests?status=pending&limit=100`)
  ).json()) as { claimRequests: { justification: string; appRegistration: { id: string } }[] };
  expect(requests.claimRequests).toHaveLength(20);
  expect(
    requests.claimRequests.every(
      (r) => r.justification === "Payments runs the Contoso integrations.",
    ),
  ).toBe(true);
  // It counted once against the hour's ten: nine single Requests more go,
  // for another Team, and the tenth doesn't.
  const headers = await csrf(page);
  const ops = await page.request.post(`${api}/teams`, { headers, data: { name: "Operations" } });
  expect(ops.status()).toBe(201);
  const { id: opsId } = (await ops.json()) as { id: string };
  const statuses: number[] = [];
  for (const r of requests.claimRequests.slice(0, 10)) {
    const res = await page.request.post(
      `${api}/app-registrations/${r.appRegistration.id}/claim-requests`,
      { headers, data: { teamId: opsId, justification: "Operations runs it." } },
    );
    statuses.push(res.status());
  }
  expect(statuses).toEqual([...Array<number>(9).fill(201), 429]);
});

test("a change of search clears the selection, and Back never brings one back", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { o } = await setUp(page);
  await openList(page, o);
  // Two rows the search below still matches, so only the change of query
  // can clear them.
  const payrolls = page.getByRole("checkbox", { name: "Select Contoso Payroll API" });
  await payrolls.nth(0).check();
  await payrolls.nth(1).check();
  await expect(bar(page)).toContainText("2 selected");
  await page.getByRole("searchbox", { name: "Search app registrations" }).fill("Payroll");
  await expect(listStatus(page)).toHaveText("5 of 30 app registrations · “Payroll”");
  await expect(payrolls).toHaveCount(5);
  await expect(bar(page)).toBeHidden();
  for (const box of await payrolls.all()) await expect(box).not.toBeChecked();

  await rows(page).nth(0).getByRole("checkbox").check();
  await expect(bar(page)).toContainText("1 selected");
  await rows(page).first().getByRole("link").first().click();
  await expect(page.getByRole("heading", { level: 1, name: "Contoso Payroll API" })).toBeVisible();
  await page.goBack();
  await expect(rows(page).first().getByRole("checkbox")).toBeVisible();
  await expect(bar(page)).toBeHidden();
  for (const box of await rows(page).getByRole("checkbox").all())
    await expect(box).not.toBeChecked();
});

test("by keyboard: Space ticks, Tab reaches the bar, and the arrow keys move along it", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { o } = await setUp(page);
  await openList(page, o);
  const box = rows(page).nth(0).getByRole("checkbox");
  await box.focus();
  await page.keyboard.press("Space");
  await expect(box).toBeChecked();
  await expect(bar(page)).toContainText("1 selected");
  // Focus stayed in the table.
  await expect(box).toBeFocused();
  // The bar is before the table in Tab order: one stop.
  await page.getByRole("checkbox", { name: "Select all 25 shown" }).focus();
  await page.keyboard.press("Shift+Tab");
  await expect(bar(page).getByRole("button", { name: "Clear" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(bar(page)).toBeHidden();
});

for (const width of [390, 320]) {
  test(`at ${String(width)}px, the list, the bar and the dialog don't scroll sideways`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const { o } = await setUp(page);
    await page.setViewportSize({ width, height: 800 });
    await openList(page, o);
    const pageWidth = () => page.evaluate(() => document.documentElement.scrollWidth);
    expect(await pageWidth()).toBe(width);
    // Nor does the table inside its own container.
    const table = page.getByRole("main").locator("table").first();
    const fits = () =>
      table.evaluate((t) => {
        const wrap = t.parentElement as HTMLElement;
        return wrap.scrollWidth <= wrap.clientWidth;
      });
    expect(await fits()).toBe(true);
    await page.getByRole("checkbox", { name: "Select all 25 shown" }).check();
    await bar(page).getByRole("button", { name: "Select all 30 app registrations" }).click();
    await expect(bar(page)).toContainText("All 30 app registrations are selected.");
    expect(await pageWidth()).toBe(width);
    expect(await fits()).toBe(true);
    // Three actions on a phone: the first, then More, with the one that
    // deletes last in it.
    await expect(bar(page).getByRole("button")).toHaveText(["Clear", "Claim…", "More"]);
    await bar(page).getByRole("button", { name: "More" }).click();
    const more = page.getByRole("menu", {
      name: "More actions for the selected app registrations",
    });
    await expect(more.getByRole("menuitem")).toHaveText(["Request…", "Clean up expired…"]);
    expect(await pageWidth()).toBe(width);
    await more.getByRole("menuitem", { name: "Clean up expired…" }).click();
    const dialog = page.getByRole("dialog", { name: "Clean up expired client secrets" });
    await expect(dialog.getByRole("textbox")).toBeVisible();
    expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
    expect(await pageWidth()).toBe(width);
  });
}

/** The Requests view's selection toolbar. */
const requestsBar = (page: Page) =>
  page.getByRole("toolbar", { name: "Actions for the selected requests" });

test("approve requests in bulk from To decide, and cancel your own from Yours", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { o, api, list, teamId } = await setUp(page, { claimPayrolls: false });
  const headers = await csrf(page);
  // Avery, an Organization admin, asks for 4 app registrations for
  // Payments: each is on To decide, as Avery decides every request, and on
  // Yours, as Avery asked.
  const unclaimed = (await list("&claimed=false&name=Contoso")).appRegistrations.filter(
    (a) => !a.displayName.startsWith("Lookout"),
  );
  expect(unclaimed.length).toBeGreaterThanOrEqual(7);
  const ask = async (appId: string) => {
    const res = await page.request.post(`${api}/app-registrations/${appId}/claim-requests`, {
      headers,
      data: { teamId, justification: "Payments runs them." },
    });
    expect(res.status()).toBe(201);
  };
  for (const a of unclaimed.slice(0, 4)) await ask(a.id);

  await page.goto(`${o}/requests`);
  const toDecide = page.getByRole("table", { name: "Requests to decide" });
  await expect(toDecide.locator("tbody > tr")).toHaveCount(4);
  await toDecide.locator("tbody > tr").first().getByRole("checkbox").check();
  await expect(requestsBar(page)).toContainText("1 selected");
  // Every one is shown, so there's no rest to offer.
  await page.getByRole("checkbox", { name: "Select all 4 shown" }).check();
  await expect(requestsBar(page)).toContainText("4 selected");
  await expect(requestsBar(page).getByRole("button", { name: /^Select all/ })).toHaveCount(0);
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  await requestsBar(page).getByRole("button", { name: "Approve…" }).click();
  const dialog = page.getByRole("dialog", { name: "Approve 4 requests" });
  await expect(dialog).toContainText(
    "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied. Each Team’s owners are emailed about their Team’s requests once it’s done.",
  );
  const reason = dialog.getByRole("textbox", { name: /Reason \(optional\)/ });
  await expect(reason).toBeFocused();
  await reason.fill("Reviewed in the November ownership review.");
  const verb = dialog.getByRole("button", { name: "Approve 4 requests" });
  await expect(verb).toHaveAttribute("aria-disabled", "true");
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  const phrase = dialog.getByRole("textbox", { name: /Type approve 4 requests to confirm/ });
  await phrase.fill("APPROVE 4 requests");
  await phrase.press("Enter");
  await expect(dialog).toBeHidden();
  await expect(requestsBar(page)).toBeHidden();
  await expect(page.locator("b", { hasText: "Approved 4 requests." })).toBeVisible({
    timeout: 60_000,
  });
  // They've left To decide, and their app registrations are Payments'.
  await expect(page.getByText("Nothing to decide")).toBeVisible();
  await expect.poll(async () => (await list(`&teamId=${teamId}`)).total).toBe(4);

  // The result page is under Requests.
  await page.getByRole("link", { name: "See each result" }).click();
  await expect(page).toHaveURL(/\/requests\/bulk-actions\/[0-9a-f-]{36}$/);
  await expect(page.getByRole("heading", { level: 1, name: "Approve requests" })).toBeVisible();
  await expect(
    page.getByRole("navigation", { name: "Breadcrumb" }).getByRole("link", { name: "Requests" }),
  ).toBeVisible();
  await expect(listStatus(page)).toHaveText("4 requests · 4 done");
  const results = page
    .getByRole("table", { name: "Each row of the bulk action" })
    .locator("tbody > tr");
  await expect(results).toHaveCount(4);
  await expect(results.first()).toContainText(/, for the Payments Team.*Done.*Approved\./);
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  // Three more, cancelled from Yours, on a phone.
  for (const a of unclaimed.slice(4, 7)) await ask(a.id);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(`${o}/requests?tab=yours`);
  // Once loaded: while loading, a skeleton table, busy, has the same name.
  const yours = page
    .getByRole("table", { name: "Your requests" })
    .and(page.locator(":not([aria-busy])"));
  await expect(yours.locator("tbody > tr")).toHaveCount(3);
  await page.getByRole("checkbox", { name: "Select all 3 shown" }).check();
  await expect(requestsBar(page).getByRole("button", { name: /Approve|Deny/ })).toHaveCount(0);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  await requestsBar(page).getByRole("button", { name: "Cancel…" }).click();
  const cancel = page.getByRole("dialog", { name: "Cancel 3 requests" });
  await expect(cancel.getByRole("button", { name: "Keep requests" })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  const cancelPhrase = cancel.getByRole("textbox", { name: /Type cancel 3 requests to confirm/ });
  await expect(cancelPhrase).toBeFocused();
  await cancelPhrase.fill("cancel 3 requests");
  await cancel.getByRole("button", { name: "Cancel 3 requests" }).click();
  await expect(page.locator("b", { hasText: "Cancelled 3 requests." })).toBeVisible({
    timeout: 60_000,
  });
  await expect(page.getByText("You haven’t asked for anything")).toBeVisible();
});

// Delete Teams, in bulk (slice 7): from the Teams list, the dialog lists
// each Team with what it takes with it, asks for "delete 4 Teams", and the
// line above the list counts them as they go.
for (const width of [390, 320]) {
  test(`at ${String(width)}px, delete Teams together, seeing what each takes with it`, async ({
    page,
  }) => {
    test.setTimeout(150_000);
    const { o, api } = await setUp(page);
    const headers = await csrf(page);
    for (const name of ["Payments EU", "Legacy Billing", "Sandbox"]) {
      const team = await page.request.post(`${api}/teams`, { headers, data: { name } });
      expect(team.status()).toBe(201);
    }
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`${o}/teams`);
    const teamBar = page.getByRole("toolbar", { name: "Actions for the selected Teams" });
    const pageWidth = () => page.evaluate(() => document.documentElement.scrollWidth);
    await page.getByRole("checkbox", { name: "Select all 4 shown" }).check();
    await expect(teamBar).toContainText("4 selected");
    // One action: no More, and Delete a red ghost.
    await expect(teamBar.getByRole("button")).toHaveText(["Clear", "Delete…"]);
    expect(await pageWidth()).toBe(width);
    await teamBar.getByRole("button", { name: "Delete…" }).click();

    const dialog = page.getByRole("dialog", { name: "Delete 4 Teams" });
    await expect(dialog).toContainText("releases the 5 app registrations they claim");
    const goes = dialog.getByRole("table", { name: "The 4 Teams to delete" });
    // At this width each Team is a block, its counts under its name.
    await expect(goes.getByRole("row").filter({ hasText: "Payments" }).first()).toContainText(
      "Payments1 member · 5 claims · 0 Rotation bindings",
    );
    expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
    expect(await pageWidth()).toBe(width);
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    const verb = dialog.getByRole("button", { name: "Delete 4 Teams" });
    await expect(verb).toHaveAttribute("aria-disabled", "true");
    await dialog
      .getByRole("textbox", { name: /Type delete 4 Teams to confirm/ })
      .fill("delete 4 teams");
    await verb.click();
    await expect(dialog).toBeHidden();

    await expect(page.getByText("Deleted 4 Teams.").first()).toBeVisible({ timeout: 30_000 });
    await expect(page.getByText("No Teams yet")).toBeVisible();
    expect(await pageWidth()).toBe(width);
    await page.getByRole("link", { name: "See each result" }).click();
    await expect(page).toHaveURL(new RegExp(`${o}/teams/bulk-actions/`));
    await expect(page.getByRole("heading", { name: "Delete Teams" })).toBeVisible();
    await expect(page.getByRole("main").getByRole("status").first()).toHaveText("4 Teams · 4 done");
    expect(await pageWidth()).toBe(width);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });
}

// Members in bulk (slice 8 of bulk-actions.md): Remove from a Team's
// Members tab, Remove from the Organization's Members, and Revoke and
// Resend from its Invitations, on a phone, where nothing scrolls sideways,
// with axe on the list and the dialog in both themes.

/** The page's width, as it scrolls, which must be the window's. */
const scrollWidth = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth);

/** Whether the table's own container needs no sideways scroll. */
const fitsIn = (table: Locator) =>
  table.evaluate((t) => {
    const wrap = t.parentElement as HTMLElement;
    return wrap.scrollWidth <= wrap.clientWidth;
  });

/** An Organization of Avery's, with Dana a member of it, and Avery's Team Payments, with Dana on it. */
async function setUpMembers(page: Page, browser: Browser) {
  const org = unique("E2E Bulk Members");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await inviteDana(page, browser, org);
  const api = `/api/v1/orgs/${org.slug}`;
  const headers = await csrf(page);
  const team = await page.request.post(`${api}/teams`, { headers, data: { name: "Payments" } });
  expect(team.status()).toBe(201);
  const { id: teamId } = (await team.json()) as { id: string };
  const { members } = (await (await page.request.get(`${api}/members`)).json()) as {
    members: { account: { id: string; displayName: string } }[];
  };
  const dana = members.find((m) => m.account.displayName === "Dana Invitee");
  expect(dana).toBeDefined();
  const added = await page.request.post(`${api}/teams/${teamId}/members`, {
    headers,
    data: { accountId: dana?.account.id, role: "member" },
  });
  expect(added.status()).toBe(201);
  return { o: `/o/${org.slug}`, teamId };
}

for (const width of [390, 320]) {
  test(`at ${String(width)}px, revoke Invitations in bulk, skipping one revoked already`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    const org = unique("E2E Bulk Invitations");
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const api = `/api/v1/orgs/${org.slug}`;
    const headers = await csrf(page);
    const ids: string[] = [];
    for (const who of ["kim", "lee", "max", "ned"]) {
      const sent = await page.request.post(`${api}/invitations`, {
        headers,
        data: { email: `${who}@adatum.example` },
      });
      expect(sent.status()).toBe(201);
      ids.push(((await sent.json()) as { id: string }).id);
    }
    const revoked = await page.request.post(`${api}/invitations/${ids[0] ?? ""}/revoke`, {
      headers,
    });
    expect(revoked.status()).toBe(200);

    await page.setViewportSize({ width, height: 800 });
    await page.goto(`/o/${org.slug}/members?tab=invitations`);
    const invitationsBar = page.getByRole("toolbar", {
      name: "Actions for the selected Invitations",
    });
    await page.getByRole("checkbox", { name: "Select all 4 shown" }).check();
    // Two actions fit a phone: Resend, then Revoke, the one that revokes last.
    await expect(invitationsBar.getByRole("button")).toHaveText([
      "Clear",
      "Resend 3 of 4…",
      "Revoke 3 of 4…",
    ]);
    const table = page.getByRole("main").locator("table").first();
    expect(await scrollWidth(page)).toBe(width);
    expect(await fitsIn(table)).toBe(true);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await invitationsBar.getByRole("button", { name: "Revoke 3 of 4…" }).click();
    const dialog = page.getByRole("dialog", { name: "Revoke 3 Invitations" });
    await expect(dialog).toContainText("1 of the 4 selected is skipped");
    await expect(dialog).toContainText("Already revoked.");
    const verb = dialog.getByRole("button", { name: "Revoke 3 Invitations" });
    await expect(verb).toHaveAttribute("aria-disabled", "true");
    expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
    expect(await scrollWidth(page)).toBe(width);
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await dialog
      .getByRole("textbox", { name: /Type revoke 3 Invitations to confirm/ })
      .fill("Revoke 3 invitations");
    await verb.click();
    await expect(dialog).toBeHidden();
    // The worker revokes them within seconds.
    await expect(
      page.getByRole("main").locator("b", { hasText: "Revoked 3 Invitations." }),
    ).toBeVisible({
      timeout: 60_000,
    });
    await expect(page.getByRole("row", { name: /lee@adatum\.example/ })).toContainText("Revoked");
    expect(await scrollWidth(page)).toBe(width);
    await page.getByRole("link", { name: "See each result" }).click();
    await expect(page.getByRole("heading", { name: "Revoke Invitations" })).toBeVisible();
    await expect(page.getByRole("row", { name: /max@adatum\.example/ })).toContainText("Revoked.");
    expect(await scrollWidth(page)).toBe(width);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
  });

  test(`at ${String(width)}px, remove a Team's members in bulk, as its Team owner`, async ({
    page,
    browser,
  }) => {
    test.setTimeout(120_000);
    const { o, teamId } = await setUpMembers(page, browser);
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`${o}/teams/${teamId}`);
    const membersBar = page.getByRole("toolbar", { name: "Actions for the selected members" });
    await page.getByRole("checkbox", { name: "Select all 2 shown" }).check();
    // Avery's own row is theirs to leave from the header.
    await expect(membersBar.getByRole("button")).toHaveText(["Clear", "Remove 1 of 2…"]);
    const table = page.getByRole("table", { name: "Members of Payments" });
    expect(await scrollWidth(page)).toBe(width);
    expect(await fitsIn(table)).toBe(true);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await membersBar.getByRole("button", { name: "Remove 1 of 2…" }).click();
    const dialog = page.getByRole("dialog", { name: "Remove 1 member" });
    await expect(dialog).toContainText("They leave the Payments Team. You can add them back.");
    await expect(dialog).toContainText("That's you. Leave from the Team's page.");
    // One row asks for nothing typed, as one Remove doesn't.
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await dialog.getByRole("button", { name: "Remove 1 member" }).click();
    await expect(
      page.getByRole("main").locator("b", { hasText: "Removed 1 member from the Payments Team." }),
    ).toBeVisible({
      timeout: 60_000,
    });
    await expect(table.getByRole("row", { name: /Dana Invitee/ })).toHaveCount(0);
    expect(await scrollWidth(page)).toBe(width);
    await page.getByRole("link", { name: "See each result" }).click();
    await expect(page).toHaveURL(new RegExp(`/teams/${teamId}/bulk-actions/`));
    await expect(page.getByRole("row", { name: /Dana Invitee/ })).toContainText(
      "Removed from the Payments Team.",
    );
    expect(await scrollWidth(page)).toBe(width);
  });

  test(`at ${String(width)}px, remove members from the Organization in bulk`, async ({
    page,
    browser,
  }) => {
    test.setTimeout(120_000);
    const { o } = await setUpMembers(page, browser);
    await page.setViewportSize({ width, height: 800 });
    await page.goto(`${o}/members`);
    const membersBar = page.getByRole("toolbar", { name: "Actions for the selected members" });
    await page.getByRole("checkbox", { name: "Select all 2 shown" }).check();
    await expect(membersBar.getByRole("button")).toHaveText(["Clear", "Remove 1 of 2…"]);
    expect(await scrollWidth(page)).toBe(width);
    expect(await fitsIn(page.getByRole("main").locator("table").first())).toBe(true);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

    await membersBar.getByRole("button", { name: "Remove 1 of 2…" }).click();
    const dialog = page.getByRole("dialog", { name: "Remove 1 member" });
    await expect(dialog).toContainText("1 of the 2 selected is skipped");
    await expect(dialog).toContainText(
      "That's you. To leave the Organization, remove yourself from your own row.",
    );
    expect(await dialog.evaluate((d) => d.scrollWidth <= d.clientWidth)).toBe(true);
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await dialog.getByRole("button", { name: "Remove 1 member" }).click();
    await expect(
      page.getByRole("main").locator("b", { hasText: "Removed 1 member from the Organization." }),
    ).toBeVisible({
      timeout: 60_000,
    });
    await expect(page.getByRole("row", { name: /Dana Invitee/ })).toHaveCount(0);
    expect(await scrollWidth(page)).toBe(width);
  });
}
