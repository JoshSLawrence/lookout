import { expect, test, type Page } from "@playwright/test";

import type { AuditEntry, AuditObject } from "../src/api/client";

import {
  allowUnregisteredVaults,
  createOrganization,
  createTeam,
  csrf,
  entraTenantFleet,
  fakeContosoCustomers,
  registerFakeContoso,
  requireScreenshotBrowser,
  signIn,
  unique,
} from "./helpers";

// The key pages look as they did, at 1280px and 390px in both themes. These
// run in the visual project, whose browser is in the pinned Playwright
// container, so the baselines match on every machine; `mise run
// test:e2e:update-snapshots` re-renders them there.
//
// What a screenshot shows has to be the same on every run. So the
// Organization, its Team and its Entra tenant have fixed names, and the
// tenant a fixed ID, from which the fake Graph derives its app
// registrations' IDs; the browser's clock is fixed, so "Expires in 6 days"
// stays 6; the API's sync lag is fixed; and the dates, which differ on every
// run, show as fixed text.

const widths = [
  { width: 1280, height: 900 },
  { width: 390, height: 844 },
];
const themes = ["light", "dark"] as const;
const day = 24 * 60 * 60 * 1000;

// A copy of fake Contoso. An Entra tenant belongs to one Organization at a
// time, so each run frees it from the last run's Organization first.
const tenantId = "7d0c5a1e-3b9f-4c2d-8e6a-1f4b2c3d4e5f";
// A copy of fake Contoso Customers, which has no delta queries, so it has list
// syncs. It's in an Organization of its own, so the other pages show Contoso
// alone.
const listTenantId = "7d0c5a1e-3b9f-4c2d-8e6a-1f4b2c3d4e60";
// What every date shows as.
const fixedDates: Record<string, string> = {
  both: "Nov 17, 2026, 9:41 AM",
  date: "Nov 17, 2026",
  time: "9:41 AM",
};
// What the stack's public base URL shows as: the default one.
const fixedOrigin = "http://localhost:8080";
// Organizations created for these tests have slugs starting with this.
const slugPrefix = "visual-";

interface Me {
  csrfToken: string;
  organizations: { slug: string; role: string }[];
}

/** Removes the tenants from any earlier run's Organizations, through the API. */
async function freeTenant(page: Page) {
  const me = (await (await page.request.get("/api/v1/me")).json()) as Me;
  for (const org of me.organizations) {
    if (org.role !== "admin" || !org.slug.startsWith(slugPrefix)) continue;
    for (const id of [tenantId, listTenantId]) {
      const res = await page.request.get(`/api/v1/orgs/${org.slug}/entra-tenants/${id}`);
      if (!res.ok()) continue;
      const { displayName } = (await res.json()) as { displayName: string };
      const removed = await page.request.delete(
        `/api/v1/orgs/${org.slug}/entra-tenants/${id}?confirm=${encodeURIComponent(displayName)}`,
        { headers: { "X-Lookout-CSRF": me.csrfToken } },
      );
      expect(removed.status()).toBe(204);
    }
  }
}

/**
 * Creates an Organization, named name, with a slug of the run's own, as the
 * Platform operator, and opens it. Returns its slug.
 */
async function createVisualOrganization(page: Page, name: string, prefix: string) {
  const slug = `${slugPrefix}${unique(prefix).suffix}`;
  await createOrganization(page, { name, slug });
  return slug;
}

interface SelfRotationState {
  status: string;
  expiryStatus: string;
  clientSecretKeyId: string | null;
  expiresAt: string | null;
  problem: string | null;
}

/** What an app registration's page shows, as far as its Rotation bindings go. */
interface BoundDetail {
  appRegistration: {
    id: string;
    management: string;
    unmanagedClientSecrets: number;
    clientSecrets: {
      id: string;
      keyId: string;
      displayName: string | null;
      hint: string | null;
      startAt: string | null;
      endAt: string | null;
      cleanupAt: string | null;
      managed: boolean;
      superseded: boolean;
      orphaned: boolean;
    }[];
  };
  bindings: unknown[];
}

/** A client secret that a Rotation binding manages, for the screenshots. */
function managedSecret(
  s: Pick<
    BoundDetail["appRegistration"]["clientSecrets"][number],
    "id" | "keyId" | "displayName" | "hint" | "endAt"
  >,
  addedAt: string,
  supersededAt: string | null,
) {
  return {
    keyId: s.keyId,
    clientSecretId: s.id,
    displayName: s.displayName,
    hint: s.hint,
    endAt: s.endAt,
    cleanupAt: supersededAt && s.endAt,
    addedAt,
    supersededAt,
    cleanupQueued: false,
    cleanupError: null,
    interruptedRotation: false,
  };
}

/** A Rotation binding, as the API returns it, for the screenshots. */
function rotationBinding(overrides: object) {
  return {
    id: "4b3a2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c1d",
    registeredVault: null,
    vaultUri: "https://contoso-payments.vault.azure.net/",
    overrides: {},
    effective: {
      lifetimeDays: 180,
      rotationThresholdDays: 30,
      headsUpOffsetDays: 40,
      deletionWarningOffsetDays: 15,
      gracePeriodDays: 0,
    },
    invalidReason: null,
    sources: {
      lifetimeDays: { days: 180, source: "organization", lockedBy: null },
      rotationThresholdDays: { days: 30, source: "organization", lockedBy: null },
      headsUpOffsetDays: { days: 40, source: "organization", lockedBy: null },
      deletionWarningOffsetDays: { days: 15, source: "organization", lockedBy: null },
      gracePeriodDays: { days: 0, source: "organization", lockedBy: null },
    },
    extraRecipients: [],
    blockedExtraRecipients: [],
    state: "active",
    failingSince: null,
    brokenAt: null,
    pausedAt: null,
    consecutiveFailures: 0,
    lastError: null,
    rotationQueued: false,
    rotation: null,
    note: { body: "", version: 0, updatedAt: null, updatedBy: null },
    warning: null,
    ...overrides,
  };
}

/** A connection's client secret, as the worker finds it when it checks. */
interface ConnectionSecret {
  keyId: string;
  endAt: string;
}

/**
 * Shows a connection's self-rotation as the worker leaves it once it has
 * checked it after the first sync: scheduled, with its client secret's key
 * ID and expiry. What the screenshots catch varies from run to run: the
 * worker may not have checked it yet (pending), since it looks once the
 * first sync finishes, and the scheduler only once a minute.
 */
function settle(sr: SelfRotationState | null | undefined, secret: ConnectionSecret) {
  if (!sr) return;
  sr.status = "scheduled";
  sr.problem = null;
  sr.expiryStatus = "known";
  sr.clientSecretKeyId = secret.keyId;
  sr.expiresAt = secret.endAt;
}

/** A Registered vault, as the API returns it, for the Key Vaults screenshots. */
function registeredVault(overrides: object) {
  return {
    id: "1a2b3c4d-0000-4000-8000-000000000001",
    version: 0,
    name: "Payments production",
    vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
    connection: {
      kind: "entra",
      id: tenantId,
      entraTenantId: tenantId,
      displayName: "Contoso workforce",
      clientId: "5a1e9c77-20b3-4d18-b6f2-000000000007",
    },
    sharing: { allTeams: false, teams: [vaultTeam(1, "Payments"), vaultTeam(2, "Platform")] },
    bindingCount: 41,
    failingBindingCount: 1,
    unregisteredBindingCount: 2,
    health: "healthy",
    failingSince: null as string | null,
    lastTest: {
      ok: true,
      problem: null,
      message: "Lookout reached the vault and may read it. Only a rotation proves it may write.",
      testedAt: "2026-11-23T09:12:00Z",
    },
    lastWrittenAt: "2026-11-22T02:00:00Z",
    createdAt: "2026-11-20T09:00:00Z",
    ...overrides,
  };
}

/** What Lookout knows of a vault it can't reach. */
const vaultUnreachable = {
  health: "failing",
  failingSince: "2026-11-22T21:40:00Z",
  lastTest: {
    ok: false,
    problem: "unreachable",
    message:
      "Lookout can't reach this vault. Check DNS and private endpoint line-of-sight from Lookout to the vault, or whether the vault still exists: a deleted vault's name no longer resolves. Then try again.",
    testedAt: "2026-11-23T09:12:00Z",
  },
};

function vaultTeam(n: number, name: string) {
  return { id: `2b3c4d5e-0000-4000-8000-00000000000${String(n)}`, name };
}

