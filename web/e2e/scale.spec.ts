import { randomUUID } from "node:crypto";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { fakeContoso, pageReady, signIn, unique } from "./helpers";

// No page scrolls sideways when the names in it are long, and no table
// makes rows that can't be scanned (docs/design/direction.md §3, Names and
// Tables; docs/design/proposals/ui-review-at-scale.md §8). Every route
// loads with a 180-character app registration name, a 100-character Team
// name, a 123-character Key Vault secret name, a 100-character member name
// and 64 Teams' defaults:
//
// - at 1280px and at 390px, the page doesn't scroll sideways;
// - at 1280px, no table scrolls sideways, and no table row is taller than
//   120px, or on the App registration lists 130px and the audit tables
//   150px (tallestRowOn).
//
// The pages that don't pass yet are in knownFailures, which only shrinks:
// the test fails on a problem that isn't in it, and on one in it that has
// gone, so the list is trimmed as each page is fixed.
//
// A Team's and an app registration's name also come with no spaces, words
// joined by underscores, which aren't a place to break a line: Name breaks
// such a string to fit a box with a width, but in a table it widens the
// column (direction.md, Names).
//
// The Teams and the Key Vault secret are real. The fake Graph's app
// registrations and the fake sign-in's people have fixed names, so the
// API's answers have those names swapped for long ones on their way to the
// page (lengthenNames).
//
// It runs in the scale project, in the pinned Playwright container's
// browser, as the screenshot tests do: a row's height depends on the fonts,
// and the mono font is the system's, so it would measure differently on
// macOS and on CI's Linux.

/** The pages that don't pass yet, each with the finding and the slice or issue that fixes it. */
const knownFailures = new Map<string, string>([
  // A Team's members are #391's (ui-review-at-scale.md §10).
  ["Team, Members at 1280px: Members has a row taller than 120px", "F30, #391"],
  // Found by this test, #414: a member's name in Team members' choices.
  ["Team, Notifications at 1280px: Team members’ choices scrolls sideways", "#414"],
  ["Team, Notifications at 1280px: Team members’ choices has a row taller than 120px", "#414"],
  // An audit table's rows may reach 150px (tallestRowOn), but a Team's
  // Activity is a stacked table at 1280px, 580px wide beside the Team
  // page's rail: When, then Who's two-line name and its role under it, then
  // What's sentence, whose whole names take five lines, 231px: #496.
  [
    "Team, Activity at 1280px: Activity has a row taller than 150px",
    "Stacked beside the rail, #496",
  ],
  // Found by this test, #414: a delivery's subject names the Team in full.
  ["Email, Deliveries at 1280px: Email deliveries has a row taller than 120px", "#414"],
]);

const widths = [1280, 390] as const;
// Each page gets pageReady to show its heading and finish loading. It loads
// 66 pages in one test, and in CI each is about twice as slow as here, in a
// browser in the container, over a websocket, on two cores the stack shares.
const tallestRow = 120;
/**
 * Pages whose tables may have taller rows, and how tall. The App
 * registration lists' rows may reach 130px, as the name, its Pills and the
 * line under them take up to five lines: the owner's decision D1, 2 Dec
 * 2026 (ui-review-at-scale.md, As built: slice 3; direction.md, Detail page
 * layout). The audit tables' rows may reach 150px, as What's sentence names
 * each object whole: the owner's decision on #496, 2 Dec 2026
 * (ui-review-at-scale.md, Decided after slice 8; direction.md, Lists and
 * search). The Requests tables' rows may reach 150px too, as a decided
 * claim request's Request names who asked under its Team, two lines at
 * most (#470): the owner's decision of 2 Dec 2026, one 150px row limit for
 * every table, which lands for the rest with the Team page's change.
 */
const tallestRowOn = new Map<string, number>([
  ["App registrations", 130],
  ["Team, App registrations", 130],
  ["Entra tenant, App registrations", 130],
  ["Audit log", 150],
  ["App registration, Activity", 150],
  ["Team, Activity", 150],
  ["Requests, To decide", 150],
  ["Requests, Yours", 150],
  ["Requests, Decided", 150],
]);

/** Words to make a name long with: a name a person might choose. */
const filler =
  "Integration Service for the Image Resizer Consolidation Programme EU Data Boundary Multi-region Active-Active Failover Production Workloads and Reporting";

/** name, made exactly n characters long with words, cut at the end if need be. */
function lengthen(name: string, n: number) {
  let long = name;
  for (const word of filler.split(" ")) {
    if (long.length >= n) break;
    long += ` ${word}`;
  }
  while (long.length < n) long += " Programme";
  return long.slice(0, n).trimEnd().padEnd(n, "s");
}

const teamName = lengthen("Enterprise Site Reliability and IoT Modernisation Working Group", 100);
/** name, made exactly n characters long, with underscores for its spaces. */
function unbroken(name: string, n: number) {
  return lengthen(name, n).replace(/[^A-Za-z0-9]+/g, "_");
}

// First by name, so the Overview's Your Teams, which shows ten, shows it.
const unbrokenTeamName = unbroken("Analytics Platform Operations EMEA", 100);
// A Key Vault secret's name: letters, digits and hyphens, no spaces.
const secretName = lengthen("contoso-payroll-api-client-secret", 123)
  .toLowerCase()
  .replace(/[^a-z0-9]+/g, "-")
  .slice(0, 123)
  .replace(/-$/, "x");

interface App {
  id: string;
  displayName: string;
  clientSecrets: { id: string }[];
}

/** What the setting up gives the pages. */
interface Scale {
  slug: string;
  /** The Entra tenant's name. */
  tenant: string;
  /** Each fake name, and the long one the pages are given in its place. */
  names: [string, string][];
  paths: [string, string][];
}

let scale: Scale;

// Each test in turn, in one worker, so the names are set up once.
test.describe.configure({ mode: "default" });

/** Fails unless the test runs in the pinned container's browser. */
function requirePinnedBrowser(project: { use: { connectOptions?: unknown } }) {
  if (!project.use.connectOptions) {
    throw new Error(
      "The scale test measures layout in the pinned Playwright container's browser, so it measures the same on every machine. Run it with 'mise run test:e2e scale.spec.ts', which starts the container.",
    );
  }
}

