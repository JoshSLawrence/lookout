import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { fakeContoso, signIn, unique } from "./helpers";

// No page scrolls sideways when the names in it are long, and no table
// makes rows that can't be scanned (docs/design/direction.md §3, Names and
// Tables; docs/design/proposals/ui-review-at-scale.md §8). Every route
// loads with a 180-character app registration name, a 100-character Team
// name, a 123-character Key Vault secret name, a 100-character member name
// and 64 Teams' defaults:
//
// - at 1280px and at 390px, the page doesn't scroll sideways;
// - at 1280px, no table scrolls sideways, and no table row is taller than
//   120px.
//
// The pages that don't pass yet are in knownFailures, which only shrinks:
// the test fails on a problem that isn't in it, and on one in it that has
// gone, so the list is trimmed as each page is fixed.
//
// The Team, the Key Vault secret and the 64 Teams are real. The fake Graph's
// app registrations and the fake sign-in's people have fixed names, so the
// API's answers have those names swapped for long ones on their way to the
// page (lengthenNames).

/** The pages that don't pass yet, each with the finding and slice that fix it. */
const knownFailures = new Map<string, string>([
  ["Overview at 1280px: a table scrolls sideways", "F2, slice 6"],
  ["App registration, Client secrets at 1280px: a row is taller than 120px", "F18, slice 7"],
  ["App registration, Activity at 1280px: a row is taller than 120px", "F24, slice 8"],
  // A Team's members are #390 to #394's (ui-review-at-scale.md §10).
  ["Team, Members at 1280px: a table scrolls sideways", "F30, #390 to #394"],
  ["Team, Members at 1280px: a row is taller than 120px", "F30, #390 to #394"],
  // Found by this test: a member's name in Team members' choices.
  ["Team, Notifications at 1280px: a table scrolls sideways", "new: Name for the member"],
  ["Team, Notifications at 1280px: a row is taller than 120px", "new: Name for the member"],
  ["Team, Activity at 1280px: a table scrolls sideways", "F24, slice 8"],
  ["Team, Activity at 1280px: a row is taller than 120px", "F24, slice 8"],
  ["Registered vault at 1280px: a row is taller than 120px", "F20, slice 7"],
  // Found by this test: a delivery's subject names the Team in full.
  ["Email, Deliveries at 1280px: a row is taller than 120px", "new: Name for the subject"],
  ["Requests, To decide at 1280px: a table scrolls sideways", "F23, slice 8"],
  ["Requests, To decide at 1280px: a row is taller than 120px", "F23, slice 8"],
  ["Requests, Yours at 1280px: a row is taller than 120px", "F23, slice 8"],
  ["Audit log at 1280px: a row is taller than 120px", "F24, slice 8"],
]);

const widths = [1280, 390] as const;
const tallestRow = 120;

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
  /** Each fake name, and the long one the pages are given in its place. */
  names: [string, string][];
  paths: [string, string][];
}

let scale: Scale;

test.beforeAll(async ({ browser }, testInfo) => {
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
    displayName: `Contoso ${org.suffix}`,
    clientId: fakeContoso.clientId,
    clientSecret: fakeContoso.clientSecret,
  });

  // The Team with the long name. Avery, who creates it, is its Team owner,
  // so the Overview and Notifications list it.
  const team = await api<{ id: string }>("POST", `${o}/teams`, { name: teamName });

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

  // A claim request waiting on an Organization admin, and an Invitation.
  await api("POST", `${o}/app-registrations/${app("Contoso Legacy CRM").id}/claim-requests`, {
    teamId: team.id,
    justification: "We run the CRM's nightly export.",
  });
  await api("POST", `${o}/invitations`, { email: `scale-${org.suffix}@fabrikam.example` });

  const names: [string, string][] = [
    ...apps.map((a): [string, string] => [a.displayName, lengthen(a.displayName, 180)]),
    [me.account.displayName, lengthen(`${me.account.displayName} Wolfeschlegelsteinhausen`, 100)],
  ];

  const base = `/o/${org.slug}`;
  const appPath = `${base}/app-registrations/${hrPortal.id}`;
  const teamPath = `${base}/teams/${team.id}`;
  scale = {
    slug: org.slug,
    names,
    // Not the Account page: it lists every Organization Avery is in, and
    // the other specs make theirs in the same database, so what it shows
    // changes from run to run.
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
      ["Platform, Organizations", "/platform"],
      ["Platform, Operators", "/platform/operators"],
      ["Platform, Audit log", "/platform/audit"],
    ],
  };
  await page.close();
});