/** A Rotation binding that writes to the vault, as its page lists it. */
function vaultBinding(n: number, name: string, team: string, overrides: object = {}) {
  return {
    id: `3c4d5e6f-0000-4000-8000-00000000000${String(n)}`,
    appRegistrationId: `4d5e6f70-0000-4000-8000-00000000000${String(n)}`,
    appRegistrationName: name,
    entraTenantId: tenantId,
    entraTenantName: "Contoso workforce",
    teamId: `2b3c4d5e-0000-4000-8000-00000000000${String(team.length)}`,
    teamName: team,
    keyVaultSecretName: `${name}-client-secret`,
    state: "active",
    failingSince: null,
    consecutiveFailures: 0,
    rotationQueued: false,
    rotation: null,
    effective: {
      lifetimeDays: 180,
      rotationThresholdDays: 30,
      headsUpOffsetDays: 40,
      deletionWarningOffsetDays: 15,
      gracePeriodDays: 0,
    },
    currentClientSecret: managedSecret(
      {
        id: `5d6e7f80-0000-4000-8000-00000000000${String(n)}`,
        keyId: `6e7f8091-0000-4000-8000-00000000000${String(n)}`,
        displayName: `Lookout: ${name}-client-secret`,
        hint: "Q8x",
        endAt: "2099-04-02T09:00:00Z",
      },
      "2026-11-17T09:00:00Z",
      null,
    ),
    registered: true,
    ...overrides,
  };
}

/** What reaches vaults with a connection: these Registered vaults, and their bindings. */
function vaultUses(names: string[], vaultBindingCount: number) {
  return {
    vaults: names.map((name, i) => ({
      id: `1a2b3c4d-0000-4000-8000-00000000000${String(i + 1)}`,
      name,
    })),
    vaultBindingCount,
    unregisteredVaults: false,
    unregisteredBindingCount: 0,
  };
}

/**
 * Vault writer, a Key Vault connection that's failing, with a superseded
 * client secret, as the API returns it. How many days until each client
 * secret expires is on the page, so it's always the same.
 */
function vaultWriter() {
  return {
    id: "3c4d5e6f-0000-4000-8000-000000000001",
    version: 1,
    displayName: "Vault writer",
    tenantId: "8f2c1e0a-5b7d-4c3e-9a1f-000000000001",
    entraTenantName: "Contoso workforce",
    clientId: "3d9a7b62-11c4-4f0e-8a55-000000000042",
    clientSecretSetAt: "2026-11-20T09:00:00Z",
    clientSecretUnreadable: null,
    selfRotation: {
      enabled: true,
      status: "scheduled",
      expiryStatus: "known",
      clientSecretKeyId: "7c8d9e0f-0000-4000-8000-000000000002",
      expiresAt: fromNow(263),
      lastRotatedAt: "2026-11-21T09:00:00Z",
      lastAttemptAt: "2026-11-21T09:00:00Z",
      consecutiveFailures: 0,
      failingSince: null,
      problem: null as string | null,
      lastError: null,
      supersededClientSecrets: [
        { keyId: "7c8d9e0f-0000-4000-8000-000000000001", expiresAt: fromNow(26) },
      ],
    },
    uses: vaultUses(["Storefront sign-in"], 12),
    health: "failing",
    failingSince: "2026-11-22T21:40:00Z" as string | null,
    lastTest: {
      ok: false,
      problem: "invalid_secret",
      message:
        "Entra rejected the client secret. Check that you copied the client secret's value, not its ID, and that it belongs to this client ID, then save it again.",
      testedAt: "2026-11-23T09:12:00Z",
    } as object | null,
    createdAt: "2026-11-20T09:00:00Z",
  };
}

// The audit entries the audit log and a Team's Activity show: fixed, as the
// real ones depend on which tests ran before. A sentence with three links
// and Who as a fourth, a long Key Vault secret name, Lookout, which is never
// a link, and someone no longer a member, whose name is plain.
const auditIds = {
  avery: "a0a0a0a0-0000-4000-8000-000000000001",
  jordan: "a0a0a0a0-0000-4000-8000-000000000002",
  sam: "a0a0a0a0-0000-4000-8000-000000000003",
  vault: "b0b0b0b0-0000-4000-8000-000000000001",
  writer: "c0c0c0c0-0000-4000-8000-000000000001",
  spare: "c0c0c0c0-0000-4000-8000-000000000002",
  app: "d0d0d0d0-0000-4000-8000-000000000001",
  binding: "e0e0e0e0-0000-4000-8000-000000000001",
};

/** The audit entries, about teamId, the visual Organization's Payments Team. */
function auditEntries(teamId: string): { entries: AuditEntry[]; objects: AuditObject[] } {
  const base = {
    at: "2026-11-17T09:41:00Z",
    organizationId: null,
    appRegistrationId: null,
    teamId: null,
    entraTenantId: null,
  };
  const avery = {
    actor: {
      type: "account" as const,
      account: { id: auditIds.avery, displayName: "Avery Operator" },
    },
    actingRole: "organization_admin" as const,
  };
  const lookout = {
    actor: { type: "system" as const, account: null },
    actingRole: "system" as const,
  };
  const app = { appRegistration: "Contoso Payroll API", appRegistrationId: auditIds.app };
  const entries: AuditEntry[] = [
    {
      ...base,
      ...avery,
      id: "6",
      action: "key_vault.connection_changed",
      target: { type: "key_vault", id: auditIds.vault },
      details: {
        name: "Payments production",
        vaultUri: "https://contoso-payments.vault.azure.net/",
        changes: {
          connection: { from: "Spare writer", to: "Vault writer" },
          connectionKind: { from: "key_vault", to: "key_vault" },
          keyVaultConnectionId: { from: auditIds.spare, to: auditIds.writer },
        },
      },
    },
    {
      ...base,
      ...lookout,
      id: "5",
      action: "rotation_binding.rotation_failed",
      target: { type: "rotation_binding", id: auditIds.binding },
      appRegistrationId: auditIds.app,
      teamId,
      details: {
        ...app,
        keyVaultSecretName: "contoso-payroll-api-client-secret-production",
        graphStatus: 403,
        graphCode: "Authorization_RequestDenied",
      },
    },
    {
      ...base,
      ...avery,
      id: "4",
      action: "team.member_added",
      target: { type: "account", id: auditIds.sam },
      teamId,
      details: {
        team: "Payments",
        accountId: auditIds.sam,
        displayName: "Sam Lee",
        role: "member",
      },
    },
    {
      ...base,
      actor: { type: "account", account: { id: auditIds.jordan, displayName: "Jordan Blake" } },
      actingRole: "team_owner",
      id: "3",
      action: "app_registration.claimed",
      target: { type: "app_registration", id: auditIds.app },
      appRegistrationId: auditIds.app,
      teamId,
      details: { ...app, team: "Payments", method: "entra_owner" },
    },
    {
      ...base,
      ...lookout,
      id: "2",
      action: "rotation_binding.rotated",
      target: { type: "rotation_binding", id: auditIds.binding },
      appRegistrationId: auditIds.app,
      teamId,
      details: { ...app, keyVaultSecretName: "contoso-payroll-api-client-secret-production" },
    },
  ];
  const objects: AuditObject[] = [
    { type: "account", id: auditIds.avery },
    { type: "account", id: auditIds.sam },
    { type: "key_vault", id: auditIds.vault },
    { type: "key_vault_connection", id: auditIds.writer },
    { type: "key_vault_connection", id: auditIds.spare },
    { type: "app_registration", id: auditIds.app },
    { type: "rotation_binding", id: auditIds.binding },
    { type: "team", id: teamId },
  ];
  return { entries, objects };
}

let sample: {
  /**
   * The browser's clock, which is fixed: six hours into the day the fake
   * Graph dated the tenant's credentials from, so each "Expires in" rounds
   * the same way on every run. Dates made up here count from it (fromNow),
   * never from the runner's clock.
   */
  now: number;
  /** The connection's own client secret. */
  connectionSecret: ConnectionSecret;
  masterList: string;
  appRegistration: string;
  team: string;
  defaults: string;
  entraTenants: string;
  entraTenant: string;
  listSyncTenant: string;
  keyVaults: string;
  audit: string;
};

/** The time days after the browser's fixed clock, as the API writes it. */
function fromNow(days: number) {
  return new Date(sample.now + days * day).toISOString();
}

/** What these tests fix of an Entra tenant the API answers with. */
interface FixedTenant {
  sync: { lagSeconds: number | null; inProgress: boolean };
  selfRotation: SelfRotationState | null;
}