test.beforeAll(async ({ browser }, testInfo) => {
  requirePinnedBrowser(testInfo.project);
  testInfo.setTimeout(240_000);
  const page = await browser.newPage();
  await signIn(page, /Avery Operator/);
  const me = (await (await page.request.get("/api/v1/me")).json()) as {
    csrfToken: string;
    account: { id: string; displayName: string };
  };
  const api = async <T = Record<string, unknown>>(method: string, path: string, data?: unknown) => {
    const res = await page.request.fetch(`/api/v1${path}`, {
      method,
      data,
      headers: { "X-Lookout-CSRF": me.csrfToken },
    });
    expect(res.ok(), `${method} ${path}: ${String(res.status())} ${await res.text()}`).toBe(true);
    return (res.status() === 204 ? undefined : await res.json()) as T;
  };

  const org = unique("E2E Scale");
  const o = `/orgs/${org.slug}`;
  await api("POST", "/platform/organizations", { name: org.name, slug: org.slug });
  const tenantId = randomUUID();
  await api("POST", `${o}/entra-tenants`, {
    tenantId,
    // 20 to 40 characters, as an Entra tenant's name often is.
    displayName: `Contoso Customer Identity ${org.suffix}`,
    clientId: fakeContoso.clientId,
    clientSecret: fakeContoso.clientSecret,
  });

  // The Team with the long name. Avery, who creates it, is its Team owner,
  // so the Overview and Notifications list it.
  const team = await api<{ id: string }>("POST", `${o}/teams`, { name: teamName });
  // And one with no spaces, which Avery owns too, and which claims an app
  // registration (below), so the lists of app registrations name it.
  const unbrokenTeam = await api<{ id: string }>("POST", `${o}/teams`, {
    name: unbrokenTeamName,
  });

  // 64 Teams that set their own Lifetime, 6 of them Locked.
  const defaults = await api<{ lifetime: { days: number; allowedDays: number[] } }>(
    "GET",
    `${o}/defaults`,
  );
  const other =
    defaults.lifetime.allowedDays.find((d) => d !== defaults.lifetime.days) ??
    defaults.lifetime.days;
  for (let i = 1; i <= 64; i++) {
    const t = await api<{ id: string }>("POST", `${o}/teams`, {
      name: `Payments Platform ${String(i).padStart(2, "0")} Operations`,
    });
    await api("PUT", `${o}/teams/${t.id}/rotation-defaults`, {
      own: { lifetimeDays: other },
      locked: {
        lifetimeDays: i <= 6,
        rotationThresholdDays: false,
        headsUpOffsetDays: false,
        deletionWarningOffsetDays: false,
      },
      version: 0,
    });
  }

  // The worker syncs the Entra tenant's six app registrations.
  let apps: App[] = [];
  await expect
    .poll(
      async () => {
        apps = (await api<{ appRegistrations: App[] }>("GET", `${o}/app-registrations`))
          .appRegistrations;
        return apps.length;
      },
      { timeout: 45_000 },
    )
    .toBe(6);
  const app = (name: string) => {
    const found = apps.find((a) => a.displayName === name);
    if (!found) throw new Error(`There's no ${name}`);
    return found;
  };

  // The Team claims HR Portal and binds its client secret to a Key Vault
  // secret with a long name, in a Registered vault shared with it.
  const hrPortal = app("Contoso HR Portal");
  await api("POST", `${o}/app-registrations/${hrPortal.id}/claim`, { teamId: team.id });
  const connection = await api<{ id: string }>("POST", `${o}/key-vault-connections`, {
    displayName: "Vault writer",
    tenantId: randomUUID(),
    clientId: randomUUID(),
    clientSecret: "a-fake-secret",
  });
  const host = `kv-scale-${org.suffix}`.slice(0, 24).replace(/-$/, "");
  const vault = await api<{ id: string }>("POST", `${o}/key-vaults`, {
    name: "Payments production",
    vaultUri: `https://${host}.vault.azure.net/`,
    connection: { kind: "key_vault", id: connection.id },
    sharing: { allTeams: true },
  });
  const secret = hrPortal.clientSecrets[0];
  if (!secret) throw new Error("Contoso HR Portal has no client secret");
  const binding = await api<{ id: string }>(
    "POST",
    `${o}/app-registrations/${hrPortal.id}/bindings`,
    {
      clientSecretId: secret.id,
      registeredVaultId: vault.id,
      keyVaultSecretName: secretName,
      adoptCurrentValue: true,
    },
  );

  // The Team with no spaces claims the app registration with no spaces.
  await api("POST", `${o}/app-registrations/${app("Contoso Data Export").id}/claim`, {
    teamId: unbrokenTeam.id,
  });

  // A claim request waiting on an Organization admin, and an Invitation.
  await api("POST", `${o}/app-registrations/${app("Contoso Legacy CRM").id}/claim-requests`, {
    teamId: team.id,
    justification: "We run the CRM's nightly export.",
  });
  await api("POST", `${o}/invitations`, { email: `scale-${org.suffix}@fabrikam.example` });
  // And one Avery denied, so Requests, Decided names who decided it.
  const denied = await api<{ id: string }>(
    "POST",
    `${o}/app-registrations/${app("Contoso Payroll API").id}/claim-requests`,
    { teamId: team.id, justification: "We run the payroll export." },
  );
  await api("POST", `${o}/claim-requests/${denied.id}/deny`, { reason: "Not this quarter." });

  const names: [string, string][] = [
    ...apps.map((a): [string, string] => [
      a.displayName,
      // One of them with no spaces.
      a.displayName === "Contoso Data Export"
        ? unbroken(a.displayName, 180)
        : lengthen(a.displayName, 180),
    ]),
    [me.account.displayName, lengthen(`${me.account.displayName} Wolfeschlegelsteinhausen`, 100)],
  ];

  const base = `/o/${org.slug}`;
  const appPath = `${base}/app-registrations/${hrPortal.id}`;
  const teamPath = `${base}/teams/${team.id}`;
  scale = {
    slug: org.slug,
    tenant: `Contoso Customer Identity ${org.suffix}`,
    names,
    // Not the Account page nor the Platform pages: they list every
    // Organization Avery is in, or every one there is, and their operators
    // and audit log, and the other specs make theirs in the same database,
    // so what they show changes from run to run. None has a search to show
    // only this run's.
    paths: [
      ["Overview", base],
      ["App registrations", `${base}/app-registrations`],
      ["App registration, Rotation bindings", appPath],
      ["App registration, Client secrets", `${appPath}?tab=client-secrets`],
      ["App registration, Certificates", `${appPath}?tab=certificates`],
      ["App registration, Details", `${appPath}?tab=details`],
      ["App registration, Activity", `${appPath}?tab=activity`],
      ["Rotation binding", `${appPath}/bindings/${binding.id}`],
      ["Members", `${base}/members`],
      ["Members, Invitations", `${base}/members?tab=invitations`],
      ["Member", `${base}/members/${me.account.id}`],
      ["Teams", `${base}/teams`],
      ["Team, Members", teamPath],
      ["Team, App registrations", `${teamPath}?tab=app-registrations`],
      ["Team, Notifications", `${teamPath}?tab=notifications`],
      ["Team, Defaults", `${teamPath}?tab=defaults`],
      ["Team, Activity", `${teamPath}?tab=activity`],
      ["Entra tenants", `${base}/entra-tenants`],
      ["Entra tenant", `${base}/entra-tenants/${tenantId}`],
      [
        "Entra tenant, App registrations",
        `${base}/entra-tenants/${tenantId}?tab=app-registrations`,
      ],
      ["Key Vaults", `${base}/key-vaults`],
      ["Key Vaults, Connections", `${base}/key-vaults/connections`],
      ["Key Vault connection", `${base}/key-vaults/connections/${connection.id}`],
      ["Registered vault", `${base}/key-vaults/${vault.id}`],
      ["Defaults", `${base}/defaults`],
      ["Email", `${base}/email`],
      ["Email, Deliveries", `${base}/email/deliveries`],
      ["Email, Extra addresses", `${base}/email/extra-addresses`],
      ["Notifications", `${base}/notifications`],
      ["Requests, To decide", `${base}/requests`],
      ["Requests, Yours", `${base}/requests?tab=yours`],
      ["Requests, Decided", `${base}/requests?tab=decided`],
      ["Audit log", `${base}/audit`],
    ],
  };
  await page.close();
});

/**
 * The app registration whose row says the most: HR Portal, which the Team
 * with the long name claims, has 6 Rotation bindings, 3 needing attention,
 * in every answer that counts them, so its rows have "3 need attention" and
 * "6 Rotation bindings · 1 rotating" beside its Entra tenant. Its one real
 * binding couldn't fail on cue.
 */
const busy = {
  name: "Contoso HR Portal",
  rotationBindings: { total: 6, needingAttention: 3, rotating: 1 },
};

/**
 * Gives the page the long names: in every answer of the API, a string that
 * is one of the fake names becomes its long one, or the one names gives it.
 */
async function lengthenNames(page: Page, names: [string, string][] = scale.names) {
  const long = new Map(names);
  const swap = (value: unknown): unknown => {
    if (typeof value === "string") return long.get(value) ?? value;
    if (Array.isArray(value)) return value.map(swap);
    if (value && typeof value === "object") {
      const swapped = Object.fromEntries(Object.entries(value).map(([k, v]) => [k, swap(v)]));
      if ("rotationBindings" in swapped && "displayName" in value) {
        if (value.displayName === busy.name) swapped.rotationBindings = busy.rotationBindings;
      }
      return swapped;
    }
    return value;
  };
  await page.route("**/api/v1/**", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    if (!(response.headers()["content-type"] ?? "").includes("application/json")) {
      return route.fulfill({ response });
    }
    await route.fulfill({ response, json: swap(await response.json()) });
  });
}

/**
 * What's wrong with the page as it is, at width: each problem, keyed by what
 * it is and the table it's in, and what shows it.
 */
async function problems(
  page: Page,
  width: number,
  tallest = tallestRow,
): Promise<[string, string][]> {
  const measured = await page.evaluate(() => {
    const shown = (el: Element) => el.getClientRects().length > 0;
    const doc = document.documentElement;
    const tables = [...document.querySelectorAll("table")].filter(shown).map((table, i) => {
      // The box it scrolls in, if any: the nearest one that scrolls sideways.
      let box = table.parentElement;
      while (box && !/auto|scroll/.test(getComputedStyle(box).overflowX)) box = box.parentElement;
      const rows = [...table.tBodies].flatMap((b) => [...b.rows]).filter(shown);
      const tallest = rows.reduce<HTMLTableRowElement | undefined>(
        (t, r) =>
          !t || r.getBoundingClientRect().height > t.getBoundingClientRect().height ? r : t,
        undefined,
      );
      const label =
        table.closest("[role=region]")?.getAttribute("aria-label") ??
        table.getAttribute("aria-label");
      return {
        // Its name without the long name it's of, such as "Members" for
        // "Members of Payments", so the key stays put; or which table it is.
        name: label?.replace(/ (?:of|on) .*$/, "") ?? `table ${String(i + 1)}`,
        scrolls: box && box !== doc ? box.scrollWidth - box.clientWidth : 0,
        tallest: Math.round(tallest?.getBoundingClientRect().height ?? 0),
        tallestText: (tallest?.textContent ?? "").slice(0, 60),
      };
    });
    return { pageScrolls: doc.scrollWidth - doc.clientWidth, tables };
  });
  const found: [string, string][] = [];
  if (measured.pageScrolls > 0) {
    found.push(["the page scrolls sideways", `by ${String(measured.pageScrolls)}px`]);
  }
  if (width < 1280) return found;
  for (const t of measured.tables) {
    if (t.scrolls > 1) {
      found.push([`${t.name} scrolls sideways`, `by ${String(t.scrolls)}px`]);
    }
    if (t.tallest > tallest) {
      found.push([
        `${t.name} has a row taller than ${String(tallest)}px`,
        `${String(t.tallest)}px: “${t.tallestText}…”`,
      ]);
    }
  }
  return found;
}