/**
 * Gives the page the long names: in every answer of the API, a string that
 * is one of the fake names becomes its long one.
 */
async function lengthenNames(page: Page) {
  const long = new Map(scale.names);
  const swap = (value: unknown): unknown => {
    if (typeof value === "string") return long.get(value) ?? value;
    if (Array.isArray(value)) return value.map(swap);
    if (value && typeof value === "object") {
      return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, swap(v)]));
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

/** What's wrong with the page as it is, at width: each problem, and what shows it. */
async function problems(page: Page, width: number): Promise<[string, string][]> {
  const measured = await page.evaluate(() => {
    const shown = (el: Element) => el.getClientRects().length > 0;
    const doc = document.documentElement;
    const tables = [...document.querySelectorAll("table")].filter(shown).map((table) => {
      // The box it scrolls in, if any: the nearest one that scrolls sideways.
      let box = table.parentElement;
      while (box && !/auto|scroll/.test(getComputedStyle(box).overflowX)) box = box.parentElement;
      const rows = [...table.tBodies].flatMap((b) => [...b.rows]).filter(shown);
      const tallest = rows.reduce<HTMLTableRowElement | undefined>(
        (t, r) =>
          !t || r.getBoundingClientRect().height > t.getBoundingClientRect().height ? r : t,
        undefined,
      );
      const name =
        table.closest("[role=region]")?.getAttribute("aria-label") ??
        table.getAttribute("aria-label") ??
        "a table";
      return {
        name: name.length > 40 ? `${name.slice(0, 40)}…` : name,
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
  const scrolling = measured.tables.filter((t) => t.scrolls > 1);
  if (scrolling.length > 0) {
    found.push([
      "a table scrolls sideways",
      scrolling.map((t) => `${t.name} by ${String(t.scrolls)}px`).join("; "),
    ]);
  }
  const tall = measured.tables.filter((t) => t.tallest > tallestRow);
  if (tall.length > 0) {
    found.push([
      `a row is taller than ${String(tallestRow)}px`,
      tall.map((t) => `${t.name}, ${String(t.tallest)}px: “${t.tallestText}…”`).join("; "),
    ]);
  }
  return found;
}

test("no page scrolls sideways, and no table is too wide or too tall, with long names", async ({
  page,
}) => {
  test.setTimeout(600_000);
  await lengthenNames(page);
  await signIn(page, /Avery Operator/);

  const found = new Map<string, string>();
  for (const width of widths) {
    await page.setViewportSize({ width, height: width === 1280 ? 800 : 844 });
    for (const [name, path] of scale.paths) {
      await test.step(`${name} at ${String(width)}px`, async () => {
        await page.goto(path);
        await expect(page.getByRole("main").getByRole("heading", { level: 1 })).toBeVisible();
        await page.waitForLoadState("networkidle");
        await expect(page.locator(".animate-pulse")).toHaveCount(0);
        await page.evaluate(() => document.fonts.ready);
        for (const [problem, where] of await problems(page, width)) {
          found.set(`${name} at ${String(width)}px: ${problem}`, where);
        }
      });
    }
  }

  const unexpected = [...found].filter(([key]) => !knownFailures.has(key));
  expect
    .soft(
      unexpected.map(([key, where]) => `${key} (${where})`),
      "Problems that aren't in knownFailures: fix them. Add one to the list only for a page a later slice of ui-review-at-scale.md fixes.",
    )
    .toEqual([]);
  const fixed = [...knownFailures.keys()].filter((key) => !found.has(key));
  expect
    .soft(fixed, "These pass now: remove them from knownFailures, which only shrinks.")
    .toEqual([]);
});
