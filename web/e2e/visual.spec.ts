import { expect, test, type Page } from "@playwright/test";

import {
  createTeam,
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

// A copy of fake Contoso. An Entra tenant belongs to one Organization at a
// time, so each run frees it from the last run's Organization first.
const tenantId = "7d0c5a1e-3b9f-4c2d-8e6a-1f4b2c3d4e5f";
// What every date shows as.
const fixedDate = "Nov 17, 2026, 9:41 AM";
// What the stack's public base URL shows as: the default one.
const fixedOrigin = "http://localhost:8080";
// Organizations created for these tests have slugs starting with this.
const slugPrefix = "visual-";

interface Me {
  csrfToken: string;
  organizations: { slug: string; role: string }[];
}

/** Removes the tenant from any earlier run's Organization, through the API. */
async function freeTenant(page: Page) {
  const me = (await (await page.request.get("/api/v1/me")).json()) as Me;
  for (const org of me.organizations) {
    if (org.role !== "admin" || !org.slug.startsWith(slugPrefix)) continue;
    const res = await page.request.get(`/api/v1/orgs/${org.slug}/entra-tenants/${tenantId}`);
    if (!res.ok()) continue;
    const { displayName } = (await res.json()) as { displayName: string };
    const removed = await page.request.delete(
      `/api/v1/orgs/${org.slug}/entra-tenants/${tenantId}?confirm=${encodeURIComponent(displayName)}`,
      { headers: { "X-Lookout-CSRF": me.csrfToken } },
    );
    expect(removed.status()).toBe(204);
  }
}

interface SelfRotationState {
  status: string;
  expiresAt: string | null;
}

/** Whether the worker has checked a connection's self-rotation: scheduled, with its expiry. */
function settled(sr: SelfRotationState | null | undefined) {
  return sr?.status === "scheduled" && sr.expiresAt !== null;
}

let sample: {
  /** Midnight UTC on the day the fake Graph dated the tenant's credentials from. */
  seededOn: number;
  masterList: string;
  appRegistration: string;
  team: string;
  defaults: string;
  entraTenants: string;
};

test.describe("the key pages", { tag: "@visual" }, () => {
  test.beforeAll(async ({ browser }, testInfo) => {
    requireScreenshotBrowser(testInfo);
    testInfo.setTimeout(120_000);
    const page = await browser.newPage();
    await signIn(page, /Avery Operator/);
    await freeTenant(page);

    // Named Contoso, as every run's is; its slug is the run's own.
    const slug = `${slugPrefix}${unique("Visual").suffix}`;
    await page.goto("/platform");
    await page.getByRole("textbox", { name: "Name" }).fill("Contoso");
    await page.getByRole("textbox", { name: "Slug" }).fill(slug);
    await page.getByRole("button", { name: "Create Organization" }).click();
    await expect(page.getByRole("row", { name: new RegExp(slug) })).toBeVisible();
    await page.goto(`/o/${slug}`);
    await expect(page.getByRole("heading", { name: "Contoso", level: 1 })).toBeVisible();

    const team = await createTeam(page, "Payments");
    await registerFakeContoso(page, { tenantId, displayName: "Contoso" });

    // Payments claims one, so the master list and the Team show a claim.
    const row = page.getByRole("row", { name: /Contoso Payroll API/ });
    await row.getByRole("button", { name: "Claim Contoso Payroll API" }).click();
    await page
      .getByRole("dialog", { name: "Claim Contoso Payroll API" })
      .getByRole("button", { name: "Claim for this Team" })
      .click();
    await expect(row.getByRole("button", { name: "Release Contoso Payroll API" })).toBeVisible();
    await row.getByRole("link", { name: "Contoso Payroll API" }).click();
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
    const seededOn = new Date(prod.endAt).getTime() - 20 * 24 * 60 * 60 * 1000;

    // The worker checks the connection's self-rotation soon after the first
    // sync. Until then the Entra tenant and the connection's row show it as
    // not checked, so wait until both show it scheduled, with its expiry.
    await expect
      .poll(
        async () => {
          const tenant = (await (
            await page.request.get(`/api/v1/orgs/${slug}/entra-tenants/${tenantId}`)
          ).json()) as { selfRotation: SelfRotationState };
          const list = (await (
            await page.request.get(`/api/v1/orgs/${slug}/app-registrations`)
          ).json()) as { appRegistrations: { selfRotation: SelfRotationState | null }[] };
          const connection = list.appRegistrations.find((a) => a.selfRotation !== null);
          return [settled(tenant.selfRotation), settled(connection?.selfRotation)];
        },
        { timeout: 90_000, intervals: [1_000] },
      )
      .toEqual([true, true]);

    const base = `/o/${slug}`;
    sample = {
      seededOn,
      masterList: `${base}/app-registrations`,
      appRegistration,
      team,
      defaults: `${base}/defaults`,
      entraTenants: `${base}/entra-tenants`,
    };
    await page.close();
  });

  test.beforeEach(async ({ page }) => {
    // Six hours into that day, so each "Expires in" rounds the same way on
    // every run.
    await page.clock.setFixedTime(sample.seededOn + 6 * 60 * 60 * 1000);
    // How long ago the worker last synced, which the API works out, is the
    // same on every run too, and no sync is in progress.
    await page.route("**/api/v1/orgs/*/entra-tenants", async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as {
        entraTenants: { sync: { lagSeconds: number | null; inProgress: boolean } }[];
      };
      for (const { sync } of body.entraTenants) {
        sync.lagSeconds = 12;
        sync.inProgress = false;
      }
      await route.fulfill({ response, json: body });
    });
  });

  /**
   * Opens path at each width in each theme, waits until ready says it has
   * loaded, and compares a full-page screenshot with name's baselines.
   */
  async function compare(page: Page, name: string, path: string, ready: () => Promise<void>) {
    for (const colorScheme of themes) {
      for (const viewport of widths) {
        await page.emulateMedia({ colorScheme });
        await page.setViewportSize(viewport);
        await page.goto(path);
        await ready();
        await page.waitForLoadState("networkidle");
        await page.evaluate(() => document.fonts.ready);
        await page.evaluate((date) => {
          for (const time of document.querySelectorAll("time")) time.textContent = date;
        }, fixedDate);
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
        await expect
          .soft(page)
          .toHaveScreenshot(`${name}-${String(viewport.width)}-${colorScheme}.png`, {
            fullPage: true,
          });
      }
    }
  }

  /** Waits until the page's title, inside main, shows. */
  function title(page: Page, name: string) {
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
        await expect(page.getByRole("status")).toHaveText("6 app registrations.");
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

    test("an app registration", async ({ page }) => {
      await compare(
        page,
        "app-registration",
        sample.appRegistration,
        title(page, "Contoso Payroll API"),
      );
    });

    test("a Team", async ({ page }) => {
      await compare(page, "team", sample.team, title(page, "Payments"));
    });

    test("Defaults", async ({ page }) => {
      await compare(page, "defaults", sample.defaults, () =>
        expect(page.getByRole("button", { name: "Save defaults" })).toBeVisible(),
      );
    });

    test("Entra tenants", async ({ page }) => {
      await compare(page, "entra-tenants", sample.entraTenants, () =>
        expect(
          page.getByRole("region", { name: "Contoso" }).getByText("Tenant-wide"),
        ).toBeVisible(),
      );
    });
  });
});