test("no page scrolls sideways, and no table is too wide or too tall, with long names", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(600_000);
  await lengthenNames(page);
  await signIn(page, /Avery Operator/);

  const found = new Map<string, string>();
  for (const width of widths) {
    await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
    for (const [name, path] of scale.paths) {
      await test.step(`${name} at ${String(width)}px`, async () => {
        await page.goto(path);
        await expect(page.getByRole("main").getByRole("heading", { level: 1 })).toBeVisible(
          pageReady,
        );
        await page.waitForLoadState("networkidle");
        await expect(page.locator(".animate-pulse")).toHaveCount(0, pageReady);
        await page.evaluate(() => document.fonts.ready);
        for (const [problem, where] of await problems(page, width, tallestRowOn.get(name))) {
          found.set(`${name} at ${String(width)}px: ${problem}`, where);
        }
      });
    }
  }

  const unexpected = [...found].filter(([key]) => !knownFailures.has(key));
  expect
    .soft(
      unexpected.map(([key, where]) => `${key} (${where})`),
      "Problems that aren't in knownFailures: fix them. Add one to the list only with the finding and the slice or issue that fixes it, in ui-review-at-scale.md or an issue.",
    )
    .toEqual([]);
  const fixed = [...knownFailures.keys()].filter((key) => !found.has(key));
  expect
    .soft(fixed, "These pass now: remove them from knownFailures, which only shrinks.")
    .toEqual([]);
});

// The breadcrumb keeps a way up, and the crumbs you can click keep their
// words; the open page's crumb is cut first, as the title under it has its
// whole name (direction.md, Top bar). A Rotation binding's title, a Key
// Vault secret's name, is 18px on a phone (direction.md, Names).
test("on a Rotation binding's page, the breadcrumb keeps a way up, and the title is smaller on a phone", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  await lengthenNames(page);
  await signIn(page, /Avery Operator/);
  const path = scale.paths.find(([name]) => name === "Rotation binding")?.[1] ?? "";
  const appName = scale.names.find(([fake]) => fake === "Contoso HR Portal")?.[1] ?? "";
  const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });
  const title = page.getByRole("main").getByRole("heading", { level: 1 });

  /** Each crumb that shows: its text, whether it's a link and cut, its tooltip and its width. */
  const shown = () =>
    crumbs.evaluate((nav) => {
      const bar = nav.getBoundingClientRect();
      return [...nav.querySelectorAll<HTMLElement>("[data-name]")]
        .filter((name) => name.getClientRects().length > 0)
        .map((name) => {
          const c = name.firstElementChild as HTMLElement;
          const text = c.firstChild as Text;
          const first = document.createRange();
          first.setStart(text, 0);
          first.setEnd(text, Math.min(26, text.length));
          const box = c.getBoundingClientRect();
          return {
            text: c.textContent,
            link: c.tagName === "A",
            cut: c.scrollWidth > c.clientWidth,
            title: name.getAttribute("title"),
            width: box.width,
            // How wide its first 26 characters are.
            first26: first.getBoundingClientRect().width,
            // Its share of the bar.
            share: box.width / bar.width,
            inBar: box.left >= bar.left && box.right <= bar.right + 0.5,
          };
        });
    });

  type Shown = Awaited<ReturnType<typeof shown>>[number];

  await test.step("at 1280px", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(path);
    // The vault's line, then the title.
    await expect(title).toHaveText(`Key Vault Payments production ${secretName}`, pageReady);
    await page.evaluate(() => document.fonts.ready);
    const all = await shown();
    expect(all).toHaveLength(4);
    const [org, apps, app, open] = all as [Shown, Shown, Shown, Shown];
    // The crumbs you can click: short ones whole, a long one cut after at
    // least its first 26 characters, with its whole name in its tooltip.
    for (const c of [org, apps]) {
      expect(c, `${c.text} is whole`).toMatchObject({ link: true, cut: false, title: null });
    }
    expect(app).toMatchObject({ text: appName, link: true, cut: true, title: appName });
    expect(app.width, "the app registration's crumb shows 26 characters").toBeGreaterThanOrEqual(
      app.first26,
    );
    // The open page takes what's left, and is cut.
    expect(open).toMatchObject({ text: secretName, link: false, cut: true, title: secretName });
    expect(open.width, "the open page takes what's left").toBeGreaterThan(app.width);
    expect([org, apps, app, open].every((c) => c.inBar)).toBe(true);
    await expect(title).toHaveCSS("font-size", "22px");
  });

  await test.step("at 390px", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(title).toHaveCSS("font-size", "18px");
    // Only the parent, which is a link, and the open page.
    const all = await shown();
    expect(all).toHaveLength(2);
    const [parent, open] = all as [Shown, Shown];
    expect(parent).toMatchObject({ text: appName, link: true, cut: true, title: appName });
    expect(parent.share, "the parent has up to 60% of the bar").toBeLessThanOrEqual(0.6 + 0.005);
    expect(parent.share, "the parent isn't crushed").toBeGreaterThanOrEqual(0.5);
    expect(open).toMatchObject({ text: secretName, link: false, cut: true });
    expect(open.width, "the open page shows").toBeGreaterThan(50);
    expect(parent.inBar && open.inBar).toBe(true);
    await expect(crumbs.getByRole("link", { name: appName })).toBeVisible();
  });
});

