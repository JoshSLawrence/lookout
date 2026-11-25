import { randomUUID } from "node:crypto";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeViolations, themes } from "./axe";
import { allowUnregisteredVaults, createOrganization, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant (Tenant-wide), so each run registers an
// Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/**
 * Signs Avery in, creates an Organization with a fake Contoso Entra tenant
 * and a Team, and claims HR Portal for it, leaving its page open. It
 * returns the Organization.
 */
async function claimHrPortal(page: Page, prefix: string) {
  const org = unique(prefix);
  const team = `Payroll ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await allowUnregisteredVaults(page, org.slug);

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();

  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();

  // The worker syncs the Entra tenant; Avery, an Organization admin,
  // claims HR Portal for the Team.
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations.", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(page.getByRole("link", { name: team })).toBeVisible();
  // The Claim dialog has closed, and given focus back to the page, so it
  // can't take it from the next dialog.
  await expect(page.getByRole("dialog")).toHaveCount(0);
  return org;
}

/**
 * Claims HR Portal, as claimHrPortal does, and binds its one client
 * secret, hr-portal, to a Key Vault secret. It waits until the worker has
 * rotated it, so hr-portal is superseded, and returns the binding's card
 * and its list of superseded client secrets.
 */
async function bindHrPortal(page: Page, prefix: string) {
  const org = await claimHrPortal(page, prefix);

  // She binds its one client secret, hr-portal, to a Key Vault secret, and
  // Lookout rotates it at once.
  await page.getByRole("button", { name: "Create a Rotation binding" }).click();
  const form = page.getByRole("form", { name: "Create a Rotation binding" });
  await expect(form.getByLabel("Key Vault secret name")).toHaveValue(
    "contoso-hr-portal-client-secret",
  );
  await form.getByLabel("Vault URI").fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
  await form.getByRole("button", { name: "Create and rotate" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "Created contoso-hr-portal-client-secret." }),
  ).toBeVisible();

  // The worker rotates it: a new current client secret, and hr-portal
  // superseded.
  const card = page.getByRole("listitem", {
    name: "Rotation binding contoso-hr-portal-client-secret",
  });
  const superseded = card.getByRole("list", {
    name: "Superseded client secrets of contoso-hr-portal-client-secret",
  });
  await expect(async () => {
    await page.reload();
    await expect(superseded).toContainText("hr-portal", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  return { card, superseded };
}

test("a Locked default never leaves the app registration default unsaveable", async ({ page }) => {
  test.setTimeout(90_000);
  await claimHrPortal(page, "E2E Locked default");
  const row = page.getByText("App registration default:").locator("..");
  const editDefault = async () => {
    await page.getByRole("button", { name: "Edit the app registration default" }).click();
    return page.getByRole("form", { name: "App registration default" });
  };

  // Avery saves a rotation threshold of 21 days as the app registration
  // default...
  let form = await editDefault();
  await form.getByLabel("Default rotation threshold (days)").fill("21");
  await form.getByRole("button", { name: "Save the app registration default" }).click();
  await expect(row).toContainText("rotation threshold 21 days");

  // ...then Locks the Organization's at 30. The page says what that clears
  // before she saves.
  await orgTab(page, "Defaults").click();
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("checkbox", { name: "Lock the rotation threshold" }).check();
  await expect(defaults.getByText("Locking clears 1 override:")).toBeVisible();
  await expect(
    defaults.getByRole("list", { name: "Overrides the Lock clears" }).getByRole("listitem"),
  ).toHaveText(["rotation threshold 21 days on the app registration default of Contoso HR Portal"]);
  await defaults.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");
  await expect(defaults.getByText(/Locking clears/)).toHaveCount(0);
  await orgTab(page, "App registrations").click();
  await page.getByRole("link", { name: "Contoso HR Portal" }).click();
  await expect(row).toContainText(
    "none. New Rotation bindings start from the Organization defaults.",
  );

  // The audit log keeps what it cleared, with its old value.
  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", {
      name: /Locking cleared 1 override: rotation threshold 21 days on the app registration default of Contoso HR Portal/,
    }),
  ).toBeVisible();
  await orgTab(page, "App registrations").click();
  await page.getByRole("link", { name: "Contoso HR Portal" }).click();

  // The dialog shows the Locked value, and the vault URI still saves.
  form = await editDefault();
  const threshold = form.getByLabel("Default rotation threshold (days)");
  await expect(threshold).toBeDisabled();
  await expect(threshold).toHaveValue("30");
  await form.getByLabel("Default vault URI").fill("https://contoso-payroll.vault.azure.net/");
  await form.getByRole("button", { name: "Save the app registration default" }).click();
  await expect(row).toContainText("vault https://contoso-payroll.vault.azure.net/.");
  await expect(row).not.toContainText("rotation threshold");
});

test("bind a client secret to Key Vault, see it rotated, and force a rotation that's written now", async ({
  page,
}) => {
  // A forced rotation that lands while the previous one is finishing waits
  // for the rotation scheduler, which runs every minute.
  test.setTimeout(150_000);
  const { card, superseded } = await bindHrPortal(page, "E2E Bindings");
  await expect(card).toContainText(/Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);
  await expect(card).not.toContainText("Rotation queued");
  await expect(card).toContainText("Active");
  // Both are managed now.
  await expect(page.getByText("Unmanaged", { exact: true })).toHaveCount(0);

  // A forced rotation supersedes that one too. The Key Vault secret has a
  // version now, which an app may be reading, so the rotation waits for Entra
  // before it writes another. The card shows it, with no reload.
  await card
    .getByRole("button", { name: "Force rotation of contoso-hr-portal-client-secret" })
    .click();
  await page
    .getByRole("dialog", { name: "Force a rotation of contoso-hr-portal-client-secret?" })
    .getByRole("button", { name: "Force rotation" })
    .click();
  await expect(card.getByRole("status")).toContainText("Rotation queued.");
  const writeNow = card.getByRole("button", {
    name: "Write now to contoso-hr-portal-client-secret",
  });
  await expect(writeNow).toBeVisible({ timeout: 90_000 });
  await expect(card.getByText("Rotating", { exact: true })).toBeVisible();
  await expect(card).toContainText(/Created the new client secret at .*Writes it to Key Vault at/);
  await expect(superseded.getByRole("listitem")).toHaveCount(1);

  // Avery won't wait for it. The card follows it to its end.
  await writeNow.click();
  const confirm = page.getByRole("dialog", {
    name: "Write the new client secret to Key Vault now?",
  });
  expect(await pageAxeViolations(page)).toEqual([]);
  await confirm.getByRole("button", { name: "Write now" }).click();
  await expect(confirm).toHaveCount(0);
  await expect(superseded.getByRole("listitem")).toHaveCount(2, { timeout: 20_000 });
  await expect(card.getByText("Rotating", { exact: true })).toHaveCount(0);
  await expect(
    card.getByRole("button", { name: "Force rotation of contoso-hr-portal-client-secret" }),
  ).toBeVisible();

  // Each step is audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    /Bound Contoso HR Portal to the Key Vault secret contoso-hr-portal-client-secret/,
    /Forced a rotation of Contoso HR Portal/,
    /Asked Lookout to write contoso-hr-portal-client-secret to Key Vault without waiting/,
  ]) {
    await expect(page.getByRole("row", { name: entry })).toBeVisible();
  }
  await expect(
    page.getByRole("row", { name: /Rotated Contoso HR Portal’s client secret/ }),
  ).toHaveCount(2);
});

const kvName = "contoso-hr-portal-client-secret";

/** Opens the page of HR Portal's binding from its card's name, and returns its path. */
async function openBindingPage(page: Page, card: Locator) {
  await card.getByRole("link", { name: kvName }).click();
  await expect(page.getByRole("heading", { level: 1, name: kvName })).toBeVisible();
  const path = new URL(page.url()).pathname;
  expect(path).toMatch(/\/app-registrations\/[0-9a-f-]{36}\/bindings\/[0-9a-f-]{36}$/);
  return path;
}

test("opens a binding's page from its card and writes now there", async ({ page }) => {
  // As above, a forced rotation may wait for the scheduler.
  test.setTimeout(150_000);
  const { card } = await bindHrPortal(page, "E2E Binding page");
  await openBindingPage(page, card);
  const main = page.getByRole("main");
  const secrets = page.getByRole("table", { name: `Client secrets of ${kvName}` });
  await expect(main.getByText("Active", { exact: true })).toBeVisible();
  await expect(secrets.locator("tbody > tr")).toHaveCount(2);

  await page.getByRole("button", { name: `Force rotation of ${kvName}` }).click();
  await page
    .getByRole("dialog", { name: `Force a rotation of ${kvName}?` })
    .getByRole("button", { name: "Force rotation" })
    .click();
  await expect(main.getByRole("status")).toContainText("Rotation queued.");
  const writeNow = page.getByRole("button", { name: `Write now to ${kvName}` });
  await expect(writeNow).toBeVisible({ timeout: 90_000 });
  await expect(main.getByText("Rotating", { exact: true })).toBeVisible();
  await expect(main).toContainText(/Created the new client secret at .*Writes it to Key Vault at/);

  await writeNow.click();
  const confirm = page.getByRole("dialog", {
    name: "Write the new client secret to Key Vault now?",
  });
  await confirm.getByRole("button", { name: "Write now" }).click();
  await expect(confirm).toHaveCount(0);
  // The page follows it to its end, with no reload.
  await expect(secrets.locator("tbody > tr")).toHaveCount(3, { timeout: 20_000 });
  await expect(main.getByText("Rotating", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("button", { name: `Force rotation of ${kvName}` })).toBeVisible();

  // The breadcrumb leads back.
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Contoso HR Portal" })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "Contoso HR Portal" })).toBeVisible();

  // Another binding's ID, or this one's under no app registration, finds none.
  const path = new URL(page.url()).pathname;
  await page.goto(`${path}/bindings/${randomUUID()}`);
  await expect(page.getByRole("heading", { name: "Rotation binding not found" })).toBeVisible();
});

test("a binding's page fits a phone and has no accessibility violations, whatever its state", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { card } = await bindHrPortal(page, "E2E Binding states");
  const path = await openBindingPage(page, card);
  const api = `/api/v1${path.replace(/^\/o\//, "/orgs/")}`;
  const bound = (await (await page.request.get(api)).json()) as {
    currentClientSecret: { keyId: string };
  };
  const longName = `${kvName}-${"production-eu-west-".repeat(4)}batch`;
  const at = new Date().toISOString();
  const vaultId = randomUUID();
  const states: Record<string, object> = {
    healthy: {},
    "with a long name": {
      keyVaultSecretName: longName,
      extraRecipients: [`${"payroll-".repeat(6)}oncall@contoso.example`, "a@fabrikam.example"],
      blockedExtraRecipients: ["a@fabrikam.example"],
    },
    rotating: {
      rotation: {
        startedAt: at,
        createdAt: at,
        writesAt: new Date(Date.now() + 12 * 60_000).toISOString(),
        writeNow: null,
      },
    },
    failing: {
      state: "failing",
      consecutiveFailures: 5,
      failingSince: at,
      lastError: "Key Vault returned 403 Forbidden. Grant Key Vault Secrets Officer.",
    },
    // Its mirror has no such client secret, so the API knows only these of it.
    broken: {
      state: "broken",
      brokenAt: at,
      currentClientSecret: {
        ...bound.currentClientSecret,
        clientSecretId: null,
        displayName: null,
        hint: null,
      },
    },
    paused: { state: "paused", pausedAt: at },
    "on a failing vault": {
      registeredVault: { id: vaultId, name: "Payments production" },
      warning: "Lookout hasn't written to this Key Vault secret yet.",
    },
  };
  let patch: object = {};
  await page.route(
    (url) => url.pathname === api,
    async (route) => {
      const response = await route.fetch();
      await route.fulfill({
        response,
        json: { ...((await response.json()) as object), ...patch },
      });
    },
  );
  // Nor does its app registration list a Broken one's.
  await page.route(
    (url) => `${url.pathname}/bindings/` === api.replace(/[^/]+$/, ""),
    async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as {
        appRegistration: { clientSecrets: { keyId: string }[] };
        bindings: object[];
      };
      const app = body.appRegistration;
      if (patch === states.broken) {
        app.clientSecrets = app.clientSecrets.filter(
          (s) => s.keyId !== bound.currentClientSecret.keyId,
        );
      }
      body.bindings = body.bindings.map((b) => ({ ...b, ...patch }));
      await route.fulfill({ response, json: body });
    },
  );
  await page.route(
    (url) => url.pathname.endsWith(`/key-vaults/${vaultId}`),
    (route) =>
      route.fulfill({
        json: {
          vault: {
            id: vaultId,
            version: 0,
            name: "Payments production",
            vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
            connection: {
              kind: "entra",
              id: vaultId,
              entraTenantId: vaultId,
              displayName: "Contoso",
              clientId: vaultId,
            },
            sharing: { allTeams: true, teams: [] },
            bindingCount: 1,
            failingBindingCount: 0,
            unregisteredBindingCount: 0,
            health: "failing",
            failingSince: at,
            lastTest: null,
            lastWrittenAt: null,
            createdAt: at,
          },
          teamBindings: [],
          bindings: [],
          bindingsTotal: 0,
        },
      }),
  );
  for (const [state, change] of Object.entries(states)) {
    await test.step(state, async () => {
      patch = change;
      await page.goto(path);
      const name = "keyVaultSecretName" in change ? longName : kvName;
      await expect(page.getByRole("heading", { level: 1, name })).toBeVisible();
      if (state === "on a failing vault") {
        await expect(page.getByText("Vault failing", { exact: true })).toBeVisible();
      }
      if (state === "broken") {
        const current = page
          .getByRole("table", { name: `Client secrets of ${kvName}` })
          .getByRole("row")
          .nth(1);
        await expect(current).toContainText("Gone from Entra");
        await expect(current).not.toContainText("Expires");
        await expect(page.getByRole("main")).not.toContainText("latest sync");
      }
      for (const theme of themes) {
        await page.emulateMedia({ colorScheme: theme });
        for (const width of [1280, 390]) {
          await page.setViewportSize({ width, height: 844 });
          await expect.poll(async () => (await pageSize(page)).width).toBe(width);
          expect(await cutPills(page)).toEqual([]);
          expect(await pageAxeViolations(page)).toEqual([]);
        }
      }
    });
  }

  await test.step("the rail is beside the main column, and after it on a phone", async () => {
    patch = {};
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(path);
    const rail = page.getByRole("complementary", { name: `About ${kvName}` });
    const rotation = page.getByRole("heading", { name: "Rotation", exact: true });
    const boxes = async () => {
      const [a, b] = [await rail.boundingBox(), await rotation.boundingBox()];
      if (!a || !b) throw new Error("the rail or the Rotation card isn't showing");
      return { rail: a, rotation: b };
    };
    const wide = await boxes();
    expect(wide.rail.x).toBeGreaterThan(wide.rotation.x + wide.rotation.width);
    await page.setViewportSize({ width: 390, height: 844 });
    const narrow = await boxes();
    expect(narrow.rail.y).toBeGreaterThan(narrow.rotation.y);
  });
});

test("force the cleanup of a superseded client secret, typing the app registration's name", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { card, superseded } = await bindHrPortal(page, "E2E Cleanup");

  // Only the superseded client secret offers it, never the current one.
  await expect(card.getByRole("button", { name: /^Clean up/ })).toHaveCount(1);
  await card.getByRole("button", { name: "Clean up hr-portal" }).click();
  const dialog = page.getByRole("form", {
    name: "Delete the superseded client secret hr-portal",
  });
  // It shows what it deletes: display name, key ID, hint and expiry.
  await expect(dialog).toContainText("Display namehr-portal");
  await expect(dialog).toContainText(/Key ID[0-9a-f-]{36}/);
  await expect(dialog).toContainText(/Hint\w+…/);
  await expect(dialog).toContainText(/Expiry.*Expires in/);

  // Deleting needs the app registration's name, exactly.
  const confirm = dialog.getByLabel("App registration name");
  const remove = dialog.getByRole("button", { name: "Delete from Entra" });
  await expect(remove).toBeDisabled();
  await confirm.fill("contoso hr portal");
  await expect(remove).toBeDisabled();
  await confirm.fill("Contoso HR Portal");
  await expect(remove).toBeEnabled();
  await remove.click();
  await expect(card.getByRole("status")).toContainText(
    "Cleanup queued. Lookout deletes hr-portal from Entra within a minute",
  );

  // The worker deletes it from Entra: the binding no longer tracks it, and
  // the app registration no longer has it.
  await expect(async () => {
    await page.reload();
    // Until the page has loaded, it lists no superseded client secret either.
    await expect(card).toContainText("Active", { timeout: 2_000 });
    await expect(superseded).toHaveCount(0, { timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  await expect(card).toContainText("Active");
  await expect(card).toContainText(/Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);

  // Both steps are audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    /Forced the cleanup of the superseded client secret hr-portal of Contoso HR Portal/,
    /Deleted the superseded client secret hr-portal of Contoso HR Portal from Entra, as forced/,
  ]) {
    await expect(page.getByRole("row", { name: entry })).toBeVisible();
  }
});

test("clean up a superseded client secret from the Client secrets table", async ({ page }) => {
  test.setTimeout(120_000);
  await bindHrPortal(page, "E2E Table cleanup");
  const table = page.getByRole("table", { name: "Client secrets of Contoso HR Portal" });
  const row = (name: string | RegExp) =>
    table.getByRole("row").filter({ has: page.getByText(name, { exact: true }) });
  const supersededRow = row("hr-portal");
  const currentRow = row(/^Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);

  // The current one says which binding it belongs to, and the superseded
  // one when it's cleaned up. Only the superseded one offers Clean up.
  await expect(currentRow).toContainText("Current of contoso-hr-portal-client-secret");
  await expect(supersededRow.getByText("Superseded", { exact: true })).toBeVisible();
  await expect(supersededRow).toContainText(/Cleanup in \d+ days/);
  await expect(table.getByRole("button", { name: /^Clean up/ })).toHaveCount(1);

  // The same dialog as the binding's card: it needs the app registration's
  // name, exactly.
  await supersededRow
    .getByRole("button", {
      name: "Clean up hr-portal of contoso-hr-portal-client-secret",
      exact: true,
    })
    .click();
  const dialog = page.getByRole("form", {
    name: "Delete the superseded client secret hr-portal",
  });
  await expect(dialog).toContainText(/Key ID[0-9a-f-]{36}/);
  const remove = dialog.getByRole("button", { name: "Delete from Entra" });
  await expect(remove).toBeDisabled();
  await dialog.getByLabel("App registration name").fill("Contoso HR Portal");
  await remove.click();
  const section = page.locator("section").filter({
    has: page.getByRole("heading", { name: "Client secrets", exact: true }),
  });
  await expect(section.getByRole("status")).toContainText(
    "Cleanup queued. Lookout deletes hr-portal from Entra within a minute",
  );

  // The worker deletes it from Entra, so the table no longer lists it.
  await expect(async () => {
    await page.reload();
    await expect(currentRow).toHaveCount(1, { timeout: 2_000 });
    await expect(supersededRow).toHaveCount(0, { timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  await expect(page.getByRole("button", { name: /^Clean up/ })).toHaveCount(0);

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", {
      name: /Deleted the superseded client secret hr-portal of Contoso HR Portal from Entra, as forced/,
    }),
  ).toBeVisible();
});

/** The page's WCAG 2.1 AA violations, once nothing on it is mid-animation. */
function pageAxeViolations(page: Page) {
  // The page, not the shell's sidebar around it, which has tests of its own.
  return axeViolations(page, { exclude: 'nav[aria-label="Main"]' });
}

/** How wide and tall the page is, including anything that overflows it. */
function pageSize(page: Page) {
  return page.evaluate(() => ({
    width: document.documentElement.scrollWidth,
    height: document.documentElement.scrollHeight,
  }));
}

/**
 * The pills on the page cut short, or, outside a table, which scrolls
 * sideways on its own, cut off by the edge of the page.
 */
function cutPills(page: Page) {
  return page
    .getByRole("main")
    .locator(".rounded-pill")
    .evaluateAll((els) =>
      els
        .filter((p) => {
          if (p.getClientRects().length === 0) return false;
          if (p.scrollWidth > p.clientWidth + 1) return true;
          if (p.closest("table")) return false;
          return p.getBoundingClientRect().right > document.documentElement.clientWidth + 1;
        })
        .map((p) => p.textContent),
    );
}

test("the app registration page has its rail beside it, fits a phone, and has no accessibility violations", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { card } = await bindHrPortal(page, "E2E App page");
  // The fixture: one Rotation binding and two client secrets, hr-portal,
  // superseded, and the one Lookout rotated it to.
  const secrets = page.getByRole("table", { name: "Client secrets of Contoso HR Portal" });
  await expect(secrets.locator("tbody > tr")).toHaveCount(2);
  const rail = page.getByRole("complementary", { name: "About Contoso HR Portal" });
  const bindings = page.getByRole("heading", { name: "Rotation bindings" });

  await test.step("at 1280px the rail is beside the main column, and the page is short", async () => {
    await page.setViewportSize({ width: 1280, height: 900 });
    const railBox = await rail.boundingBox();
    const bindingsBox = await bindings.boundingBox();
    expect(railBox && bindingsBox && railBox.x > bindingsBox.x + bindingsBox.width).toBe(true);
    const size = await pageSize(page);
    expect(size.width).toBe(1280);
    expect(size.height).toBeLessThan(1400);
    expect(await cutPills(page)).toEqual([]);
    // The rail stays in view as the main column scrolls.
    await page.mouse.wheel(0, 400);
    await expect(rail.getByRole("heading", { name: "Details" })).toBeInViewport();
  });

  await test.step("below 1024px the rail stacks below the main column", async () => {
    await page.setViewportSize({ width: 1024, height: 900 });
    expect((await pageSize(page)).width).toBe(1024);
    await page.setViewportSize({ width: 1023, height: 900 });
    const railBox = await rail.boundingBox();
    // Activity is the main column's last part.
    const activityBox = await page
      .getByRole("heading", { name: "Activity", exact: true })
      .boundingBox();
    expect(railBox && activityBox && railBox.y > activityBox.y + activityBox.height).toBe(true);
    expect((await pageSize(page)).width).toBe(1023);
  });

  await test.step("on a phone nothing scrolls sideways, even with Notes open", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await expect.poll(async () => (await pageSize(page)).width).toBe(390);
    expect(await cutPills(page)).toEqual([]);
    await secrets
      .getByRole("button", { name: "Add a Note on the client secret hr-portal" })
      .click();
    await card.getByRole("button", { name: /^Add a Note on the Rotation binding/ }).click();
    const editors = page.getByRole("form", { name: /^Edit the Note on/ });
    await expect(editors).toHaveCount(2);
    await expect.poll(async () => (await pageSize(page)).width).toBe(390);
    for (let i = 0; i < 2; i++) {
      await editors.first().getByRole("button", { name: "Cancel" }).click();
    }
    await expect(editors).toHaveCount(0);
  });

  for (const theme of ["light", "dark"] as const) {
    await test.step(`no accessibility violations in the ${theme} theme`, async () => {
      await page.emulateMedia({ colorScheme: theme });
      for (const width of [1280, 390]) {
        await page.setViewportSize({ width, height: 900 });
        expect(await pageAxeViolations(page)).toEqual([]);
      }
      await page.setViewportSize({ width: 1280, height: 900 });
      const editButton = card.getByRole("button", { name: "Edit contoso-hr-portal-client-secret" });
      await editButton.click();
      await expect(
        page.getByRole("form", { name: "Edit contoso-hr-portal-client-secret" }),
      ).toBeVisible();
      expect(await pageAxeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");
      await expect(editButton).toBeFocused();
    });
  }
});