/**
 * Fixes how long ago the worker last synced the tenant, which the API works
 * out, and that no sync is in progress; and shows its connection's
 * self-rotation as checked, which the worker gets to as soon as the first
 * sync finishes.
 */
function fixTenant(tenant: FixedTenant) {
  tenant.sync.lagSeconds = 12;
  tenant.sync.inProgress = false;
  settle(tenant.selfRotation, sample.connectionSecret);
}

test.describe("the key pages", { tag: "@visual" }, () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    requireScreenshotBrowser(testInfo);
    testInfo.setTimeout(120_000);
    const page = await browser.newPage();
    await signIn(page, /Avery Operator/);
    await freeTenant(page);

    // Named Contoso, as every run's is; its slug is the run's own.
    const slug = await createVisualOrganization(page, "Contoso", "Visual");

    // The binding pictured is on a vault URI that isn't registered.
    await allowUnregisteredVaults(page, slug);
    const team = await createTeam(page, "Payments");
    await registerFakeContoso(page, { tenantId, displayName: "Contoso" });

    // Payments claims one, so the master list and the Team show a claim.
    const row = page.getByRole("row", { name: /Contoso Payroll API/ });
    await row.getByRole("button", { name: "Claim Contoso Payroll API" }).click();
    await page
      .getByRole("dialog", { name: "Claim the app registration Contoso Payroll API" })
      .getByRole("button", { name: "Claim for this Team" })
      .click();
    await expect(row.getByRole("button", { name: "Release Contoso Payroll API" })).toBeVisible();
    await row.getByRole("link", { name: "Contoso Payroll API", exact: true }).click();
    await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
    const appRegistration = new URL(page.url()).pathname;

    // The fake Graph dates a tenant's credentials from midnight UTC on the
    // day it first sees the tenant, which may be an earlier run's: its
    // payroll-prod client secret expires 20 days after.
    const detail = (await (
      await page.request.get(`/api/v1${appRegistration.replace(/^\/o\//, "/orgs/")}`)
    ).json()) as {
      appRegistration: { clientSecrets: { displayName: string | null; endAt: string | null }[] };
    };
    const prod = detail.appRegistration.clientSecrets.find((s) => s.displayName === "payroll-prod");
    if (!prod?.endAt) throw new Error("Contoso Payroll API has no payroll-prod client secret");
    const now = new Date(prod.endAt).getTime() - 20 * day + 6 * 60 * 60 * 1000;

    // The connection's own client secret, which the worker records when it
    // checks the connection's self-rotation (settle).
    const list = (await (
      await page.request.get(`/api/v1/orgs/${slug}/app-registrations`)
    ).json()) as {
      appRegistrations: {
        selfRotation: SelfRotationState | null;
        clientSecrets: ConnectionSecret[];
      }[];
    };
    const connectionSecret = list.appRegistrations.find((a) => a.selfRotation !== null)
      ?.clientSecrets[0];
    if (!connectionSecret) throw new Error("Contoso's connection has no client secret");

    // The tenant with list syncs, in an Organization of its own, once its
    // first sync, a list sync, has passed.
    const listSlug = await createVisualOrganization(page, "Contoso Customers", "Visual list");
    const registered = await page.request.post(`/api/v1/orgs/${listSlug}/entra-tenants`, {
      headers: await csrf(page),
      data: { tenantId: listTenantId, displayName: "Contoso Customers", ...fakeContosoCustomers },
    });
    expect(registered.status()).toBe(201);
    await expect
      .poll(
        async () => {
          const got = await page.request.get(
            `/api/v1/orgs/${listSlug}/entra-tenants/${listTenantId}`,
          );
          return ((await got.json()) as { sync: { mode: string; lastSucceededAt: string | null } })
            .sync;
        },
        { timeout: 45_000 },
      )
      .toMatchObject({ mode: "list", lastSucceededAt: expect.any(String) });

    const base = `/o/${slug}`;
    sample = {
      now,
      connectionSecret,
      masterList: `${base}/app-registrations`,
      appRegistration,
      team,
      defaults: `${base}/defaults`,
      entraTenants: `${base}/entra-tenants`,
      entraTenant: `${base}/entra-tenants/${tenantId}`,
      listSyncTenant: `/o/${listSlug}/entra-tenants/${listTenantId}`,
      keyVaults: `${base}/key-vaults`,
      audit: `${base}/audit`,
    };
    await page.close();
  });

  test.beforeEach(async ({ page }) => {
    await page.clock.setFixedTime(sample.now);
    // How long ago the worker last synced, which the API works out, is the
    // same on every run too, and no sync is in progress.
    // And the connection's self-rotation shows as checked, which the
    // worker gets to as soon as the first sync finishes.
    await page.route("**/api/v1/orgs/*/entra-tenants", async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as { entraTenants: FixedTenant[] };
      for (const tenant of body.entraTenants) fixTenant(tenant);
      await route.fulfill({ response, json: body });
    });
    // And so is one Entra tenant's, on its page.
    await page.route("**/api/v1/orgs/*/entra-tenants/*", async (route) => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch();
      const body = (await response.json()) as FixedTenant;
      fixTenant(body);
      await route.fulfill({ response, json: body });
    });
    await page.route(
      // The API's list, not the page of the same path.
      (url) =>
        url.pathname.startsWith("/api/v1/orgs/") && url.pathname.endsWith("/app-registrations"),
      async (route) => {
        const response = await route.fetch();
        const body = (await response.json()) as {
          appRegistrations: { selfRotation: SelfRotationState | null }[];
        };
        for (const app of body.appRegistrations) {
          settle(app.selfRotation, sample.connectionSecret);
        }
        await route.fulfill({ response, json: body });
      },
    );
  });

  /**
   * Opens path at each width in each theme, waits until ready says it has
   * loaded, and compares a full-page screenshot with name's baselines.
   * check, if given, runs just before each screenshot, on the page as it's
   * taken, dates and all.
   */
  async function compare(
    page: Page,
    name: string,
    path: string,
    ready: () => Promise<void>,
    viewports = widths,
    check?: () => Promise<void>,
  ) {
    for (const colorScheme of themes) {
      for (const viewport of viewports) {
        await page.emulateMedia({ colorScheme });
        await page.setViewportSize(viewport);
        await page.goto(path);
        await ready();
        await page.waitForLoadState("networkidle");
        await page.evaluate(() => document.fonts.ready);
        await page.evaluate((dates) => {
          for (const time of document.querySelectorAll("time")) {
            time.textContent = dates[time.dataset.shows ?? "both"] ?? null;
          }
        }, fixedDates);
        // The stack's public base URL, which links such as an Entra
        // tenant's admin-consent link name, differs with each checkout's
        // port, so it shows as the default one.
        await page.evaluate((origin) => {
          const swaps = [
            [location.origin, origin],
            [encodeURIComponent(location.origin), encodeURIComponent(origin)],
          ];
          const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
          for (let node = walker.nextNode(); node; node = walker.nextNode()) {
            for (const [from, to] of swaps) {
              if (from && to) node.textContent = (node.textContent ?? "").replaceAll(from, to);
            }
          }
        }, fixedOrigin);
        await check?.();
        await expect
          .soft(page)
          .toHaveScreenshot(`${name}-${String(viewport.width)}-${colorScheme}.png`, {
            fullPage: true,
          });
      }
    }
  }

  /** Waits until the page's title, inside main, shows. */
  function title(page: Page, name: string | RegExp) {
    return () =>
      expect(page.getByRole("main").getByRole("heading", { name, level: 1 })).toBeVisible();
  }

  test("the sign-in page", async ({ page }) => {
    await compare(page, "sign-in", "/sign-in?signedOut=true", () =>
      expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible(),
    );
  });

  test.describe("signed in", () => {
    test.beforeEach(async ({ page }) => {
      await signIn(page, /Avery Operator/);
    });

    test("the master list", async ({ page }) => {
      await compare(page, "master-list", sample.masterList, async () => {
        await expect(page.getByRole("status")).toHaveText("6 app registrations");
        // The Entra tenant filter sizes to its options, which load on
        // their own. The Team filter lists no Teams: one is found by
        // searching under More filters (#108).
        await expect(
          page.getByRole("combobox", { name: "Entra tenant" }).getByRole("option"),
        ).toHaveText(["Any Entra tenant", "Contoso"]);
        await expect(page.getByRole("combobox", { name: "Team" }).getByRole("option")).toHaveText([
          "Any Team",
          "Unclaimed",
          "Claimed by any Team",
        ]);
      });
    });

    test("the master list, with Rotation bindings", async ({ page }) => {
      const counts: Record<string, { total: number; needingAttention: number; rotating: number }> =
        {
          "Contoso Payroll API": { total: 6, needingAttention: 3, rotating: 1 },
          "Contoso HR Portal": { total: 1, needingAttention: 0, rotating: 0 },
        };
      await page.route(
        (url) =>
          url.pathname.startsWith("/api/v1/orgs/") && url.pathname.endsWith("/app-registrations"),
        async (route) => {
          const response = await route.fetch();
          const body = (await response.json()) as {
            appRegistrations: {
              displayName: string;
              teamId: string | null;
              teamName: string | null;
              managed: boolean;
              management: string;
              unmanagedClientSecrets: number;
              rotationBindings: object;
              selfRotation: SelfRotationState | null;
            }[];
          };
          // The Team that claims Payroll API claims HR Portal, whose one
          // client secret is bound, so it's Managed, and Data Export too,
          // which has no binding, so its one client secret makes it
          // Partially managed.
          const payroll = body.appRegistrations.find(
            (a) => a.displayName === "Contoso Payroll API",
          );
          for (const app of body.appRegistrations) {
            settle(app.selfRotation, sample.connectionSecret);
            app.rotationBindings = counts[app.displayName] ?? app.rotationBindings;
            if (/HR Portal|Data Export/.test(app.displayName)) {
              app.teamId = payroll?.teamId ?? null;
              app.teamName = payroll?.teamName ?? null;
              app.managed = true;
              const bound = app.displayName.includes("HR Portal");
              app.management = bound ? "managed" : "partially_managed";
              app.unmanagedClientSecrets = bound ? 0 : 1;
            }
          }
          await route.fulfill({ response, json: body });
        },
      );
      await compare(page, "master-list-bindings", sample.masterList, async () => {
        await expect(page.getByText("6 Rotation bindings · 1 rotating")).toBeVisible();
        await expect(
          page.getByRole("combobox", { name: "Entra tenant" }).getByRole("option"),
        ).toHaveText(["Any Entra tenant", "Contoso"]);
      });
    });

    test("an app registration", async ({ page }) => {
      await compare(
        page,
        "app-registration",
        sample.appRegistration,
        title(page, "Contoso Payroll API"),
      );
    });

    test.describe("with a Rotation binding", () => {
      // A real binding rotates to a client secret with a new key ID, hint
      // and name on every run, so the page shows this one instead: bound to
      // a Key Vault secret with a long name, payroll-prod superseded by a
      // current client secret valid for 180 days, and payroll-old left
      // unmanaged.
      const kvName = "contoso-payroll-api-production-client-secret";

      /** Has the page show it, with what more returns after it. */
      async function bindIt(page: Page, more: () => object[] = () => []) {
        const api = `/api/v1${sample.appRegistration.replace(/^\/o\//, "/orgs/")}`;
        await page.route(
          (url) => url.pathname === api,
          async (route) => {
            const response = await route.fetch();
            const body = (await response.json()) as BoundDetail;
            const app = body.appRegistration;
            const prod = app.clientSecrets.find((s) => s.displayName === "payroll-prod");
            if (!prod) throw new Error("Contoso Payroll API has no payroll-prod client secret");
            const current = {
              id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e60",
              keyId: "6a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
              displayName: `Lookout: ${kvName} 2026-11-17 · 6a1b2c3d`,
              hint: "Q8x",
              startAt: fromNow(0),
              endAt: fromNow(180),
              cleanupAt: null,
            };
            prod.managed = true;
            prod.superseded = true;
            prod.cleanupAt = prod.endAt;
            // Bound, it's Managed: payroll-old, unmanaged, has expired.
            app.management = "managed";
            app.unmanagedClientSecrets = 0;
            app.clientSecrets.push({
              ...current,
              managed: true,
              superseded: false,
              orphaned: false,
            });
            const addedAt = fromNow(-1);
            const binding = rotationBinding({
              appRegistrationId: app.id,
              keyVaultSecretName: kvName,
              lastAttemptAt: current.startAt,
              lastRotatedAt: current.startAt,
              currentClientSecret: managedSecret(current, addedAt, null),
              supersededClientSecrets: [managedSecret(prod, addedAt, current.startAt)],
              createdAt: addedAt,
              updatedAt: current.startAt,
            });
            body.bindings = [binding, ...more().map((over) => ({ ...binding, ...over }))];
            await route.fulfill({ response, json: body });
          },
        );
      }

      /** Waits until the page shows the binding's row. */
      const ready = (page: Page) => async () => {
        await title(page, "Contoso Payroll API")();
        await expect(
          page.getByRole("row", { name: kvName }).getByRole("button", {
            name: `More actions for contoso-payments.vault.azure.net / ${kvName}`,
          }),
        ).toBeVisible();
      };

      test("an app registration", async ({ page }) => {
        await bindIt(page);
        await compare(page, "app-registration-binding", sample.appRegistration, ready(page));
      });

      test("an app registration with several, one a link names", async ({ page }) => {
        // One in each state, and one on a vault that's failing its checks.
        const vault = registeredVault({ ...vaultUnreachable, name: "Storefront sign-in" });
        await page.route(
          (url) => url.pathname.startsWith("/api/") && url.pathname.endsWith("/key-vaults"),
          (route) =>
            route.fulfill({
              json: route.request().url().includes("/teams/")
                ? {
                    vaults: [
                      { id: vault.id, name: vault.name, vaultUri: vault.vaultUri, allTeams: true },
                    ],
                    unregisteredVaultsAllowed: true,
                  }
                : { vaults: [vault] },
            }),
        );
        const id = (n: number) => `4b3a2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c${String(20 + n)}`;
        const onVault = { registeredVault: { id: vault.id, name: vault.name } };
        await bindIt(page, () => {
          const current = (days: number) => ({
            currentClientSecret: managedSecret(
              {
                id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e62",
                keyId: "8a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
                displayName: "Lookout",
                hint: "b7T",
                endAt: fromNow(days),
              },
              fromNow(-100),
              null,
            ),
          });
          return [
            {
              id: id(1),
              keyVaultSecretName: "payroll-reporting-client-secret",
              rotationQueued: true,
              rotation: {
                startedAt: fromNow(0),
                createdAt: fromNow(0),
                writesAt: fromNow(0.008),
                writeNow: null,
              },
              ...current(29),
            },
            {
              id: id(2),
              keyVaultSecretName: "payroll-ledger-sync-client-secret",
              state: "failing",
              consecutiveFailures: 5,
              failingSince: fromNow(-3),
              ...current(9),
            },
            {
              id: id(3),
              keyVaultSecretName: "payroll-archive-client-secret",
              state: "paused",
              pausedAt: fromNow(-5),
            },
            { id: id(4), keyVaultSecretName: "payroll-sso-client-secret", ...onVault },
            {
              id: id(5),
              keyVaultSecretName: "payroll-webhook-client-secret",
              state: "broken",
              brokenAt: fromNow(-2),
              currentClientSecret: null,
            },
            {
              id: id(6),
              keyVaultSecretName:
                "contoso-payroll-api-production-eu-west-batch-processing-client-secret",
              rotationQueued: true,
            },
          ];
        });
        await compare(
          page,
          "app-registration-bindings",
          `${sample.appRegistration}?binding=${id(4)}`,
          async () => {
            await ready(page)();
            await expect(page.getByText("1 writes to a vault that’s failing")).toBeVisible();
            // Unregistered vaults are allowed here, so the vault's line
            // names its host, in mono, and there's no Pill (the owner's
            // option C, #398).
            const row = page.getByRole("row", { name: kvName });
            await expect(
              row.getByText("contoso-payments.vault.azure.net", { exact: true }),
            ).toHaveClass(/\bfont-mono\b/);
            await expect(row.getByText("Unregistered vault")).toHaveCount(0);
            // It scrolled to the one the link names, under the sticky top bar.
            await expect(page).not.toHaveURL(/binding=/);
            await page.evaluate(() => {
              window.scrollTo(0, 0);
            });
          },
        );
      });

      test("an app registration's client secrets", async ({ page }) => {
        await bindIt(page);
        await compare(
          page,
          "app-registration-client-secrets",
          `${sample.appRegistration}?tab=client-secrets`,
          async () => {
            await title(page, "Contoso Payroll API")();
            await expect(
              page
                .getByRole("table", { name: "Client secrets of Contoso Payroll API" })
                .getByRole("button", {
                  name: `Clean up payroll-prod of contoso-payments.vault.azure.net / ${kvName}`,
                }),
            ).toBeVisible();
          },
        );
      });

      test("an app registration's details", async ({ page }) => {
        await bindIt(page);
        await compare(
          page,
          "app-registration-details",
          `${sample.appRegistration}?tab=details`,
          async () => {
            await title(page, "Contoso Payroll API")();
            await expect(page.getByText("Application (client) ID")).toBeVisible();
          },
        );
      });
    });

    test("a Rotation binding's page", async ({ page }) => {
      // Rotating, with Write now, and one client secret superseded before: a
      // real one's client secrets differ on every run, as above.
      const kvName = "contoso-payroll-reporting-client-secret";
      const vault = registeredVault({});
      const path = `${sample.appRegistration}/bindings/4b3a2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c1d`;
      const api = `/api/v1${path.replace(/^\/o\//, "/orgs/")}`;
      const current = {
        id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e60",
        keyId: "6a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
        displayName: `Lookout: ${kvName} 2026-06-28 · 6a1b2c3d`,
        hint: "b7T",
        endAt: fromNow(29),
      };
      // Its app registration says when it was created, for its line, on which
      // today is a day past its rotation.
      await page.route(
        (url) => url.pathname === `/api/v1${sample.appRegistration.replace(/^\/o\//, "/orgs/")}`,
        async (route) => {
          const response = await route.fetch();
          const body = (await response.json()) as BoundDetail;
          body.appRegistration.clientSecrets.push({
            ...current,
            startAt: fromNow(-151),
            cleanupAt: null,
            managed: true,
            superseded: false,
            orphaned: false,
          });
          await route.fulfill({ response, json: body });
        },
      );
      await page.route(
        (url) => url.pathname === api,
        (route) =>
          route.fulfill({
            json: rotationBinding({
              appRegistrationId: sample.appRegistration.split("/").at(-1),
              registeredVault: { id: vault.id, name: vault.name },
              vaultUri: vault.vaultUri,
              keyVaultSecretName: kvName,
              extraRecipients: ["payroll-oncall@contoso.example", "vendor@fabrikam.example"],
              blockedExtraRecipients: ["vendor@fabrikam.example"],
              rotationQueued: true,
              rotation: {
                startedAt: fromNow(0),
                createdAt: fromNow(0),
                writesAt: fromNow(0.008),
                writeNow: null,
              },
              lastAttemptAt: fromNow(-150),
              lastRotatedAt: fromNow(-150),
              currentClientSecret: managedSecret(current, fromNow(-150), null),
              supersededClientSecrets: [
                managedSecret(
                  {
                    id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e61",
                    keyId: "7a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
                    displayName: "payroll-reporting",
                    hint: "Kp9",
                    endAt: fromNow(8),
                  },
                  fromNow(-300),
                  fromNow(-150),
                ),
              ],
              note: {
                body: "Read at startup by the payroll reporting job.",
                version: 1,
                updatedAt: fromNow(-30),
                updatedBy: { id: vault.id, displayName: "Avery Operator" },
              },
              createdAt: fromNow(-300),
              updatedAt: fromNow(0),
            }),
          }),
      );
      await page.route(
        (url) => url.pathname.endsWith(`/key-vaults/${vault.id}`),
        (route) => route.fulfill({ json: { vault, teamBindings: [], teamDefaults: [] } }),
      );
      await compare(page, "binding-page", path, async () => {
        // The title, under the line that names its vault.
        await title(page, new RegExp(` ${kvName}$`))();
        await expect(
          page.getByRole("button", { name: `Write now to ${vault.name} / ${kvName}` }),
        ).toBeVisible();
        await expect(page.getByText("Healthy", { exact: true })).toBeVisible();
        await expect(page.getByText("Today", { exact: true })).toBeVisible();
      });
    });

    test("a Rotation binding's page with a client secret an interrupted rotation left", async ({
      page,
    }) => {
      // Idle, with two superseded client secrets: the one an interrupted
      // rotation left, marked and with no restart hint, and the one the
      // rotation after it really replaced, which keeps its hint (#272).
      const kvName = "contoso-payroll-reporting-client-secret";
      const path = `${sample.appRegistration}/bindings/4b3a2c1d-0e9f-4a8b-9c7d-6e5f4a3b2c1d`;
      const api = `/api/v1${path.replace(/^\/o\//, "/orgs/")}`;
      const leftName = `Lookout: ${kvName} 2026-06-28 · 8a1b2c3d`;
      const left = {
        ...managedSecret(
          {
            id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e62",
            keyId: "8a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
            displayName: leftName,
            hint: "m3P",
            endAt: fromNow(29),
          },
          fromNow(-150),
          fromNow(-150),
        ),
        interruptedRotation: true,
      };
      await page.route(
        (url) => url.pathname === api,
        (route) =>
          route.fulfill({
            json: rotationBinding({
              appRegistrationId: sample.appRegistration.split("/").at(-1),
              keyVaultSecretName: kvName,
              lastAttemptAt: fromNow(-150),
              lastRotatedAt: fromNow(-150),
              currentClientSecret: managedSecret(
                {
                  id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e60",
                  keyId: "6a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
                  displayName: `Lookout: ${kvName} 2026-06-28 · 6a1b2c3d`,
                  hint: "b7T",
                  endAt: fromNow(29),
                },
                fromNow(-150),
                null,
              ),
              supersededClientSecrets: [
                left,
                managedSecret(
                  {
                    id: "0d7e3c1a-5b2f-4c8d-9e6a-1f2b3c4d5e61",
                    keyId: "7a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d",
                    displayName: "payroll-reporting",
                    hint: "Kp9",
                    endAt: fromNow(8),
                  },
                  fromNow(-300),
                  fromNow(-150),
                ),
              ],
              createdAt: fromNow(-300),
              updatedAt: fromNow(-150),
            }),
          }),
      );
      const ready = async () => {
        // The title, under the line that names its vault.
        await title(page, new RegExp(` ${kvName}$`))();
        await expect(page.getByText("Interrupted rotation", { exact: true })).toBeVisible();
      };
      await compare(page, "binding-page-interrupted", path, ready);
      await compare(page, "binding-page-interrupted-cleanup", path, async () => {
        await ready();
        await page.getByRole("button", { name: `Clean up ${leftName}` }).click();
        await expect(
          page.getByRole("dialog", {
            name: `Delete the superseded client secret ${leftName}?`,
          }),
        ).toBeVisible();
      });
    });

    test("a Team", async ({ page }) => {
      await compare(page, "team", sample.team, title(page, "Payments"));
    });

    // The Overview's Your Teams, with a Team of a 100-character name, which
    // Avery owns, and one Avery is a Team member of (ui-review-at-scale.md
    // §5.5): headings that wrap and the role under the name at 1280px, and
    // a block for each Team at 390px. Avery shows as a plain member of the
    // Organization, so To decide is only on the Team she owns: a dash on the
    // other at 1280px, and no line in its block at 390px.
    test("the Overview's Your Teams", async ({ page }) => {
      const base = sample.defaults.replace(/\/defaults$/, "");
      const slug = base.split("/").at(-1) ?? "";
      const teamId = sample.team.split("/").at(-1) ?? "";
      const memberOf = "b0b0b0b0-0000-4000-8000-000000000001";
      const long =
        "Payments Enterprise Site Reliability and IoT Modernisation Working Group Integration Service EMEA";
      // The Organization, as a plain member sees it.
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}`,
        async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const response = await route.fetch();
          const body = (await response.json()) as { role: string };
          await route.fulfill({ response, json: { ...body, role: "member" } });
        },
      );
      // The Overview's own list of Avery's Teams, and no other request for
      // Teams, such as a count (countOnly), which has no rows.
      await page.route(
        (url) =>
          url.pathname === `/api/v1/orgs/${slug}/teams` &&
          url.searchParams.get("mine") === "true" &&
          url.searchParams.get("limit") === "10" &&
          url.searchParams.get("countOnly") !== "true",
        async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const response = await route.fetch();
          const body = (await response.json()) as {
            teams: { id: string; name: string; myRole: string | null; canManage: boolean }[];
            total: number;
          };
          const payments = body.teams.find((t) => t.id === teamId);
          // Unchanged without Payments, so the Data Platform check below
          // fails rather than the request.
          if (!payments) return route.fulfill({ response });
          body.teams = [
            {
              ...payments,
              id: memberOf,
              name: "Data Platform",
              myRole: "member",
              canManage: false,
            },
            { ...payments, name: long },
          ];
          body.total = 2;
          await route.fulfill({ response, json: body });
        },
      );
      // The Team Avery is a member of counts as Payments does.
      await page.route(
        (url) => url.pathname.startsWith("/api/") && url.search.includes(memberOf),
        (route) => route.continue({ url: route.request().url().replaceAll(memberOf, teamId) }),
      );
      const yourTeams = page
        .getByRole("main")
        .locator("section")
        .filter({ has: page.getByRole("heading", { name: "Your Teams", level: 2 }) });
      for (const colorScheme of themes) {
        for (const viewport of widths) {
          await page.emulateMedia({ colorScheme });
          await page.setViewportSize(viewport);
          await page.goto(base);
          // Only the route above lists Data Platform, on every load.
          await expect(
            yourTeams.getByRole("link", { name: "Data Platform", exact: true }),
          ).toBeVisible();
          await expect(yourTeams.getByRole("link", { name: long, exact: true })).toBeVisible();
          await page.waitForLoadState("networkidle");
          await expect(yourTeams.locator(".animate-pulse")).toHaveCount(0);
          // Off the rows, so none is tinted as under the pointer.
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(yourTeams)
            .toHaveScreenshot(`overview-your-teams-${String(viewport.width)}-${colorScheme}.png`);
        }
      }
    });

    // Requests, To decide, and Notifications' From your Teams, with long
    // names (ui-review-at-scale.md §5.4, §5.6): the Request column takes the
    // spare width, its name two lines over the kind's Pill and the Team;
    // Requested by is 170px, two lines; a Team's name is two lines, its
    // role's Pill under it.
    test("Requests and From your Teams, with long names", async ({ page }) => {
      const base = sample.defaults.replace(/\/defaults$/, "");
      const slug = base.split("/").at(-1) ?? "";
      const teamId = sample.team.split("/").at(-1) ?? "";
      const longTeam =
        "Payments Enterprise Site Reliability and IoT Modernisation Working Group Integration Service EMEA";
      const longApp =
        "Contoso Enterprise Resource Planning Integration Service for the Image Resizer Consolidation Programme (EU Data Boundary, Multi-region Active-Active Failover) Production";
      const longPerson =
        "Amara Meyer-Thompson (Contractor, Enterprise Identity and Access Management Platform Engineering, EMEA)";
      const at = "2026-11-17T09:41:00Z";
      const team = { id: teamId, name: longTeam };
      const pending = {
        status: "pending",
        createdAt: at,
        decidedAt: null,
        decidedBy: null,
        reason: null,
        automatic: false,
        canDecide: true,
        canCancel: false,
      };
      const requests = [
        {
          kind: "claim",
          claimRequest: {
            ...pending,
            id: "5e5e5e5e-0000-4000-8000-000000000001",
            appRegistration: {
              id: sample.appRegistration.split("/").at(-1),
              displayName: longApp,
              appId: "e1e1e1e1-0000-4000-8000-000000000001",
              entraTenantId: tenantId,
            },
            team,
            requestedBy: { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: longPerson },
            justification: "We run the nightly export.",
          },
        },
        {
          kind: "membership",
          membershipRequest: {
            ...pending,
            id: "6f6f6f6f-0000-4000-8000-000000000001",
            team: { id: teamId, name: "Payments" },
            requestedBy: { id: "a1a1a1a1-0000-4000-8000-000000000002", displayName: "Alex Chen" },
            message: "I run the payments batch.",
          },
        },
      ];
      // To decide's list and the counts, and nothing else of Requests'.
      await page.route(
        (url) =>
          url.pathname === `/api/v1/orgs/${slug}/requests` &&
          (url.searchParams.get("tab") ?? "decide") === "decide",
        (route) =>
          route.request().method() === "GET"
            ? route.fulfill({
                json: { requests, total: requests.length, nextCursor: null, closeMatches: false },
              })
            : route.fallback(),
      );
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}/requests/counts`,
        (route) =>
          route.request().method() === "GET"
            ? route.fulfill({ json: { toDecide: requests.length, yours: 0, teams: 0, decided: 0 } })
            : route.fallback(),
      );
      // From your Teams: Payments with the long name.
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}/team-email`,
        async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const response = await route.fetch();
          // An error answer goes to the page as it is.
          if (!response.ok()) return route.fulfill({ response });
          const body = (await response.json()) as {
            teams?: { team: { id: string; name: string } }[];
          };
          for (const t of body.teams ?? []) if (t.team.id === teamId) t.team.name = longTeam;
          await route.fulfill({ response, json: body });
        },
      );
      const toDecide = page.getByRole("table", { name: "Requests to decide" });
      const fromYourTeams = page.getByRole("region", { name: "From your Teams" });
      for (const colorScheme of themes) {
        for (const viewport of widths) {
          await page.emulateMedia({ colorScheme });
          await page.setViewportSize(viewport);
          await page.goto(`${base}/requests`);
          await expect(toDecide.getByRole("link", { name: longApp, exact: true })).toBeVisible();
          await expect(toDecide.getByText("Alex Chen").first()).toBeVisible();
          await page.waitForLoadState("networkidle");
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(toDecide)
            .toHaveScreenshot(`requests-to-decide-${String(viewport.width)}-${colorScheme}.png`);

          await page.goto(`${base}/notifications`);
          await expect(
            fromYourTeams.getByRole("link", { name: longTeam, exact: true }),
          ).toBeVisible();
          await page.waitForLoadState("networkidle");
          await expect(fromYourTeams.locator(".animate-pulse")).toHaveCount(0);
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(fromYourTeams)
            .toHaveScreenshot(`from-your-teams-${String(viewport.width)}-${colorScheme}.png`);
        }
      }
    });

    // admin-email.md slice 4: Notifications' As an Organization admin, a
    // group off; and the Email page's table of each admin's choices, a
    // block for each at 390px, with the counts a line under it.
    test("As an Organization admin, and the Organization admins' choices", async ({ page }) => {
      const base = sample.defaults.replace(/\/defaults$/, "");
      const slug = base.split("/").at(-1) ?? "";
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}/organization-admin-email/me`,
        (route) =>
          route.request().method() === "GET"
            ? route.fulfill({
                json: { receives: { routine: true, attention: false, claimRequests: true } },
              })
            : route.fallback(),
      );
      const me = { id: "", displayName: "Avery Operator" };
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}/organization-admin-email/choices`,
        async (route) => {
          const response = await route.fetch();
          // An error answer goes to the page as it is.
          if (!response.ok()) return route.fulfill({ response });
          const body = (await response.json()) as {
            choices: { account: { id: string; displayName: string } }[];
          };
          me.id = body.choices[0]?.account.id ?? "";
          await route.fulfill({
            response,
            json: {
              choices: [
                {
                  account: me,
                  receives: { routine: true, attention: false, claimRequests: true },
                },
                {
                  account: {
                    id: "b1b1b1b1-0000-4000-8000-000000000001",
                    displayName: "Blake Rivera",
                  },
                  receives: { routine: false, attention: false, claimRequests: false },
                },
                {
                  account: { id: "b1b1b1b1-0000-4000-8000-000000000002", displayName: "Casey Liu" },
                  receives: { routine: false, attention: true, claimRequests: false },
                },
              ],
              total: 3,
              nextCursor: null,
            },
          });
        },
      );
      await page.route(
        (url) => url.pathname === `/api/v1/orgs/${slug}/organization-admin-email`,
        async (route) => {
          if (route.request().method() !== "GET") return route.fallback();
          const response = await route.fetch();
          if (!response.ok()) return route.fulfill({ response });
          const body = (await response.json()) as Record<string, unknown>;
          await route.fulfill({
            response,
            json: { ...body, admins: 3, receiving: { routine: 1, attention: 1, claimRequests: 1 } },
          });
        },
      );
      const card = page.getByRole("region", { name: "As an Organization admin" });
      const choices = page
        .getByRole("region", { name: "Who gets Organization admin email" })
        .locator("div.\\@container", {
          has: page.getByRole("table", { name: "Organization admins’ choices" }),
        });
      for (const colorScheme of themes) {
        for (const viewport of widths) {
          await page.emulateMedia({ colorScheme });
          await page.setViewportSize(viewport);
          await page.goto(`${base}/notifications`);
          await expect(card.getByRole("switch", { name: /^Claim requests/ })).toBeVisible();
          await page.waitForLoadState("networkidle");
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(card)
            .toHaveScreenshot(
              `as-an-organization-admin-${String(viewport.width)}-${colorScheme}.png`,
            );

          await page.goto(`${base}/email/organization-admins`);
          await expect(choices.getByText("Casey Liu")).toBeVisible();
          await page.waitForLoadState("networkidle");
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(choices.first())
            .toHaveScreenshot(
              `organization-admins-choices-${String(viewport.width)}-${colorScheme}.png`,
            );
        }
      }
    });

    // Stacked at 390px; three columns at 1280px (#365).
    test("the audit log", async ({ page }) => {
      const teamId = sample.team.split("/").at(-1) ?? "";
      await page.route(
        (url) => url.pathname.startsWith("/api/") && url.pathname.endsWith("/audit"),
        // The first page says there are older entries; the one the foot
        // fetches ahead is the last.
        (route) =>
          route.fulfill({
            json: {
              ...auditEntries(teamId),
              nextCursor: new URL(route.request().url()).searchParams.has("cursor")
                ? null
                : "older",
            },
          }),
      );
      await compare(page, "audit-log", sample.audit, async () => {
        // The list's line, before the foot's hidden one.
        await expect(page.getByRole("status").first()).toHaveText(
          "5 entries · the newest, with older ones below",
        );
        // Once the older page is fetched ahead, the button says how many it adds.
        await expect(page.getByRole("button", { name: "Load 5 older" })).toBeVisible();
      });
    });

    // Stacked at 390px, and at 1280px too, as its card beside the page's
    // rail is under 640px wide; three columns at 1440px (#365).
    test("a Team's Activity", async ({ page }) => {
      const teamId = sample.team.split("/").at(-1) ?? "";
      await page.route(
        (url) =>
          url.pathname.startsWith("/api/") && url.pathname.endsWith(`/teams/${teamId}/activity`),
        (route) => {
          const { entries, objects } = auditEntries(teamId);
          return route.fulfill({
            json: {
              entries: entries.filter((e) => e.teamId === teamId),
              objects,
              nextCursor: null,
            },
          });
        },
      );
      await compare(
        page,
        "team-activity",
        `${sample.team}?tab=activity`,
        () =>
          expect(page.getByRole("tabpanel", { name: "Activity" }).getByRole("status")).toHaveText(
            "4 entries",
          ),
        [{ width: 1440, height: 900 }, ...widths],
      );
    });

    test("Defaults", async ({ page }) => {
      // Nothing changed, so no save bar.
      await compare(page, "defaults", sample.defaults, () =>
        expect(
          page
            .getByRole("form", { name: "Organization defaults" })
            .getByRole("combobox", { name: "Orphan handling" }),
        ).toBeVisible(),
      );
    });

    // 64 Teams set their own Lifetime, one with a 100-character name, 6
    // Locked: the count, and the dialog it opens (ui-review-at-scale.md
    // §5.3), at each width in each theme.
    test("Defaults, the Teams that set their own Lifetime", async ({ page }) => {
      const long =
        "Enterprise Site Reliability and IoT Modernisation Working Group Integration Service for the Image R";
      const names = [
        long,
        ...Array.from(
          { length: 63 },
          (_, i) => `Payments Platform ${String(i + 1).padStart(2, "0")} Operations`,
        ),
      ];
      await page.route(
        (url) => url.pathname.endsWith("/defaults/overrides"),
        (route) =>
          route.fulfill({
            json: {
              overrides: [],
              teamDefaults: names.map((team, i) => ({
                teamId: `a0a0a0a0-0000-4000-8000-${String(i + 1).padStart(12, "0")}`,
                team,
                field: "lifetimeDays",
                days: i % 3 === 0 ? 90 : 365,
                locked: i % 10 === 1,
              })),
            },
          }),
      );
      for (const colorScheme of themes) {
        for (const viewport of widths) {
          await page.emulateMedia({ colorScheme });
          await page.setViewportSize(viewport);
          await page.goto(sample.defaults);
          await page.getByRole("button", { name: "64 Teams" }).click();
          const dialog = page.getByRole("dialog", { name: "Teams that set their own Lifetime" });
          await expect(dialog.getByRole("status")).toHaveText("64 Teams · 7 Locked");
          // Off the rows, so none is tinted as under the pointer.
          await page.mouse.move(0, 0);
          await page.evaluate(() => document.fonts.ready);
          await expect
            .soft(dialog)
            .toHaveScreenshot(`defaults-teams-dialog-${String(viewport.width)}-${colorScheme}.png`);
        }
      }
    });

    test("Entra tenants", async ({ page }) => {
      await compare(page, "entra-tenants", sample.entraTenants, () =>
        expect(page.getByRole("row", { name: /Contoso/ }).getByText("Tenant-wide")).toBeVisible(),
      );
    });

    for (const n of [3, 10] as const) {
      test(`Entra tenants, ${String(n)} of them`, async ({ page }) => {
        // Made from the one there is, each in a state of its own.
        await page.route("**/api/v1/orgs/*/entra-tenants", async (route) => {
          const response = await route.fetch();
          const body = (await response.json()) as {
            entraTenants: (FixedTenant & Parameters<typeof entraTenantFleet>[0])[];
          };
          const [real] = body.entraTenants;
          if (real) {
            fixTenant(real);
            body.entraTenants = entraTenantFleet(real, n);
          }
          await route.fulfill({ response, json: body });
        });
        await compare(page, `entra-tenants-${String(n)}`, sample.entraTenants, () =>
          expect(page.getByRole("table", { name: "Entra tenants" }).getByRole("row")).toHaveCount(
            n + 1,
          ),
        );
      });
    }

    test("an Entra tenant", async ({ page }) => {
      await compare(page, "entra-tenant", sample.entraTenant, () =>
        expect(
          page
            .getByRole("tabpanel", { name: "Connection" })
            .getByRole("region", { name: "Access" }),
        ).toContainText("Application.ReadWrite.All"),
      );
    });

    test("an Entra tenant with list syncs", async ({ page }) => {
      await compare(page, "entra-tenant-list-sync", sample.listSyncTenant, () =>
        expect(
          page
            .getByRole("tabpanel", { name: "Connection" })
            .getByRole("region", { name: "Access" }),
        ).toContainText("List sync, every 5 minutes"),
      );
    });

    test("an Entra tenant's details", async ({ page }) => {
      await compare(page, "entra-tenant-details", `${sample.entraTenant}?tab=details`, () =>
        expect(
          page.getByRole("tabpanel", { name: "Details" }).getByRole("region", { name: "Sign-in" }),
        ).toContainText("Sign-in approved"),
      );
    });

    test("Key Vaults", async ({ page }) => {
      // Registering one needs no more than its test, but these show every
      // shape a row has, the same on every run.
      await page.route(
        (url) => url.pathname.startsWith("/api/v1/orgs/") && url.pathname.endsWith("/key-vaults"),
        (route) =>
          route.fulfill({
            json: {
              vaults: [
                registeredVault({}),
                registeredVault({
                  id: "1a2b3c4d-0000-4000-8000-000000000002",
                  name: "Shared platform",
                  vaultUri: "https://kv-contoso-platform.vault.azure.net/",
                  sharing: { allTeams: true, teams: [] },
                  bindingCount: 5,
                  failingBindingCount: 0,
                  unregisteredBindingCount: 0,
                  health: "unknown",
                }),
                registeredVault({
                  id: "1a2b3c4d-0000-4000-8000-000000000003",
                  name: "Storefront sign-in",
                  vaultUri: "https://kv-contoso-storefront.vault.azure.net/",
                  connection: {
                    kind: "key_vault",
                    id: "3c4d5e6f-0000-4000-8000-000000000001",
                    entraTenantId: "8f2c1e0a-5b7d-4c3e-9a1f-000000000001",
                    displayName: "Vault writer",
                    clientId: "3d9a7b62-11c4-4f0e-8a55-000000000042",
                  },
                  sharing: {
                    allTeams: false,
                    teams: ["Identity", "Payments", "Platform", "Storefront"].map((name, i) =>
                      vaultTeam(i, name),
                    ),
                  },
                  bindingCount: 0,
                  failingBindingCount: 0,
                  unregisteredBindingCount: 0,
                  ...vaultUnreachable,
                }),
              ],
            },
          }),
      );
      await page.route(
        (url) => url.pathname.endsWith("/key-vault-settings"),
        (route) =>
          route.fulfill({
            json: {
              unregisteredVaults: "allowed",
              unregisteredVaultConnection: null,
              version: 1,
              unregisteredBindingCount: 19,
            },
          }),
      );
      const reached = (displayName: string) => ({
        kind: "entra",
        id: tenantId,
        entraTenantId: tenantId,
        displayName,
      });
      await page.route(
        (url) => url.pathname.endsWith("/unregistered-vaults"),
        (route) =>
          route.fulfill({
            json: {
              vaults: [
                {
                  vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
                  registeredVault: null,
                  connections: [reached("Contoso workforce")],
                  teams: [vaultTeam(3, "Identity"), vaultTeam(1, "Payments")],
                  bindings: 17,
                },
                {
                  vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
                  registeredVault: {
                    id: "1a2b3c4d-0000-4000-8000-000000000001",
                    name: "Payments production",
                  },
                  connections: [reached("Contoso B2C"), reached("Contoso workforce")],
                  teams: [vaultTeam(3, "Identity")],
                  bindings: 2,
                },
              ],
              total: 2,
              bindingsTotal: 19,
              nextCursor: null,
            },
          }),
      );
      await compare(
        page,
        "key-vaults",
        sample.keyVaults,
        async () => {
          await expect(
            page.getByText("2 unregistered vaults · 19 Rotation bindings"),
          ).toBeVisible();
          await expect(page.getByText("Allowed", { exact: true })).toBeVisible();
          await expect(page.getByRole("status").filter({ hasText: /Registered vault/ })).toHaveText(
            "3 Registered vaults · 46 Rotation bindings · 1 failing",
          );
        },
        widths,
        // In this browser, whose fonts and dates are CI's: the Vaults table
        // fits at 1280px, and is blocks on a phone (direction.md §3, Tables).
        async () => {
          const box = page
            .getByRole("table", { name: "Registered vaults", exact: true })
            .locator("xpath=..");
          expect(
            await box.evaluate((b) => b.scrollWidth - b.clientWidth),
            "how far the Vaults table scrolls sideways",
          ).toBe(0);
        },
      );
    });

    test("Key Vault connections", async ({ page }) => {
      const writer = vaultWriter();
      const uses = vaultUses;
      await page.route(
        (url) => url.pathname.endsWith("/key-vault-connections"),
        (route) =>
          route.fulfill({
            json: {
              connections: [
                writer,
                {
                  ...writer,
                  id: "3c4d5e6f-0000-4000-8000-000000000002",
                  displayName: "Fabrikam writer",
                  tenantId: "8f2c1e0a-5b7d-4c3e-9a1f-000000000009",
                  entraTenantName: null,
                  clientSecretUnreadable: {
                    since: "2026-11-22T09:00:00Z",
                    keyVersion: 1,
                    message:
                      "Lookout can't decrypt this Key Vault connection's client secret, so it can't reach the vaults that use it. Enter the connection's client secret again.",
                  },
                  selfRotation: {
                    ...writer.selfRotation,
                    status: "blocked",
                    expiryStatus: "unseen",
                    clientSecretKeyId: null,
                    expiresAt: null,
                    lastRotatedAt: null,
                    supersededClientSecrets: [],
                    problem:
                      "Lookout rotates the Key Vault connection's client secret through the Entra connection of the same Entra tenant, and this Organization has no Entra tenant 8f2c1e0a-5b7d-4c3e-9a1f-000000000009 registered. Register it to let Lookout rotate it.",
                  },
                  health: "not_tested",
                  failingSince: null,
                  lastTest: null,
                  uses: { ...uses([], 0), unregisteredVaults: true, unregisteredBindingCount: 3 },
                },
              ],
              entraConnections: [
                {
                  entraTenantId: tenantId,
                  displayName: "Contoso workforce",
                  clientId: "5a1e9c77-20b3-4d18-b6f2-000000000007",
                  writeMode: "tenant_wide",
                  uses: {
                    ...uses(["Payments production", "Shared platform"], 46),
                    unregisteredBindingCount: 19,
                  },
                },
                {
                  entraTenantId: "8f2c1e0a-5b7d-4c3e-9a1f-000000000002",
                  displayName: "Contoso B2C",
                  clientId: "5a1e9c77-20b3-4d18-b6f2-000000000008",
                  writeMode: "owned_only",
                  uses: uses([], 0),
                },
              ],
            },
          }),
      );
      await compare(page, "key-vault-connections", `${sample.keyVaults}/connections`, () =>
        expect(
          page
            .getByRole("table", { name: "Key Vault connections" })
            .getByRole("link", { name: "Fabrikam writer" }),
        ).toBeVisible(),
      );
    });

    test("a Key Vault connection", async ({ page }) => {
      const writer = vaultWriter();
      await page.route(
        (url) => url.pathname.endsWith(`/key-vault-connections/${writer.id}`),
        (route) => route.fulfill({ json: writer }),
      );
      // Its vault, on its Vaults tab.
      await page.route(
        (url) => url.pathname.endsWith("/key-vaults") && url.pathname.includes("/api/"),
        (route) =>
          route.fulfill({
            json: {
              vaults: [
                registeredVault({
                  id: "1a2b3c4d-0000-4000-8000-000000000001",
                  name: "Storefront sign-in",
                  vaultUri: "https://kv-contoso-storefront.vault.azure.net/",
                  connection: {
                    kind: "key_vault",
                    id: writer.id,
                    entraTenantId: writer.tenantId,
                    displayName: writer.displayName,
                    clientId: writer.clientId,
                  },
                  bindingCount: 12,
                  failingBindingCount: 0,
                  unregisteredBindingCount: 0,
                  ...vaultUnreachable,
                }),
              ],
            },
          }),
      );
      const path = `${sample.keyVaults}/connections/${writer.id}`;
      await compare(page, "key-vault-connection", path, title(page, "Vault writer"));
      await compare(page, "key-vault-connection-vaults", `${path}?tab=vaults`, () =>
        expect(
          page
            .getByRole("table", { name: "Vaults that use Vault writer" })
            .getByRole("link", { name: "Storefront sign-in" }),
        ).toBeVisible(),
      );
    });

    test("a Registered vault", async ({ page }) => {
      const vault = registeredVault(vaultUnreachable);
      await page.route(
        (url) => url.pathname.endsWith(`/key-vaults/${vault.id}`) && url.pathname.includes("/api/"),
        (route) =>
          route.fulfill({
            json: {
              vault,
              teamDefaults: [],
              teamBindings: [
                { teamId: vaultTeam(1, "").id, teamName: "Payments", bindings: 38 },
                { teamId: vaultTeam(3, "").id, teamName: "Operations", bindings: 3 },
              ],
            },
          }),
      );
      // Its Rotation bindings are a list of their own: the first page of 43,
      // and the page after it, which the foot may fetch ahead, of 25, so
      // its button says the same whether it has.
      await page.route(
        (url) =>
          url.pathname.endsWith(`/key-vaults/${vault.id}/bindings`) &&
          url.pathname.includes("/api/") &&
          url.searchParams.has("cursor"),
        (route) =>
          route.fulfill({
            json: {
              bindings: Array.from({ length: 25 }, (_, i) =>
                vaultBinding(10 + i, `more-${String(i + 1)}`, "Payments"),
              ),
              total: 43,
              nextCursor: "after-31",
            },
          }),
      );
      await page.route(
        (url) =>
          url.pathname.endsWith(`/key-vaults/${vault.id}/bindings`) &&
          url.pathname.includes("/api/") &&
          !url.searchParams.has("cursor"),
        (route) =>
          route.fulfill({
            json: {
              bindings: [
                vaultBinding(1, "badge-printer", "Identity", { registered: false }),
                vaultBinding(2, "door-sync", "Identity", { registered: false }),
                vaultBinding(3, "ledger-sync", "Payments", {
                  state: "failing",
                  consecutiveFailures: 5,
                  failingSince: "2026-11-22T02:00:00Z",
                }),
                vaultBinding(4, "checkout-api", "Payments", {
                  rotation: {
                    startedAt: "2026-11-23T09:30:00Z",
                    createdAt: "2026-11-23T09:30:02Z",
                    writesAt: "2026-11-23T09:42:00Z",
                    writeNow: null,
                  },
                }),
                vaultBinding(5, "storefront-signin", "Payments", {
                  entraTenantName: "Contoso B2C",
                }),
                vaultBinding(6, "deploy-runner", "Operations", { state: "paused" }),
              ],
              total: 43,
              nextCursor: "next",
            },
          }),
      );
      await compare(
        page,
        "key-vault",
        `${sample.keyVaults}/${vault.id}`,
        title(page, "Payments production"),
      );
    });
  });
});