// A setting's help names up to three Teams that set their own value of it;
// more are a count that opens them in a dialog, and a Lock's Callout lists
// five, then the rest in the same kind of dialog (direction.md, Counts that
// stand for a list; ui-review-at-scale.md §5.3). The dialog only reads, so
// the page's one Save, and the question on leaving, are as they were.
test("on Defaults, the 64 Teams that set their own Lifetime are a count that opens them", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(180_000);
  await signIn(page, /Avery Operator/);
  const path = scale.paths.find(([name]) => name === "Defaults")?.[1] ?? "";
  const main = page.getByRole("main");
  const count = main.getByRole("button", { name: "64 Teams" });
  const dialog = page.getByRole("dialog", { name: "Teams that set their own Lifetime" });
  const search = dialog.getByRole("searchbox", { name: "Search Teams" });
  const status = dialog.getByRole("status");
  const table = dialog.getByRole("table", { name: "Teams that set their own Lifetime" });
  const rows = table.locator("tbody tr");
  const bar = page.getByRole("region", { name: "Unsaved changes" });

  /** Whether the page, the dialog and its table fit the window, without scrolling sideways. */
  const fits = () =>
    page.evaluate(() => {
      const doc = document.documentElement;
      const box = document.querySelector('[role="dialog"]')?.getBoundingClientRect();
      const scroller = document.querySelector('[role="dialog"] table')?.parentElement;
      return {
        pageScrolls: doc.scrollWidth - doc.clientWidth,
        inWindow:
          box !== undefined &&
          box.left >= 0 &&
          box.top >= 0 &&
          box.right <= window.innerWidth &&
          box.bottom <= window.innerHeight,
        tableScrollsSideways: scroller ? scroller.scrollWidth - scroller.clientWidth : -1,
        tableScrollsDown: scroller ? scroller.scrollHeight > scroller.clientHeight : false,
      };
    });

  for (const [width, height] of [
    [1280, 800],
    [390, 844],
    [320, 568],
    // A phone on its side, and a small one: Close stays in view, and
    // nothing runs under it.
    [844, 390],
    [568, 320],
  ] as const) {
    await test.step(`at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height });
      await page.goto(path);
      await expect(count).toBeVisible(pageReady);
      await expect(count.locator("..")).toHaveText("64 Teams set their own, 6 of them Locked.");
      // The three other defaults name no Team.
      await expect(main.getByText(/set their own|sets its own/)).toHaveCount(1);

      await count.click();
      await expect(dialog).toHaveAccessibleDescription("The Organization default is 180 days.");
      await expect(search).toBeFocused();
      await expect(search).toHaveAttribute("placeholder", "Team name contains…");
      await expect(status).toHaveText("64 Teams · 6 Locked");
      await expect(rows).toHaveCount(64);
      await page.evaluate(() => document.fonts.ready);
      expect(await fits()).toEqual({
        pageScrolls: 0,
        inWindow: true,
        tableScrollsSideways: 0,
        tableScrollsDown: true,
      });
      // However short the window, Close is in view without scrolling the
      // dialog: the table gives way, and what's shown of it ends above Close.
      const close = dialog.getByRole("button", { name: "Close" });
      await expect(close).toBeInViewport({ ratio: 1 });
      const [tableBottom, closeTop] = await Promise.all([
        // The table's bottom as it's drawn: cut by each box around it that
        // doesn't let what it holds spill out.
        table.evaluate((el) => {
          let bottom = el.getBoundingClientRect().bottom;
          for (let box = el.parentElement; box; box = box.parentElement) {
            if (getComputedStyle(box).overflowY !== "visible") {
              bottom = Math.min(bottom, box.getBoundingClientRect().bottom);
            }
          }
          return bottom;
        }),
        close.evaluate((el) => el.getBoundingClientRect().top),
      ]);
      expect(tableBottom, "the table ends above Close").toBeLessThanOrEqual(closeTop + 0.5);
      // The heading stays at the top as the table scrolls inside the dialog.
      const scroller = table.locator("..");
      await scroller.evaluate((el) => {
        el.scrollTop = 400;
      });
      const [heading, box] = await Promise.all([
        table.locator("thead th").first().boundingBox(),
        scroller.boundingBox(),
      ]);
      expect(Math.abs((heading?.y ?? 0) - (box?.y ?? 0)), "the heading sticks").toBeLessThan(2);

      // A Locked Team: in the Lock column, or on a phone under its name.
      const locked = rows.filter({ hasText: "Payments Platform 01 Operations" });
      const lockColumn = locked.locator("td").nth(2);
      const underName = locked.locator("td").first().getByText("Locked");
      if (width >= 640) {
        await expect(lockColumn).toHaveText("Locked");
        await expect(underName).toBeHidden();
      } else {
        await expect(lockColumn).toBeHidden();
        await expect(underName).toBeVisible();
        await expect(table.getByRole("columnheader", { name: "Lock" })).toBeHidden();
      }

      // It narrows as it's typed, and each Team links to its Defaults tab.
      await search.fill("07");
      await expect(status).toHaveText("1 of 64 Teams · “07”");
      await expect(rows).toHaveCount(1);
      await expect(
        rows.getByRole("link", { name: "Payments Platform 07 Operations" }),
      ).toHaveAttribute("href", /\/teams\/[0-9a-f-]+\?tab=defaults$/);

      if (width === 1280) {
        for (const violation of await axeInEachTheme(page, { include: '[role="dialog"]' })) {
          expect(violation, "axe, with the dialog open").toBeUndefined();
        }
      }

      // Escape empties the search, then closes, with focus on the count.
      await page.keyboard.press("Escape");
      await expect(search).toHaveValue("");
      await expect(status).toHaveText("64 Teams · 6 Locked");
      await page.keyboard.press("Escape");
      await expect(dialog).toBeHidden();
      await expect(count).toBeFocused();
      // Opening and closing it changed nothing.
      await expect(bar).toBeHidden();
    });
  }

  await test.step("a Lock lists five of what it clears, and the rest in a dialog", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await main.getByRole("checkbox", { name: "Lock the Lifetime" }).check();
    await expect(bar).toContainText("1 unsaved change");
    await expect(main.getByText("Locking clears 64 Team defaults:")).toBeVisible();
    const list = main.getByRole("list", { name: "Team defaults and overrides the Lock clears" });
    await expect(list.getByRole("listitem")).toHaveCount(5);
    const more = main.getByRole("button", { name: "and 59 more" });
    await more.click();
    const clears = page.getByRole("dialog", {
      name: "Team defaults and overrides the Lock clears",
    });
    await expect(clears.getByRole("status")).toHaveText("64 Team defaults · 6 Locked");
    await expect(clears.locator("tbody tr")).toHaveCount(64);
    for (const violation of await axeInEachTheme(page, { include: '[role="dialog"]' })) {
      expect(violation, "axe, with what a Lock clears open").toBeUndefined();
    }
    await clears.getByRole("button", { name: "Close" }).click();
    await expect(more).toBeFocused();
    // The Lock is still the one change.
    await expect(bar).toContainText("1 unsaved change");

    // A Team's link, with the Lock unsaved, asks first; Keep editing stays,
    // with the dialog it was in.
    await more.click();
    await clears.getByRole("link", { name: "Payments Platform 02 Operations" }).click();
    const leave = page.getByRole("dialog", { name: "Leave without saving?" });
    await expect(leave).toBeVisible();
    await leave.getByRole("button", { name: "Keep editing" }).click();
    await expect(leave).toBeHidden();
    await expect(clears).toBeVisible();
    await expect(page).toHaveURL(path);
    // While the dialog is open, the page under it is hidden from the
    // accessibility tree, the bar too; closed, the change is still there.
    await page.keyboard.press("Escape");
    await expect(clears).toBeHidden();
    await expect(more).toBeFocused();
    await expect(bar).toContainText("1 unsaved change");

    // Discard changes goes to the Team's Defaults tab, and nothing was saved.
    await more.click();
    await clears.getByRole("link", { name: "Payments Platform 02 Operations" }).click();
    await leave.getByRole("button", { name: "Discard changes" }).click();
    await expect(page).toHaveURL(/\/teams\/[0-9a-f-]+\?tab=defaults$/);
    await page.goto(path);
    await expect(count).toBeVisible(pageReady);
    await expect(main.getByRole("checkbox", { name: "Lock the Lifetime" })).not.toBeChecked();
  });
});

// The App registration lists' rows (ui-review-at-scale.md §5.1, §6.5): the
// name on a line of its own, two lines at most, then cut, with the whole
// name in its tooltip; under it its Pills, never on its line, and the Entra
// tenant, which has no column; the Team in a column of its own, two lines
// at most. On a phone, "Entra tenant · Team" under the name, the Team a
// link or Unclaimed, then the Pills. A Team's list leaves out the Team, and
// an Entra tenant's the Entra tenant. The accessible names don't change.
test("the app registration lists put the Pills and the Entra tenant under a name that has its own line", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(180_000);
  // Payroll API's name is 60 characters, which shows whole at 1280px. The
  // Entra tenant's is 49, so on a phone it can't share a line with the Team.
  const medium = lengthen("Contoso Payroll API", 60);
  const tenantName = lengthen("Contoso Corporation Customer Identity (B2C)", 49);
  await lengthenNames(page, [
    ...scale.names.map(([fake, long]): [string, string] =>
      fake === "Contoso Payroll API" ? [fake, medium] : [fake, long],
    ),
    [scale.tenant, tenantName],
  ]);
  await signIn(page, /Avery Operator/);
  const long = (fake: string) => scale.names.find(([f]) => f === fake)?.[1] ?? "";
  const hrPortal = long("Contoso HR Portal");
  const base = `/o/${scale.slug}`;
  const path = (name: string) => scale.paths.find(([n]) => n === name)?.[1] ?? "";
  const table = page.getByRole("main").getByRole("table").first();
  const row = (name: string) => table.getByRole("row", { name: new RegExp(name.slice(0, 40)) });

  /** Where each part of a row's name cell is, and what its name's tooltip says. */
  const cell = (name: string) =>
    row(name)
      .locator('td[data-cell="name"]')
      .evaluate((td) => {
        const box = (el: Element | null | undefined) => {
          const r = el?.getBoundingClientRect();
          return r ? { top: r.top, bottom: r.bottom, left: r.left, right: r.right } : undefined;
        };
        const nameBox = td.querySelector(":scope > [data-name]");
        const link = nameBox?.querySelector("a");
        const pills = [...td.querySelectorAll(".rounded-pill")].filter(
          (p) => p.getClientRects().length > 0,
        );
        const under = [...td.querySelectorAll(":scope [data-name]")].filter((n) => n !== nameBox);
        return {
          lines: nameBox?.getAttribute("data-lines"),
          title: nameBox?.getAttribute("title") ?? null,
          linkTitle: link?.getAttribute("title") ?? null,
          name: box(nameBox),
          link: box(link),
          lineHeight: link ? parseFloat(getComputedStyle(link).lineHeight) : 0,
          pills: pills.map((p) => box(p)),
          under: under.map((n) => ({
            text: n.textContent,
            lines: n.getAttribute("data-lines"),
            box: box(n),
            links: [...n.querySelectorAll("a")].map((a) => a.textContent),
          })),
          right: td.getBoundingClientRect().right,
        };
      });
  /**
   * Each box around what's given that cuts it, or its focus ring when it has
   * focus: what can't be seen whole. `ring` is how far out the ring goes,
   * when it has none yet, such as for text.
   */
  const ringClippedBy = (target: ReturnType<Page["locator"]>, ring?: number) =>
    target.evaluate((a, given) => {
      const style = getComputedStyle(a);
      const out =
        given >= 0 ? given : parseFloat(style.outlineWidth) + parseFloat(style.outlineOffset);
      const box = a.getBoundingClientRect();
      const clippedBy: string[] = [];
      for (let el = a.parentElement; el && el !== document.body; el = el.parentElement) {
        const s = getComputedStyle(el);
        if (s.overflowX === "visible" && s.overflowY === "visible") continue;
        const r = el.getBoundingClientRect();
        const left = r.left + el.clientLeft;
        const top = r.top + el.clientTop;
        if (
          box.left - out < left - 0.5 ||
          box.top - out < top - 0.5 ||
          box.right + out > left + el.clientWidth + 0.5 ||
          box.bottom + out > top + el.clientHeight + 0.5
        ) {
          clippedBy.push(`${el.tagName.toLowerCase()}.${el.className}`);
        }
      }
      return clippedBy;
    }, ring ?? -1);
  const noSidewaysScroll = async () => {
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      ),
    ).toBe(0);
    expect(
      await table.evaluate((t) => {
        const wrap = t.parentElement as HTMLElement;
        return wrap.scrollWidth - wrap.clientWidth;
      }),
    ).toBeLessThanOrEqual(1);
  };

  await test.step("the master list at 1280px", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`${base}/app-registrations`);
    await expect(row(hrPortal)).toBeVisible(pageReady);
    await page.evaluate(() => document.fonts.ready);
    const headings = await table.getByRole("columnheader").allTextContents();
    expect(headings).toContain("Team");
    expect(headings).not.toContain("Entra tenant");
    await noSidewaysScroll();

    // The 180-character name: two lines, then cut, with its whole name in
    // the tooltip, and its Pills on the line under it.
    const hr = await cell(hrPortal);
    expect(hr.lines).toBe("2");
    expect(hr.title).toBe(hrPortal);
    expect(hr.linkTitle).toBeNull();
    const twoLines = 2 * hr.lineHeight + 1;
    expect((hr.link?.bottom ?? 0) - (hr.link?.top ?? 0)).toBeLessThanOrEqual(twoLines);
    expect((hr.link?.bottom ?? 0) - (hr.link?.top ?? 0)).toBeGreaterThan(hr.lineHeight);
    expect(hr.pills.length).toBeGreaterThanOrEqual(1);
    for (const p of hr.pills)
      expect(p?.top ?? 0).toBeGreaterThanOrEqual((hr.name?.bottom ?? 0) - 1);
    // The Entra tenant is under the name too, the only other name there,
    // one line.
    expect(hr.under.map((u) => u.text)).toEqual([tenantName]);
    expect(hr.under.map((u) => u.lines)).toEqual(["1"]);
    expect(hr.under[0]?.box?.top ?? 0).toBeGreaterThanOrEqual((hr.name?.bottom ?? 0) - 1);

    // The 60-character name is whole, so it has no tooltip.
    const payroll = await cell(medium);
    expect(payroll.title).toBeNull();
    await expect(row(medium).getByRole("link", { name: medium, exact: true })).toBeVisible();
    for (const p of payroll.pills)
      expect(p?.top ?? 0).toBeGreaterThanOrEqual((payroll.name?.bottom ?? 0) - 1);

    // The Team has a column of 170px, two lines at most, then cut.
    const teamColumn = await table
      .getByRole("columnheader", { name: "Team", exact: true })
      .evaluate((th) => th.getBoundingClientRect().width);
    expect(Math.abs(teamColumn - 170)).toBeLessThanOrEqual(1);
    const team = row(hrPortal).getByRole("link", { name: teamName });
    await expect(team).toBeVisible();
    const teamBox = await team.evaluate((a) => ({
      height: a.getBoundingClientRect().height,
      lineHeight: parseFloat(getComputedStyle(a).lineHeight),
      title: a.parentElement?.getAttribute("title") ?? null,
    }));
    expect(teamBox.height).toBeLessThanOrEqual(2 * teamBox.lineHeight + 1);
    expect(teamBox.title).toBe(teamName);

    // Its accessible names are as they were (direction.md §10).
    await expect(row(hrPortal).getByRole("checkbox", { name: `Select ${hrPortal}` })).toBeVisible();
    await expect(
      row(hrPortal).getByRole("button", { name: `Show the client secrets of ${hrPortal}` }),
    ).toBeVisible();
    await expect(
      row(hrPortal).getByRole("link", {
        name: `6 Rotation bindings of ${hrPortal}, 3 need attention`,
      }),
    ).toBeVisible();
    await expect(row(medium).getByRole("button", { name: `Claim ${medium}` })).toBeVisible();
  });

  for (const width of [390, 320]) {
    await test.step(`the master list at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`${base}/app-registrations`);
      await expect(row(hrPortal)).toBeVisible(pageReady);
      await page.evaluate(() => document.fonts.ready);
      await noSidewaysScroll();
      // Under the name: "Entra tenant · Team", each a Name, the tenant one
      // line and cut, the Team a link of two lines at most, then the Pills.
      const hr = await cell(hrPortal);
      expect(hr.under.map((u) => [u.text, u.lines])).toEqual([
        [tenantName, "1"],
        [teamName, "2"],
      ]);
      expect(hr.under[1]?.links).toEqual([teamName]);
      for (const p of hr.pills)
        expect(p?.top ?? 0).toBeGreaterThanOrEqual((hr.under[1]?.box?.bottom ?? 0) - 1);
      expect(hr.under[0]?.box?.top ?? 0).toBeGreaterThanOrEqual((hr.name?.bottom ?? 0) - 1);
      // The long tenant can't hide the Team: its link shows, and its focus
      // ring isn't clipped, as focus can land on it.
      const teamLink = row(hrPortal).getByRole("link", { name: teamName });
      await teamLink.focus();
      await page.keyboard.press("Shift+Tab");
      await page.keyboard.press("Tab");
      await expect(teamLink).toBeFocused();
      expect(await ringClippedBy(teamLink)).toEqual([]);
      // Or Unclaimed, in words, which shows too.
      const payroll = await cell(medium);
      expect(payroll.under.map((u) => u.text)).toEqual([tenantName, "Unclaimed"]);
      expect(payroll.under[1]?.links).toEqual([]);
      const unclaimed = row(medium).getByText("Unclaimed", { exact: true });
      expect(await ringClippedBy(unclaimed, 0)).toEqual([]);
    });
  }

  for (const width of [1280, 390]) {
    await test.step(`a Team's list at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
      await page.goto(path("Team, App registrations"));
      await expect(row(hrPortal)).toBeVisible(pageReady);
      await noSidewaysScroll();
      expect(await table.getByRole("columnheader").allTextContents()).not.toContain("Team");
      await expect(row(hrPortal).getByRole("link", { name: teamName })).toHaveCount(0);
      // The Entra tenant alone under the name.
      expect((await cell(hrPortal)).under.map((u) => u.text)).toEqual([tenantName]);
      // Expanded, the row doesn't name the Team either, though it has no
      // Team column.
      await row(hrPortal)
        .getByRole("button", { name: `Show the client secrets of ${hrPortal}` })
        .click();
      const details = table.locator("tbody > tr").filter({ has: page.locator("td[colspan]") });
      await expect(details).toHaveCount(1);
      // What the row has no column for, but not the Team.
      await expect(details.locator("dt")).toHaveText(
        width === 1280 ? ["Client secrets"] : ["Client secrets", "Write access"],
      );
      await expect(details.getByRole("link", { name: teamName })).toHaveCount(0);
    });
  }

  for (const width of [1280, 390]) {
    await test.step(`an Entra tenant's list at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
      await page.goto(`${path("Entra tenant")}?tab=app-registrations`);
      await expect(row(hrPortal)).toBeVisible(pageReady);
      await noSidewaysScroll();
      await expect(row(hrPortal).locator('td[data-cell="name"]')).not.toContainText(tenantName);
      // The Team stays: a column at 1280px, alone under the name on a phone.
      await expect(row(hrPortal).getByRole("link", { name: teamName })).toBeVisible();
      expect((await cell(hrPortal)).under.map((u) => u.text)).toEqual(
        width === 1280 ? [] : [teamName],
      );
    });
  }
});

// The Overview's Your Teams (ui-review-at-scale.md §5.5, slice 6): the full
// table, where it has 800px or more, fits the page, the Team's name takes
// the spare width with its role under it, and each numeric heading is two
// lines at most; under 800px each Team is a block, its counts under their
// labels. Neither the table nor the page scrolls sideways, at any width:
// beside the sidebar the table is 314px narrower than the window, so at
// 1120px it's 806px and the full table, and at 1110px 796px and blocks, as
// at 960px, where the full table, under the 640px threshold others have,
// scrolled and hid To decide.
test("the Overview's Your Teams fits the page at every width, its headings two lines and each Team a block under 800px", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(300_000);
  await lengthenNames(page);
  await signIn(page, /Avery Operator/);
  const path = scale.paths.find(([name]) => name === "Overview")?.[1] ?? "";
  const yourTeams = page
    .getByRole("main")
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Your Teams", level: 2 }) });
  const table = yourTeams.getByRole("table");
  const longRow = table
    .getByRole("row")
    .filter({ has: page.getByRole("link", { name: teamName }) });
  const unbrokenName = table.getByRole("link", { name: unbrokenTeamName });

  /** How many lines el takes: its content's height over its line height. */
  const linesOf = (el: Element) => {
    const style = getComputedStyle(el);
    const height =
      el.getBoundingClientRect().height -
      parseFloat(style.paddingTop) -
      parseFloat(style.paddingBottom) -
      parseFloat(style.borderTopWidth) -
      parseFloat(style.borderBottomWidth);
    return Math.round(height / parseFloat(style.lineHeight));
  };

  for (const width of [1280, 1120, 1110, 960, 390, 320]) {
    await test.step(`at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height: width >= 860 ? 800 : 844 });
      await page.goto(path);
      await expect(longRow).toBeVisible(pageReady);
      await page.waitForLoadState("networkidle");
      await expect(yourTeams.locator(".animate-pulse")).toHaveCount(0, pageReady);
      await page.evaluate(() => document.fonts.ready);

      // Neither the page nor the table scrolls sideways.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      expect(
        await table.evaluate((t) => {
          const box = t.parentElement;
          return box ? box.scrollWidth - box.clientWidth : -1;
        }),
      ).toBe(0);

      // A name is two lines at most, and one with no spaces breaks inside
      // its box rather than widening the table.
      for (const name of [longRow.getByRole("link", { name: teamName }), unbrokenName]) {
        expect(await name.evaluate(linesOf)).toBeLessThanOrEqual(2);
      }

      // Blocks under 800px of the table's width: just under that at 1110px.
      const tableWidth = await yourTeams.evaluate((section) => section.clientWidth);
      const full = width >= 1120;
      expect(tableWidth < 800, `blocks at ${String(tableWidth)}px`).toBe(!full);

      if (full) {
        // The Team's role is words under its name, and the numeric
        // headings wrap rather than widening the table.
        const headings = table.locator("thead th");
        // The row is as tall as its tallest heading, so count each text's lines.
        const lines = await headings.evaluateAll((ths) =>
          ths.map((th) => {
            const text = document.createRange();
            text.selectNodeContents(th);
            const tops = new Set([...text.getClientRects()].map((r) => Math.round(r.top)));
            return `${th.textContent}: ${String(tops.size)}`;
          }),
        );
        expect(lines).toEqual([
          "Team: 1",
          "App registrations: 2",
          "Expired, unmanaged: 2",
          "Expiring in 30 days, unmanaged: 2",
          "Unmanaged client secrets: 2",
          "To decide: 1",
        ]);
        await expect(longRow.getByRole("cell").first()).toHaveText(`${teamName}Team owner`);
        // The Team's column takes the spare width.
        const [team, ...rest] = await headings.evaluateAll((ths) =>
          ths.map((th) => th.getBoundingClientRect().width),
        );
        for (const other of rest) expect(team).toBeGreaterThan(width === 1280 ? 2 * other : other);
      } else {
        // One column: the name, a line of the role and the app
        // registrations, then each count under its label.
        await expect(table.locator("thead th")).toHaveText(["Team"]);
        await expect(longRow.getByRole("cell")).toHaveCount(1);
        await expect(longRow).toContainText(/Team owner · \d+ app registrations?/);
        await expect(longRow.getByRole("term")).toHaveText([
          "Expired, unmanaged",
          "Expiring in 30 days, unmanaged",
          "Unmanaged client secrets",
          "To decide",
        ]);
        // Each count ends at the block's right edge.
        const edges = await longRow.evaluate((tr) => {
          const cell = tr.querySelector("td");
          const right = cell
            ? cell.getBoundingClientRect().right - parseFloat(getComputedStyle(cell).paddingRight)
            : 0;
          return [...tr.querySelectorAll("dd")].map((dd) =>
            Math.round(right - dd.getBoundingClientRect().right),
          );
        });
        expect(edges).toEqual([0, 0, 0, 0]);
      }

      for (const violation of await axeInEachTheme(page, { include: "main" })) {
        expect(violation, `axe at ${String(width)}px`).toBeUndefined();
      }
    });
  }
});

// A Rotation binding's page names its Key Vault above its title, inside its
// heading, and neither is cut; its rail starts with the vault's URI. The
// Registered vault's bindings are a table whose Key Vault secret is one
// line, cut, where it's wide, and a block of lines on a phone, which
// doesn't scroll sideways; the line above it counts its Teams. The app
// registration's Client secrets cut the binding's name to one line
// (direction.md §3, Names and Detail page layout; ui-review-at-scale.md
// §5.4, §5.8). The vault's name is long here only, as the Key Vaults
// pages aren't this test's.
test("a Rotation binding's page names its vault whole above its title, and the vault's page and Client secrets cut the binding's name", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(240_000);
  const vaultName = lengthen("Payments production", 100);
  await lengthenNames(page, [...scale.names, ["Payments production", vaultName]]);
  await signIn(page, /Avery Operator/);
  const pathOf = (name: string) => scale.paths.find(([n]) => n === name)?.[1] ?? "";
  const main = page.getByRole("main");
  const title = main.getByRole("heading", { level: 1 });

  for (const [width, height] of [
    [1280, 800],
    [390, 844],
    [320, 568],
  ] as const) {
    await page.setViewportSize({ width, height });
    const phone = width < 640;

    await test.step(`the binding's page at ${String(width)}px`, async () => {
      await page.goto(pathOf("Rotation binding"));
      await expect(title).toHaveAccessibleName(`Key Vault ${vaultName} ${secretName}`, pageReady);
      await page.waitForLoadState("networkidle");
      await page.evaluate(() => document.fonts.ready);
      const measured = await title.evaluate((h) => {
        const line = h.firstElementChild as HTMLElement;
        const style = getComputedStyle(line);
        return {
          line: line.textContent,
          lineSize: style.fontSize,
          lineHeight: parseFloat(style.lineHeight),
          lineLines: Math.round(line.getBoundingClientRect().height / parseFloat(style.lineHeight)),
          lineCut: line.scrollWidth > line.clientWidth || line.scrollHeight > line.clientHeight + 1,
          lineClips: style.overflow !== "visible" || style.textOverflow !== "clip",
          titleSize: getComputedStyle(h).fontSize,
          // The heading is inline, so its box is the one around it.
          titleCut: ((box) => box.scrollWidth > box.clientWidth)(h.parentElement as HTMLElement),
          titleText: h.lastChild?.textContent,
          pageScrolls: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        };
      });
      expect(measured).toMatchObject({
        line: `Key Vault ${vaultName}`,
        lineSize: "13px",
        lineCut: false,
        lineClips: false,
        titleSize: phone ? "18px" : "22px",
        titleCut: false,
        titleText: secretName,
        pageScrolls: 0,
      });
      // The vault's 100 characters wrap rather than being cut.
      expect(measured.lineLines, "the vault's line wraps").toBeGreaterThan(1);
      await expect(title.getByRole("link", { name: vaultName })).toBeVisible();
      // The title's Pills follow its last line, as a word would: about 10px
      // after it where that line has room for them, else at the start of
      // the next line.
      const pill = await title.evaluate((h) => {
        const text = h.lastChild as Text;
        const range = document.createRange();
        range.selectNodeContents(text);
        const lines = [...range.getClientRects()];
        const last = lines[lines.length - 1] as DOMRect;
        // After the heading, a space, then the Pills.
        const pills = h.nextElementSibling?.nextElementSibling as HTMLElement;
        const box = (h.parentElement as HTMLElement).getBoundingClientRect();
        const first = (pills.firstElementChild as HTMLElement).getBoundingClientRect();
        return {
          gap: first.left - last.right,
          sameLine: first.top < last.bottom && first.bottom > last.top,
          room: box.right - last.right >= 10 + pills.getBoundingClientRect().width,
          fromLeft: first.left - box.left,
        };
      });
      if (pill.room || width === 1280) {
        expect(pill, "the Pill follows the title's last line").toMatchObject({ sameLine: true });
        expect(pill.gap).toBeGreaterThanOrEqual(6);
        expect(pill.gap).toBeLessThanOrEqual(14);
      } else {
        expect(pill, "the Pill starts the next line").toMatchObject({ sameLine: false });
        // At the title's left edge: the gap before it collapses there.
        expect(Math.abs(pill.fromLeft), "the wrapped Pill's indent").toBeLessThanOrEqual(0.5);
      }
      const terms = await page
        .getByRole("complementary", { name: `About ${vaultName} / ${secretName}` })
        .getByRole("term")
        .allTextContents();
      expect(terms[0]).toBe("Vault URI");
      expect(terms).not.toContain("Key Vault secret");
      expect(terms).not.toContain("Vault");
      expect(await axeInEachTheme(page, {})).toEqual([]);
    });

    await test.step(`the Registered vault's page at ${String(width)}px`, async () => {
      await page.goto(pathOf("Registered vault"));
      const table = main.getByRole("table", { name: `Rotation bindings on ${vaultName}` });
      const secret = table.getByRole("link", { name: secretName });
      await expect(secret).toBeVisible(pageReady);
      await page.waitForLoadState("networkidle");
      await page.evaluate(() => document.fonts.ready);
      // Its one Team is named, and links to it.
      const count = main.getByRole("status").filter({ hasText: /Rotation binding\b/ });
      await expect(count).toHaveText(/^1 Rotation binding · /);
      await expect(count).toContainText(`${teamName} 1`);
      await expect(count.getByRole("link", { name: teamName })).toBeVisible();
      const measured = await table.evaluate((t) => {
        // The box it scrolls in: the nearest one that scrolls sideways.
        let box = t.parentElement as HTMLElement;
        while (box.parentElement && !/auto|scroll/.test(getComputedStyle(box).overflowX)) {
          box = box.parentElement;
        }
        const name = t
          .querySelector("tbody [data-name] a[href*='/bindings/']")
          ?.closest("[data-name]");
        const row = t.querySelector("tbody tr");
        return {
          columns: t.querySelectorAll("thead th").length,
          scrolls: box.scrollWidth - box.clientWidth,
          lines: name?.getAttribute("data-lines"),
          title: name?.getAttribute("title") ?? null,
          // What's cut is the link in it, its one element.
          cut: ((link) =>
            !!link &&
            (link.scrollWidth > link.clientWidth || link.scrollHeight > link.clientHeight + 1))(
            name?.firstElementChild,
          ),
          rowHeight: Math.round(row?.getBoundingClientRect().height ?? 0),
          pageScrolls: document.documentElement.scrollWidth - document.documentElement.clientWidth,
        };
      });
      expect(measured).toMatchObject({
        columns: phone ? 1 : 4,
        scrolls: 0,
        // One line where the table is wide, three at most where it isn't.
        lines: phone ? "3" : "1",
        pageScrolls: 0,
      });
      // Where the table is wide, its 123 characters are cut; on a phone three
      // lines may hold them. Cut, it's whole in its title, and on its page.
      if (!phone) expect(measured.cut).toBe(true);
      expect(measured.title).toBe(measured.cut ? secretName : null);
      // Where the table is wide, the limit is every table's. On a phone a
      // block is no taller than its lines: three of the Key Vault secret,
      // its Pills and state, two of its app registration and one of the
      // rest. A line of the rest that wrapped would add 16px or more.
      expect(measured.rowHeight, "the tallest binding's row").toBeLessThanOrEqual(
        phone ? 175 : tallestRow,
      );
      expect(await axeInEachTheme(page, {})).toEqual([]);
    });

    await test.step(`the app registration's Client secrets at ${String(width)}px`, async () => {
      await page.goto(pathOf("App registration, Client secrets"));
      const table = main.getByRole("table", { name: /^Client secrets of / });
      // Its name is vault first, as the vault isn't in view here (§5.8).
      const named = `${vaultName} / ${secretName}`;
      const link = table.getByRole("link", { name: named });
      await expect(link).toBeVisible(pageReady);
      await page.evaluate(() => document.fonts.ready);
      // "Current of" the binding's name: one line, cut, the vault first
      // down to about 12 characters, then the secret's name, whole in its
      // title and on the binding's page.
      await expect(link.locator("[title]")).toHaveAttribute("title", named);
      const parts = await link.evaluate((a) =>
        [...(a.firstElementChild?.children ?? [])].map((part) => {
          const box = part.getBoundingClientRect();
          return { text: part.textContent, width: box.width, height: box.height };
        }),
      );
      expect(parts.map((p) => p.text)).toEqual([vaultName, " / ", secretName]);
      // One line: every part the height of one line of 12px text.
      for (const p of parts) expect(p.height).toBeLessThan(20);
      // The vault keeps about 12 characters, more than nothing.
      expect(parts[0]?.width ?? 0).toBeGreaterThan(40);
      const row = link.locator("xpath=ancestor::tr[1]");
      if (!phone) {
        expect((await row.boundingBox())?.height ?? 0).toBeLessThanOrEqual(tallestRow);
      }
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        ),
      ).toBe(0);
    });
  }
});

// Requests' Request column takes the spare width, with its name two lines
// and its kind's Pill and Team under it; Requested by is 170px. Who, in the
// audit log, and a Team's name in Notifications' From your Teams are two
// lines at most. The App registrations' and Key Vaults' descriptions are
// one line (ui-review-at-scale.md §5.4, §5.6, §5.7; direction.md, Names).
test("Requests, the audit log and Notifications cut long names at two lines, and page descriptions are one line", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(420_000);
  await lengthenNames(page);
  await signIn(page, /Avery Operator/);
  const pathOf = (name: string) => scale.paths.find(([n]) => n === name)?.[1] ?? "";
  const appName = scale.names.find(([fake]) => fake === "Contoso Legacy CRM")?.[1] ?? "";
  // The member's is the last of the long names.
  const memberName = scale.names.at(-1)?.[1] ?? "";

  /**
   * A Name's lines, whether it's cut and its tooltip: of what it cuts, the
   * one element it holds or itself, its content's height over its line
   * height.
   */
  const nameOf = (box: Element) => {
    const cut = box.childNodes.length === 1 && box.firstElementChild ? box.firstElementChild : box;
    const style = getComputedStyle(cut);
    const height =
      cut.clientHeight - parseFloat(style.paddingTop) - parseFloat(style.paddingBottom);
    return {
      lines: Math.round(height / parseFloat(style.lineHeight)),
      cut: cut.scrollHeight > cut.clientHeight + 1 || cut.scrollWidth > cut.clientWidth,
      title: box.getAttribute("title"),
    };
  };
  /** Whether below's top is at or under above's bottom. */
  const under = async (above: Locator, below: Locator) => {
    const [a, b] = [await above.boundingBox(), await below.boundingBox()];
    return !!a && !!b && b.y >= a.y + a.height - 1;
  };
  /** Waits for the page at path to load, its fonts too. */
  const open = async (path: string, ready: Locator) => {
    await page.goto(path);
    await expect(ready).toBeVisible(pageReady);
    await page.waitForLoadState("networkidle");
    await expect(page.locator(".animate-pulse")).toHaveCount(0, pageReady);
    await page.evaluate(() => document.fonts.ready);
  };
  const pageScrolls = () =>
    page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
  const tableScrolls = (table: Locator) =>
    table.evaluate((t) => {
      const box = t.parentElement;
      return box ? box.scrollWidth - box.clientWidth : -1;
    });
  const headingWidths = (table: Locator) =>
    table
      .locator("thead th")
      .evaluateAll((ths) =>
        Object.fromEntries(
          ths.map((th) => [th.textContent, Math.round(th.getBoundingClientRect().width)]),
        ),
      );

  for (const width of [1280, 390, 320]) {
    await test.step(`at ${String(width)}px`, async () => {
      await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
      const wide = width === 1280;

      // Requests, To decide: the claim request for the 180-character app
      // registration, by the 100-character member, for the 100-character Team.
      const requests = page.getByRole("table", { name: "Requests to decide" });
      const row = requests
        .getByRole("row")
        .filter({ has: page.getByRole("link", { name: appName }) });
      await open(pathOf("Requests, To decide"), row);
      expect(await pageScrolls()).toBe(0);
      expect(await tableScrolls(requests)).toBe(0);
      const name = row
        .locator("[data-name]")
        .filter({ has: page.getByRole("link", { name: appName }) });
      expect(await name.evaluate(nameOf)).toEqual({ lines: 2, cut: true, title: appName });
      // The Pill and the Team are under the name, never on its line, and
      // the Team is one line, cut.
      const pill = row.getByText("Claim request", { exact: true });
      expect(await pill.evaluate((p) => p.closest("[data-name]") === null)).toBe(true);
      expect(await under(name, pill)).toBe(true);
      const team = row
        .locator("[data-name]")
        .filter({ has: page.getByRole("link", { name: teamName }) });
      expect(await team.evaluate(nameOf)).toEqual({ lines: 1, cut: true, title: teamName });
      expect(await under(name, team)).toBe(true);
      // A screen reader hears the arrow as words, apart from the Team's name.
      await expect(
        row.getByRole("cell", { name: `${appName} Claim request for ${teamName}` }),
      ).toBeVisible();
      if (wide) {
        // The Request column takes the spare width; Requested by is 170px,
        // its name two lines, cut.
        const widths = await headingWidths(requests);
        expect(widths["Requested by"]).toBe(170);
        for (const [heading, w] of Object.entries(widths)) {
          if (heading !== "Request") expect(widths.Request, heading).toBeGreaterThan(w);
        }
        const by = row.getByRole("cell").nth(3).locator("[data-name]");
        expect(await by.evaluate(nameOf)).toEqual({ lines: 2, cut: true, title: memberName });
        expect((await row.boundingBox())?.height).toBeLessThanOrEqual(tallestRow);
      }
      for (const violation of await axeInEachTheme(page, { include: "main" })) {
        expect(violation, `axe on Requests at ${String(width)}px`).toBeUndefined();
      }

      // Requests, Decided: who asked for a claim, under its Request, and who
      // decided it are each two lines at most, cut where they don't fit,
      // and don't widen the table. Both say "by", so they're told apart by their place in the
      // row: who asked comes first, in the Request, then who decided.
      const decided = page.getByRole("table", { name: "Decided requests" });
      const decidedRow = decided.getByRole("row").filter({ hasText: "Not this quarter." });
      await open(pathOf("Requests, Decided"), decidedRow);
      expect(await pageScrolls()).toBe(0);
      expect(await tableScrolls(decided)).toBe(0);
      const byNames = decidedRow.locator("[data-name]").filter({ hasText: /^by\s/ });
      await expect(byNames).toHaveCount(2);
      const request = decidedRow.getByRole("cell").first();
      const requester = byNames.first();
      const decider = byNames.last();
      // Who asked is in the Request, under its name; who decided isn't the
      // Request's, but at 1280px is in a column of its own.
      expect(await requester.evaluate((n) => n.closest("td")?.cellIndex)).toBe(0);
      if (wide) expect(await decider.evaluate((n) => n.closest("td")?.cellIndex)).toBe(2);
      expect(await decider.evaluate(nameOf)).toEqual({
        lines: 2,
        cut: true,
        title: `by\u00a0${memberName}`,
      });
      // The Request column takes the spare width at 1280px, where the
      // name fits its two lines whole; on a phone it's cut, with its
      // tooltip.
      const asked = await requester.evaluate(nameOf);
      expect(asked.lines, "who asked").toBe(2);
      expect(asked.title, "who asked").toBe(asked.cut ? `by\u00a0${memberName}` : null);
      if (!wide) expect(asked.cut, "who asked").toBe(true);
      expect(await under(request.locator("[data-name]").first(), requester)).toBe(true);

      // The audit log: Who is two lines, cut, in a 170px column at 1280px;
      // stacked, the role follows it.
      const log = page.getByRole("table", { name: "Audit log" });
      const entry = log.getByRole("row").nth(1);
      await open(pathOf("Audit log"), entry);
      expect(await pageScrolls()).toBe(0);
      const who = entry.getByRole("cell").nth(1);
      const whoName = who.locator("[data-name]");
      expect(await whoName.evaluate(nameOf)).toEqual({ lines: 2, cut: true, title: memberName });
      if (wide) {
        const widths = await headingWidths(log);
        expect(widths.Who).toBe(170);
        expect(widths.What).toBeGreaterThan((widths.When ?? 0) + (widths.Who ?? 0));
      } else {
        // Its link is its two 24px lines, the tap area, and no taller.
        expect(
          await whoName.evaluate((n) => {
            const link = n.firstElementChild ?? n;
            return [
              getComputedStyle(link).lineHeight,
              Math.round(link.getBoundingClientRect().height),
            ];
          }),
        ).toEqual(["24px", 48]);
        await expect(who).toContainText(/· (Organization admin|Team owner)$/);
        expect(await under(whoName, who.getByText(/^(Organization admin|Team owner)$/))).toBe(true);
      }
      for (const violation of await axeInEachTheme(page, { include: "main" })) {
        expect(violation, `axe on the audit log at ${String(width)}px`).toBeUndefined();
      }

      // Notifications, From your Teams: a Team's name is two lines, cut,
      // with its role's Pill under it; one with no spaces breaks inside its
      // box, and nothing widens the page.
      const yourTeams = page.getByRole("list", { name: "Your Teams" });
      const longTeam = yourTeams.getByRole("listitem", { name: teamName });
      await open(pathOf("Notifications"), longTeam);
      expect(await pageScrolls()).toBe(0);
      const teamTitle = longTeam.locator("[data-name]");
      expect(await teamTitle.evaluate(nameOf)).toEqual({ lines: 2, cut: true, title: teamName });
      const role = longTeam.getByText("Team owner", { exact: true });
      expect(await role.evaluate((p) => p.closest("[data-name]") === null)).toBe(true);
      expect(await under(teamTitle, role)).toBe(true);
      const unbrokenTitle = yourTeams
        .getByRole("listitem", { name: unbrokenTeamName })
        .locator("[data-name]");
      expect((await unbrokenTitle.evaluate(nameOf)).lines).toBeLessThanOrEqual(2);
      for (const violation of await axeInEachTheme(page, { include: "main" })) {
        expect(violation, `axe on Notifications at ${String(width)}px`).toBeUndefined();
      }
    });
  }

  // The two descriptions are one line about the object at 1280px (§5.7).
  await page.setViewportSize({ width: 1280, height: 800 });
  for (const [where, description] of [
    [
      "App registrations",
      "Every app registration in this Organization’s Entra tenants, as Lookout last synced them.",
    ],
    ["Key Vaults", "The Key Vaults that Rotation bindings write to."],
  ] as const) {
    // The paragraph that holds it, so a longer one is found too.
    const text = page.getByRole("main").locator("p").filter({ hasText: description }).first();
    await open(pathOf(where), text);
    expect(
      await text.evaluate((p) =>
        Math.round(p.getBoundingClientRect().height / parseFloat(getComputedStyle(p).lineHeight)),
      ),
      where,
    ).toBe(1);
    await expect(text).toHaveText(description);
  }
});

// A requester's and a decider's name with no spaces, as Avery's here,
// breaks inside its cell on every tab of Requests rather than widening the
// table, at 1280px and on a phone; and at 320px, Decided's Request and
// Reason fit side by side (ui-review-at-scale.md, As built: slice 8).
test("Requests don't scroll sideways with a requester's and decider's name that has no spaces", async ({
  page,
}) => {
  requirePinnedBrowser(test.info().project);
  test.setTimeout(240_000);
  // The member's is the last of the long names: made of one 100-character word.
  const member = scale.names.at(-1)?.[0] ?? "";
  const unbrokenMember = unbroken(`${member} Wolfeschlegelsteinhausen`, 100);
  await lengthenNames(page, [...scale.names.slice(0, -1), [member, unbrokenMember]]);
  await signIn(page, /Avery Operator/);

  for (const width of [1280, 390, 320]) {
    await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
    for (const [tab, label] of [
      ["Requests, To decide", "Requests to decide"],
      ["Requests, Yours", "Your requests"],
      ["Requests, Decided", "Decided requests"],
    ] as const) {
      await test.step(`${tab} at ${String(width)}px`, async () => {
        const table = page.getByRole("table", { name: label });
        await page.goto(scale.paths.find(([n]) => n === tab)?.[1] ?? "");
        await expect(table.getByRole("row").nth(1)).toBeVisible(pageReady);
        await page.waitForLoadState("networkidle");
        await page.evaluate(() => document.fonts.ready);
        const scrolls = await table.evaluate((t) => {
          const box = t.parentElement;
          const doc = document.documentElement;
          return {
            table: box ? box.scrollWidth - box.clientWidth : -1,
            page: doc.scrollWidth - doc.clientWidth,
          };
        });
        expect(scrolls).toEqual({ table: 0, page: 0 });
        if (label === "Decided requests") {
          // Who asked for the claim and who decided it each start on the
          // line "by" is on, and fill both lines. Who asked comes first in
          // the row, in its Request; who decided after.
          const byNames = table
            .getByRole("row")
            .filter({ hasText: "Not this quarter." })
            .locator("[data-name]")
            .filter({ hasText: /^by\s/ });
          await expect(byNames).toHaveCount(2);
          for (const name of [byNames.first(), byNames.last()]) {
            expect(
              await name.evaluate((box) => {
                const texts: Text[] = [];
                const walker = document.createTreeWalker(box, NodeFilter.SHOW_TEXT);
                for (let n = walker.nextNode(); n; n = walker.nextNode()) texts.push(n as Text);
                const name = texts.find((t) => t.data.length > 3);
                const top = (text: Text | undefined, at: number) => {
                  if (!text) return -1;
                  const range = document.createRange();
                  range.setStart(text, at);
                  range.setEnd(text, at + 1);
                  return Math.round(range.getBoundingClientRect().top);
                };
                const style = getComputedStyle(box);
                return {
                  nameOnByLine: top(texts[0], 0) === top(name, 0),
                  lines: Math.round(box.clientHeight / parseFloat(style.lineHeight)),
                };
              }),
            ).toEqual({ nameOnByLine: true, lines: 2 });
          }
        }
      });
    }
  }
});
