import { randomUUID } from "node:crypto";

import { expect, test, type Locator, type Page } from "@playwright/test";

import { axeInEachTheme, axeViolations, themes } from "./axe";
import {
  allowUnregisteredVaults,
  createOrganization,
  expectRailBesideThenAfter,
  orgTab,
  signIn,
  unique,
} from "./helpers";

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
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(
    page.getByRole("main").locator("header").getByRole("link", { name: team }),
  ).toBeVisible();
  // The Claim dialog has closed, and given focus back to the page, so it
  // can't take it from the next dialog.
  await expect(page.getByRole("dialog")).toHaveCount(0);
  return org;
}

const kvName = "contoso-hr-portal-client-secret";

/**
 * A binding's name where its vault isn't in view, vault first (#398): the
 * host of the Organization's e2e vault, then the Key Vault secret's name.
 */
function vaultFirst(org: { suffix: string }, name = kvName) {
  return `e2e-${org.suffix.slice(-8)}.vault.azure.net / ${name}`;
}

/** The Client secrets tab's rows with this text, once the tab is open. */
function clientSecretRows(page: Page, text: string | RegExp) {
  return page
    .getByRole("table", { name: "Client secrets of Contoso HR Portal" })
    .getByRole("row")
    .filter({ has: page.getByText(text, { exact: true }) });
}

/** Opens one of the app registration page's tabs. */
async function openTab(page: Page, name: RegExp) {
  const tab = page.getByRole("tab", { name });
  await tab.click();
  await expect(tab).toHaveAttribute("aria-selected", "true");
}

/** Chooses from the menu of a binding's row. */
async function choose(row: Locator, item: string) {
  await row.getByRole("button", { name: /^More actions for/ }).click();
  await row.page().getByRole("menuitem", { name: item }).click();
}

/**
 * Claims HR Portal, as claimHrPortal does, and binds its one client
 * secret, hr-portal, to a Key Vault secret. It waits until the worker has
 * rotated it, so hr-portal is superseded, and returns the binding's row in
 * the table of Rotation bindings, which its page opens on.
 */
async function bindHrPortal(page: Page, prefix: string) {
  const org = await claimHrPortal(page, prefix);
  // Claimed, with its one client secret unbound, it's Partially managed.
  const pageHeader = page.getByRole("main").locator("header").first();
  await expect(pageHeader).toContainText("Partially managed · 1 unmanaged");

  // She binds its one client secret, hr-portal, to a Key Vault secret, and
  // Lookout rotates it at once.
  await page.getByRole("button", { name: "Create a Rotation binding" }).click();
  const form = page.getByRole("form", { name: "Create a Rotation binding" });
  await expect(form.getByLabel("Key Vault secret name")).toHaveValue(kvName);
  await form.getByLabel("Vault URI").fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
  await form.getByRole("button", { name: "Create and rotate" }).click();
  await expect(
    page.getByRole("status").filter({ hasText: `Created ${vaultFirst(org)}.` }),
  ).toBeVisible();

  // The worker rotates it: a new current client secret, and hr-portal
  // superseded.
  await openTab(page, /^Client secrets/);
  await expect(async () => {
    await page.reload();
    await expect(clientSecretRows(page, "hr-portal")).toContainText(
      `Superseded of ${vaultFirst(org)}`,
      {
        timeout: 2_000,
      },
    );
  }).toPass({ timeout: 45_000 });
  // With it bound, and the one that replaced it, it's Managed.
  await expect(pageHeader).toContainText("Managed");
  await expect(pageHeader).not.toContainText("Partially managed");
  await openTab(page, /^Rotation bindings/);
  const row = page
    .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
    .getByRole("row", { name: kvName });
  await expect(row).toBeVisible();
  return { org, row, named: vaultFirst(org) };
}

test("bind a client secret to Key Vault, see it rotated, and force a rotation that's written now", async ({
  page,
}) => {
  // A forced rotation that lands while the previous one is finishing waits
  // for the rotation scheduler, which runs every minute.
  test.setTimeout(150_000);
  const { row, named } = await bindHrPortal(page, "E2E Bindings");
  await expect(row).toContainText(/Active.*Next .*Expires in \d+ days/);
  await expect(row).not.toContainText("Rotation queued");
  // Both are managed now.
  await openTab(page, /^Client secrets, 2$/);
  await expect(
    clientSecretRows(page, /^Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/),
  ).toContainText(`Current of ${named}`);
  await expect(page.getByText("Unmanaged", { exact: true })).toHaveCount(0);
  await openTab(page, /^Rotation bindings, 1$/);

  // A forced rotation supersedes that one too. The Key Vault secret has a
  // version now, which an app may be reading, so the rotation waits for Entra
  // before it writes another. The row shows it, with no reload.
  await choose(row, "Force rotation…");
  await page
    .getByRole("dialog", { name: `Force a rotation ${named}` })
    .getByRole("button", { name: "Force rotation" })
    .click();
  await expect(
    page.getByRole("status").filter({ hasText: `${named}: Rotation queued.` }),
  ).toBeVisible();
  const writeNow = row.getByRole("button", { name: `Write now to ${named}` });
  await expect(writeNow).toBeVisible({ timeout: 90_000 });
  await expect(row.getByText("Rotating", { exact: true })).toBeVisible();
  await expect(row).toContainText(/Writes to Key Vault at about/);
  await expect(page.getByRole("status").filter({ hasText: "1 rotating" })).toBeVisible();

  // Avery won't wait for it. The row follows it to its end.
  await writeNow.click();
  const confirm = page.getByRole("dialog", {
    name: "Write the new client secret to Key Vault now?",
  });
  expect(await pageAxeViolations(page)).toEqual([]);
  await confirm.getByRole("button", { name: "Write now" }).click();
  await expect(confirm).toHaveCount(0);
  // Focus is on what stays beside Write now.
  await expect(row.getByRole("button", { name: `More actions for ${named}` })).toBeFocused();
  await expect(row.getByText("Rotating", { exact: true })).toHaveCount(0, { timeout: 20_000 });
  await expect(row).toContainText(/Next /);
  await row.getByRole("button", { name: `More actions for ${named}` }).click();
  await expect(page.getByRole("menuitem", { name: "Force rotation…" })).toBeEnabled();
  await page.keyboard.press("Escape");
  // One more is superseded, on the next tab, with no reload either.
  await openTab(page, /^Client secrets, 3$/);
  await expect(clientSecretRows(page, "Superseded")).toHaveCount(2);

  // Each step is audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    // Named vault first, by its unregistered vault's host (#398).
    `Bound Contoso HR Portal to the Key Vault secret ${named}`,
    `Forced a rotation of Contoso HR Portal into ${named}`,
    `Asked Lookout to write ${named} to Key Vault without waiting`,
  ]) {
    await expect(page.getByRole("row").filter({ hasText: entry })).toBeVisible();
  }
  await expect(
    page.getByRole("row").filter({ hasText: /Rotated Contoso HR Portal’s client secret/ }),
  ).toHaveCount(2);
});

/** Opens the page of HR Portal's binding from its row's name, and returns its path. */
async function openBindingPage(page: Page, row: Locator) {
  await row.getByRole("link", { name: kvName }).click();
  await expect(page.getByRole("heading", { level: 1, name: kvName })).toBeVisible();
  const path = new URL(page.url()).pathname;
  expect(path).toMatch(/\/app-registrations\/[0-9a-f-]{36}\/bindings\/[0-9a-f-]{36}$/);
  return path;
}

test("opens a binding's page from its row and writes now there", async ({ page }) => {
  // As above, a forced rotation may wait for the scheduler.
  test.setTimeout(150_000);
  const { row, named } = await bindHrPortal(page, "E2E Binding page");
  await openBindingPage(page, row);
  const main = page.getByRole("main");
  const secrets = page.getByRole("table", { name: `Client secrets of ${named}` });
  await expect(main.getByText("Active", { exact: true })).toBeVisible();
  await expect(secrets.locator("tbody > tr")).toHaveCount(2);

  await page.getByRole("button", { name: `Force rotation of ${named}` }).click();
  await page
    .getByRole("dialog", { name: `Force a rotation ${named}` })
    .getByRole("button", { name: "Force rotation" })
    .click();
  await expect(main.getByRole("status")).toContainText("Rotation queued.");
  const writeNow = page.getByRole("button", { name: `Write now to ${named}` });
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
  await expect(page.getByRole("button", { name: `Force rotation of ${named}` })).toBeVisible();

  // The breadcrumb leads back.
  await page
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("link", { name: "Contoso HR Portal", exact: true })
    .click();
  await expect(page.getByRole("heading", { level: 1, name: "Contoso HR Portal" })).toBeVisible();

  // Another binding's ID, or this one's under no app registration, finds none.
  const path = new URL(page.url()).pathname;
  await page.goto(`${path}/bindings/${randomUUID()}`);
  await expect(page.getByRole("heading", { name: "Rotation binding not found" })).toBeVisible();
});

test("delete a binding from its page: refused while it rotates, then its app registration has its client secrets, unmanaged", async ({
  page,
}) => {
  // A forced rotation may wait for the scheduler, as above.
  test.setTimeout(180_000);
  const { row, named } = await bindHrPortal(page, "E2E Delete binding");
  const bindingPath = await openBindingPage(page, row);
  const main = page.getByRole("main");

  // The last action in the header, a red ghost.
  const remove = main.getByRole("button", { name: "Delete Rotation binding…" });
  await remove.click();
  const dialog = page.getByRole("dialog", { name: `Delete the Rotation binding ${named}` });
  await expect(dialog).toContainText("Nothing changes in Entra or Key Vault.");
  await expect(dialog).toContainText("1 superseded client secret");
  await expect(dialog).toContainText("To have Lookout delete it first, cancel and use Clean up.");
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);

  await test.step("a rotation that starts meanwhile refuses it, and nothing is deleted", async () => {
    // In another tab, a rotation is forced, and starts.
    const other = await page.context().newPage();
    await other.goto(bindingPath);
    await other.getByRole("button", { name: `Force rotation of ${named}` }).click();
    await other
      .getByRole("dialog", { name: `Force a rotation ${named}` })
      .getByRole("button", { name: "Force rotation" })
      .click();
    const writeNow = other.getByRole("button", { name: `Write now to ${named}` });
    await expect(writeNow).toBeVisible({ timeout: 90_000 });

    await dialog.getByRole("button", { name: "Delete Rotation binding" }).click();
    await expect(dialog.getByRole("alert")).toContainText(
      "Lookout is rotating this Rotation binding's client secret, or cleaning up its superseded ones, right now, so nothing was deleted.",
    );
    // The page has caught up: it says so, and offers no button that fails.
    await expect(dialog.getByRole("status")).toContainText(
      /so it can’t be deleted yet\. It writes the new one to Key Vault at about/,
    );
    await expect(dialog.getByRole("button", { name: "Delete Rotation binding" })).toBeDisabled();
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);

    // Written now, in the other tab, the rotation ends, and the dialog
    // follows it.
    await writeNow.click();
    await other
      .getByRole("dialog", { name: "Write the new client secret to Key Vault now?" })
      .getByRole("button", { name: "Write now" })
      .click();
    await other.close();
    await expect(dialog.getByRole("button", { name: "Delete Rotation binding" })).toBeEnabled({
      timeout: 30_000,
    });
    await expect(dialog).toContainText("2 superseded client secrets");
  });

  await test.step("deleted, it goes to the app registration, whose client secrets stay, unmanaged", async () => {
    await dialog.getByRole("button", { name: "Delete Rotation binding" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Contoso HR Portal" })).toBeVisible();
    expect(new URL(page.url()).pathname).toBe(
      bindingPath.replace(/\/bindings\/[0-9a-f-]{36}$/, ""),
    );
    await expect(
      page
        .getByRole("region", { name: "Notifications" })
        .filter({ hasText: `Deleted the Rotation binding ${named}.` }),
    ).toContainText("Its 3 client secrets stay in Entra, unmanaged.");
    await expect(page.getByRole("tab", { name: /^Rotation bindings/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(
      page.getByRole("table", { name: "Rotation bindings of Contoso HR Portal" }),
    ).toHaveCount(0);
    await expect(main.getByText("No Rotation bindings yet")).toBeVisible();
    const pageHeader = main.locator("header").first();
    await expect(pageHeader).toContainText("Partially managed · 3 unmanaged");
    await openTab(page, /^Client secrets, 3$/);
    await expect(page.getByText("Unmanaged", { exact: true })).toHaveCount(3);
    await expect(page.getByText(/^Superseded/)).toHaveCount(0);

    // The page it was on is gone.
    await page.goto(bindingPath);
    await expect(page.getByRole("heading", { name: "Rotation binding not found" })).toBeVisible();

    await orgTab(page, "Audit log").click();
    await expect(
      page.getByRole("row").filter({
        hasText: `Deleted the Rotation binding ${named} of Contoso HR Portal, leaving 3 client secrets in Entra`,
      }),
    ).toBeVisible();
  });
});

test("create a binding with a new client secret, see it written to the vault, and see Graph's words when it refuses one", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const org = await claimHrPortal(page, "E2E Start fresh");
  const vaultUri = `https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`;
  const named = vaultFirst(org);
  const pageHeader = page.getByRole("main").locator("header").first();
  await expect(pageHeader).toContainText("Partially managed · 1 unmanaged");
  const appUrl = page.url();

  /** Opens the Create form and chooses a new client secret. */
  async function createFresh(name: string) {
    await page.getByRole("button", { name: "Create a Rotation binding" }).click();
    const form = page.getByRole("form", { name: "Create a Rotation binding" });
    const choice = form.getByRole("radiogroup", { name: "Client secret" });
    // An existing one to start, as HR Portal has an unmanaged one.
    await expect(choice.getByRole("radio", { name: "An existing client secret" })).toBeChecked();
    await expect(form.getByRole("button", { name: "Create and rotate" })).toBeVisible();
    await choice.getByRole("radio", { name: "A new client secret" }).check();
    await expect(form.getByLabel("The client secret to start from")).toHaveCount(0);
    await form.getByLabel("Vault URI").fill(vaultUri);
    await form.getByLabel("Key Vault secret name").fill(name);
    return form;
  }

  await test.step("the worker creates its first client secret and writes it to the vault", async () => {
    const form = await createFresh(kvName);
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await form.getByRole("button", { name: "Create", exact: true }).click();
    await expect(
      page.getByRole("status").filter({
        hasText: `Created ${named}. Lookout is creating its first client secret; its page says when the value is in the vault.`,
      }),
    ).toBeVisible();

    // Into a Key Vault secret with no version, it's written at once: a
    // current client secret of Lookout's, and hr-portal left unmanaged.
    const row = page
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("row", { name: kvName });
    await expect(async () => {
      await page.reload();
      await expect(row).toContainText(/Expires in \d+ days/, { timeout: 2_000 });
    }).toPass({ timeout: 45_000 });
    await expect(row).not.toContainText("None yet");
    await expect(row).not.toContainText("Not yet verified");
    await openTab(page, /^Client secrets, 2$/);
    await expect(
      clientSecretRows(page, /^Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/),
    ).toContainText(`Current of ${named}`);
    await expect(clientSecretRows(page, "hr-portal")).toContainText("Unmanaged");
    await expect(pageHeader).toContainText("Partially managed · 1 unmanaged");
    await openTab(page, /^Rotation bindings/);
  });

  const refused = "lookout-fake-graph-refuses";
  await test.step("a first client secret Graph refuses: Graph's words, and nothing in the vault", async () => {
    const form = await createFresh(refused);
    await form.getByRole("button", { name: "Create", exact: true }).click();
    await expect(
      page.getByRole("status").filter({ hasText: `Created ${vaultFirst(org, refused)}.` }),
    ).toBeVisible();
    const row = page
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("row", { name: refused });
    await expect(async () => {
      await page.reload();
      await expect(row).toContainText("Its first rotation failed", { timeout: 2_000 });
    }).toPass({ timeout: 45_000 });
    await expect(row).toContainText("None yet");

    await row.getByRole("link", { name: refused }).click();
    await expect(page.getByRole("heading", { level: 1, name: refused })).toBeVisible();
    const main = page.getByRole("main");
    await expect(main.locator("header").first()).toContainText("No client secret yet");
    await expect(main).toContainText(
      "This Rotation binding has no client secret yet. Force a rotation once the cause below is fixed.",
    );
    // What Graph said, word for word, its markup shown as text.
    await expect(main).toContainText(
      "Microsoft Graph didn't create the client secret. Lookout tries again. Graph said: 400 Fake_AddPasswordRefused: The fake Graph refuses <b>addPassword</b> for lookout-fake-graph-refuses.",
    );
    await expect(main.locator("b")).toHaveCount(0);
    await expect(main).toContainText("Its first rotation failed. Lookout tries again.");
    expect(await axeInEachTheme(page, { exclude: 'nav[aria-label="Main"]' })).toEqual([]);

    // Activity says what was created, and what Graph said.
    await orgTab(page, "Audit log").click();
    for (const entry of [
      new RegExp(
        `Bound Contoso HR Portal to the Key Vault secret ${named}, starting with a new client secret`,
      ),
      new RegExp(
        `Created Contoso HR Portal’s first client secret for ${named} and wrote it to Key Vault`,
      ),
      new RegExp(
        `Bound Contoso HR Portal to the Key Vault secret ${vaultFirst(org, refused)}, starting with a new client secret`,
      ),
      /Graph said: 400 Fake_AddPasswordRefused/,
    ]) {
      await expect(page.getByRole("row").filter({ hasText: entry }).first()).toBeVisible();
    }
    // Each names the app registration and the binding as links to them.
    const first = page
      .getByRole("row")
      .filter({ hasText: /first client secret for/ })
      .first();
    await expect(
      first.getByRole("link", { name: "Contoso HR Portal, app registration" }),
    ).toBeVisible();
    await expect(first.getByRole("link", { name: `${named}, Rotation binding` })).toBeVisible();
  });

  await test.step("with no unmanaged client secret left, a new one is chosen, and created", async () => {
    // HR Portal's last unmanaged client secret is bound, adopted as it is.
    await page.goto(appUrl);
    await page.getByRole("button", { name: "Create a Rotation binding" }).click();
    let form = page.getByRole("form", { name: "Create a Rotation binding" });
    await form.getByLabel("Vault URI").fill(vaultUri);
    await form.getByLabel("Key Vault secret name").fill("hr-portal-adopted");
    await form.getByLabel(/This vault already holds its value/).check();
    await form.getByRole("button", { name: "Create", exact: true }).click();
    await expect(
      page
        .getByRole("status")
        .filter({ hasText: `Created ${vaultFirst(org, "hr-portal-adopted")}` }),
    ).toBeVisible();
    await expect(pageHeader).not.toContainText("unmanaged");

    await page.getByRole("button", { name: "Create a Rotation binding" }).click();
    form = page.getByRole("form", { name: "Create a Rotation binding" });
    const choice = form.getByRole("radiogroup", { name: "Client secret" });
    const existing = choice.getByRole("radio", { name: "An existing client secret" });
    await expect(existing).toBeDisabled();
    await expect(existing).toHaveAccessibleDescription(
      "This app registration has no unmanaged client secret.",
    );
    await expect(choice.getByRole("radio", { name: "A new client secret" })).toBeChecked();
    await expect(form.getByLabel(/already holds/)).toHaveCount(0);
    await form.getByLabel("Vault URI").fill(vaultUri);
    await form.getByLabel("Key Vault secret name").fill("hr-portal-fresh");
    expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
    await form.getByRole("button", { name: "Create", exact: true }).click();
    await expect(
      page.getByRole("status").filter({
        hasText: `Created ${vaultFirst(org, "hr-portal-fresh")}. Lookout is creating its first client secret`,
      }),
    ).toBeVisible();
    const row = page
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("row", { name: "hr-portal-fresh" });
    await expect(async () => {
      await page.reload();
      await expect(row).toContainText(/Expires in \d+ days/, { timeout: 2_000 });
    }).toPass({ timeout: 45_000 });
  });
});

test("a binding's page fits a phone and has no accessibility violations, whatever its state", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { row, named } = await bindHrPortal(page, "E2E Binding states");
  const path = await openBindingPage(page, row);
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
    // The one an interrupted rotation left, beside one a rotation replaced.
    "with a client secret an interrupted rotation left": {
      supersededClientSecrets: [
        {
          keyId: randomUUID(),
          clientSecretId: randomUUID(),
          displayName: `Lookout: ${kvName} 2026-11-26 · 1`,
          hint: "m3P",
          endAt: new Date(Date.now() + 170 * 24 * 60 * 60_000).toISOString(),
          cleanupAt: new Date(Date.now() + 170 * 24 * 60 * 60_000).toISOString(),
          addedAt: at,
          supersededAt: at,
          cleanupQueued: false,
          cleanupError: "Microsoft Graph didn't delete the client secret.",
          interruptedRotation: true,
        },
        {
          keyId: randomUUID(),
          clientSecretId: randomUUID(),
          displayName: "hr-portal-previous",
          hint: "Kp9",
          endAt: new Date(Date.now() + 8 * 24 * 60 * 60_000).toISOString(),
          cleanupAt: new Date(Date.now() + 8 * 24 * 60 * 60_000).toISOString(),
          addedAt: at,
          supersededAt: at,
          cleanupQueued: false,
          cleanupError: null,
          interruptedRotation: false,
        },
      ],
    },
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
          .getByRole("table", { name: `Client secrets of ${named}` })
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
          await expect.poll(() => pageWidth(page)).toBe(width);
          expect(await cutPills(page)).toEqual([]);
          expect(await pageAxeViolations(page)).toEqual([]);
        }
      }
      if (state === "with a client secret an interrupted rotation left") {
        const left = `Lookout: ${kvName} 2026-11-26 · 1`;
        await page.getByRole("button", { name: `Clean up ${left}` }).click();
        const dialog = page.getByRole("dialog", {
          name: `Delete the superseded client secret ${left}?`,
        });
        await expect(dialog).toContainText(
          "Left by an interrupted rotation: Lookout found no sign it reached Key Vault.",
        );
        for (const width of [1280, 390]) {
          await page.setViewportSize({ width, height: 844 });
          expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
        }
        await page.keyboard.press("Escape");
      }
    });
  }

  await test.step("the rail is beside the main column, and after it on a phone", async () => {
    patch = {};
    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(path);
    const rail = page.getByRole("complementary", { name: `About ${named}` });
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
    await expectRailBesideThenAfter(page, `About ${named}`);
  });
});

test("force the cleanup of a superseded client secret, typing the app registration's name", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { row, named } = await bindHrPortal(page, "E2E Cleanup");
  await openBindingPage(page, row);
  const main = page.getByRole("main");
  const secrets = page
    .getByRole("table", { name: `Client secrets of ${named}` })
    .locator("tbody > tr");

  // Only the superseded client secret offers it, never the current one.
  await expect(main.getByRole("button", { name: /^Clean up/ })).toHaveCount(1);
  await main.getByRole("button", { name: "Clean up hr-portal" }).click();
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
  await expect(main.getByRole("status")).toContainText(
    "Cleanup queued. Lookout deletes hr-portal from Entra within a minute",
  );

  // The worker deletes it from Entra: the binding no longer tracks it, and
  // the app registration no longer has it.
  await expect(async () => {
    await page.reload();
    // Until the page has loaded, it lists no superseded client secret either.
    await expect(main).toContainText("Active", { timeout: 2_000 });
    await expect(secrets).toHaveCount(1, { timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  await expect(main).toContainText("Active");
  await expect(secrets).toContainText(/Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/);

  // Both steps are audited.
  await orgTab(page, "Audit log").click();
  for (const entry of [
    /Forced the cleanup of the superseded client secret hr-portal of Contoso HR Portal/,
    /Deleted the superseded client secret hr-portal of Contoso HR Portal from Entra, as forced/,
  ]) {
    await expect(page.getByRole("row").filter({ hasText: entry })).toBeVisible();
  }
});

test("clean up a superseded client secret from the Client secrets table", async ({ page }) => {
  test.setTimeout(120_000);
  const { named } = await bindHrPortal(page, "E2E Table cleanup");
  await openTab(page, /^Client secrets/);
  const table = page.getByRole("table", { name: "Client secrets of Contoso HR Portal" });
  const supersededRow = clientSecretRows(page, "hr-portal");
  const currentRow = clientSecretRows(
    page,
    /^Lookout: contoso-hr-portal-client-secret \d{4}-\d{2}-\d{2}/,
  );

  // The current one says which binding it belongs to, and the superseded
  // one when it's cleaned up. Only the superseded one offers Clean up.
  await expect(currentRow).toContainText(`Current of ${named}`);
  await expect(supersededRow.getByText("Superseded", { exact: true })).toBeVisible();
  await expect(supersededRow).toContainText(/Cleanup in \d+ days/);
  await expect(table.getByRole("button", { name: /^Clean up/ })).toHaveCount(1);

  // The same dialog as the binding's page: it needs the app registration's
  // name, exactly.
  await supersededRow
    .getByRole("button", {
      name: `Clean up hr-portal of ${named}`,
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
  await expect(
    page
      .getByRole("tabpanel", { name: /^Client secrets/ })
      .getByRole("status")
      .filter({ hasText: "Cleanup queued. Lookout deletes hr-portal from Entra within a minute" }),
  ).toBeVisible();

  // The worker deletes it from Entra, so the table no longer lists it.
  await expect(async () => {
    await page.reload();
    await expect(currentRow).toHaveCount(1, { timeout: 2_000 });
    await expect(supersededRow).toHaveCount(0, { timeout: 2_000 });
  }).toPass({ timeout: 60_000 });
  await expect(page.getByRole("button", { name: /^Clean up/ })).toHaveCount(0);

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row").filter({
      hasText:
        /Deleted the superseded client secret hr-portal of Contoso HR Portal from Entra, as forced/,
    }),
  ).toBeVisible();
});

/** The page's WCAG 2.1 AA violations, once nothing on it is mid-animation. */
function pageAxeViolations(page: Page) {
  // The page, not the shell's sidebar around it, which has tests of its own.
  return axeViolations(page, { exclude: 'nav[aria-label="Main"]' });
}

/** How wide the page is, including anything that overflows it. */
function pageWidth(page: Page) {
  return page.evaluate(() => document.documentElement.scrollWidth);
}

/**
 * The pills on the page cut short, or, outside a table or a row of tabs, which
 * scroll sideways on their own, cut off by the edge of the page.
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
          if (p.closest("table, [role=tablist]")) return false;
          return p.getBoundingClientRect().right > document.documentElement.clientWidth + 1;
        })
        .map((p) => p.textContent),
    );
}

test("the master list and the Team's list say how many Rotation bindings an app registration has, and link to them", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { org } = await bindHrPortal(page, "E2E Binding hint");
  const name = "Contoso HR Portal";
  const lists = {
    "master list": `/o/${org.slug}/app-registrations`,
    "Team's list": await page
      .getByRole("main")
      .locator("header")
      .getByRole("link", { name: /^Payroll / })
      .getAttribute("href")
      .then((team) => `${team ?? ""}?tab=app-registrations`),
  };
  const row = page.getByRole("row", { name: /Contoso HR Portal/ });

  for (const [list, path] of Object.entries(lists)) {
    await test.step(`${list}: what the API counts`, async () => {
      await page.goto(path);
      await expect(row).toContainText("1 Rotation binding");
      await expect(row).not.toContainText(/attention|rotating/);
      await row.getByRole("link", { name: `1 Rotation binding of ${name}`, exact: true }).click();
      await expect(page.getByRole("heading", { name, level: 1 })).toBeVisible();
      await expect(page.getByRole("tab", { name: "Rotation bindings, 1" })).toHaveAttribute(
        "aria-selected",
        "true",
      );
    });
  }
  await test.step("an unclaimed one with none says nothing of them", async () => {
    await page.goto(lists["master list"]);
    await expect(row).toContainText("1 Rotation binding");
    await expect(page.getByRole("row", { name: /Contoso Payroll API/ })).not.toContainText(
      "Rotation binding",
    );
    await expect(page.getByText("No Rotation bindings")).toHaveCount(0);
  });

  // The rest as the API would count more, in other states.
  let counts = { total: 6, needingAttention: 3, rotating: 1 };
  let displayName = name;
  await page.route(
    (url) => url.pathname === `/api/v1/orgs/${org.slug}/app-registrations`,
    async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as {
        appRegistrations: { displayName: string; rotationBindings: object }[];
      };
      for (const app of body.appRegistrations) {
        if (app.displayName === name) Object.assign(app, { rotationBindings: counts, displayName });
      }
      await route.fulfill({ response, json: body });
    },
  );
  for (const [list, path] of Object.entries(lists)) {
    await test.step(`${list}: several, some needing attention`, async () => {
      counts = { total: 6, needingAttention: 3, rotating: 1 };
      displayName = name;
      await page.goto(path);
      await expect(row).toContainText("6 Rotation bindings · 1 rotating");
      await expect(row.getByText("3 need attention", { exact: true })).toBeVisible();
      await row
        .getByRole("link", {
          name: `6 Rotation bindings of ${name}, 3 need attention`,
          exact: true,
        })
        .click();
      await expect(page.getByRole("tab", { name: /^Rotation bindings/ })).toHaveAttribute(
        "aria-selected",
        "true",
      );
    });

    await test.step(`${list}: fits, and has no accessibility violations, at every width`, async () => {
      counts = { total: 128, needingAttention: 112, rotating: 16 };
      displayName = `${name} ${"eu-west-production-".repeat(4)}`;
      await page.setViewportSize({ width: 1440, height: 1600 });
      await page.goto(path);
      await expect(row).toContainText("128 Rotation bindings · 16 rotating");
      const pill = row.getByText("112 need attention", { exact: true });
      for (const theme of themes) {
        await page.emulateMedia({ colorScheme: theme });
        for (const width of [1440, 1280, 1024, 800, 390, 320]) {
          await page.setViewportSize({ width, height: 1600 });
          await expect.poll(() => pageWidth(page)).toBe(width);
          expect(await cutPills(page)).toEqual([]);
          // The pill is whole, inside its cell and clear of the columns beside
          // it, and the app registration's name is still readable.
          await expect(pill).toBeInViewport({ ratio: 1 });
          const fit = await pill.evaluate((a) => {
            const cell = a.closest("td") as HTMLElement;
            const link = cell.querySelector("a") as HTMLElement;
            return {
              over: a.getBoundingClientRect().right - cell.getBoundingClientRect().right,
              name: link.clientWidth,
              cut: [...cell.querySelectorAll("span")]
                .filter((el) => el.clientWidth > 0 && el.scrollWidth > el.clientWidth + 1)
                .filter((el) => el.textContent.includes("rotating"))
                .map((el) => el.textContent),
              // The Pill, the count's link and each unbreakable part of the
              // line with less than 24px of the cell's content to spare.
              tight: [
                a,
                ...cell.querySelectorAll(
                  "a[aria-label], span:has(> a[aria-label]) ~ .whitespace-nowrap",
                ),
              ]
                .filter((el) => el.getClientRects().length > 0)
                .map((el) => ({
                  text: el.textContent,
                  spare:
                    cell.getBoundingClientRect().right -
                    parseFloat(getComputedStyle(cell).paddingRight) -
                    el.getBoundingClientRect().right,
                }))
                .filter((el) => el.spare < 24),
            };
          });
          expect(fit.cut).toEqual([]);
          // On the smallest phone, room to spare for fonts that render wider,
          // as Linux's do in CI.
          if (width === 320) expect(fit.tight).toEqual([]);
          expect(fit.over).toBeLessThanOrEqual(0);
          expect(fit.name).toBeGreaterThanOrEqual(64);
          // It's under the name at every width: a Pill never shares a line
          // with a name (direction.md, Names).
          const [pillBox, nameBox] = [
            await pill.boundingBox(),
            await row.getByRole("link", { name: /^Contoso HR Portal/ }).boundingBox(),
          ];
          const under = (pillBox?.y ?? 0) >= (nameBox?.y ?? 0) + (nameBox?.height ?? 0);
          expect(under).toBe(true);
          if (width !== 800) expect(await pageAxeViolations(page)).toEqual([]);
        }
      }
      await page.emulateMedia({ colorScheme: null });
      await page.setViewportSize({ width: 1280, height: 800 });
    });
  }
});

/** A Rotation binding, as the API returns it. */
interface Bound {
  id: string;
  keyVaultSecretName: string;
  currentClientSecret: { keyId: string; endAt: string };
}

const vaultId = "1a2b3c4d-0000-4000-8000-000000000001";
const day = 24 * 60 * 60 * 1000;

/**
 * The Rotation bindings, in each state, that stand in for HR Portal's one,
 * bound, whose ID the first keeps.
 */
function bindingsInEachState(bound: Bound): Record<string, object[]> {
  const now = Date.now();
  const at = (days: number) => new Date(now + days * day).toISOString();
  const binding = (n: number, keyVaultSecretName: string, over: object = {}) => ({
    ...bound,
    id: n === 0 ? bound.id : `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`,
    keyVaultSecretName,
    ...over,
  });
  const onVault = { registeredVault: { id: vaultId, name: "Payments production" } };
  const expiring = (days: number) => ({
    currentClientSecret: { ...bound.currentClientSecret, endAt: at(days) },
  });
  const rotating = {
    rotationQueued: true,
    rotation: { startedAt: at(0), createdAt: at(0), writesAt: at(0.008), writeNow: null },
    ...expiring(29),
  };
  const failing = {
    state: "failing",
    consecutiveFailures: 5,
    failingSince: at(-3),
    lastError: "Key Vault returned 403 Forbidden.",
    ...expiring(9),
  };
  const mixed = [
    binding(0, "contoso-payroll-api-production-client-secret"),
    binding(1, "payroll-reporting-client-secret", rotating),
    binding(2, "payroll-ledger-sync-client-secret", failing),
    binding(3, "payroll-archive-client-secret", { state: "paused", pausedAt: at(-5) }),
    binding(4, "payroll-sso-client-secret", onVault),
    binding(5, "payroll-webhook-client-secret", {
      state: "broken",
      brokenAt: at(-2),
      currentClientSecret: null,
    }),
  ];
  return {
    none: [],
    "one, healthy": [binding(0, kvName)],
    mixed,
    "many, with long names": Array.from({ length: 12 }, (_, n) =>
      binding(n, `contoso-payroll-${"eu-west-production-".repeat(5)}${String(n)}-client-secret`, {
        ...(n === 1 ? { ...rotating, ...onVault } : {}),
        ...(n === 2 ? { ...failing, rotationQueued: true } : {}),
        ...(n === 3
          ? { registeredVault: { id: vaultId, name: `Payments ${"production ".repeat(8)}` } }
          : {}),
        ...(n === 4 ? { invalidReason: "The Lifetime is over the Entra tenant’s limit." } : {}),
        ...(n === 5 ? { rotationQueued: true } : {}),
        ...(n === 6
          ? {
              consecutiveFailures: 3,
              lastError: "Key Vault returned 403 Forbidden. Grant Key Vault Secrets Officer.",
              rotationQueued: true,
            }
          : {}),
        ...(n === 7 ? { warning: "Lookout hasn't written to this Key Vault secret yet." } : {}),
      }),
    ),
  };
}

/** A Registered vault that's failing Lookout's checks, as the API lists it. */
const failingVault = {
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
  failingSince: "2026-11-22T21:40:00Z",
  lastTest: null,
  lastWrittenAt: null,
  createdAt: "2026-11-20T09:00:00Z",
};

/** What an app registration's page shows, of what the API returns. */
interface Detail {
  appRegistration: Record<string, unknown>;
  bindings: object[];
  canManageBindings: boolean;
  canEditNotes: boolean;
  canSeeActivity: boolean;
  claimRequests: object[];
}

/**
 * Has the app registration page show what change makes of what the API
 * returns, with a Registered vault that's failing its checks. It returns the
 * page's path, and its bindings' own, as the API returned them.
 */
async function patchDetail(page: Page, change: (detail: Detail) => void) {
  const path = new URL(page.url()).pathname;
  const api = `/api/v1${path.replace(/^\/o\//, "/orgs/")}`;
  const { bindings } = (await (await page.request.get(api)).json()) as { bindings: Bound[] };
  await page.route(
    (url) => url.pathname === api,
    async (route) => {
      const response = await route.fetch();
      const body = (await response.json()) as Detail;
      change(body);
      await route.fulfill({ response, json: body });
    },
  );
  await page.route(
    (url) => url.pathname.startsWith("/api/") && url.pathname.endsWith("/key-vaults"),
    async (route) => {
      if (route.request().url().includes("/teams/")) return route.continue();
      return route.fulfill({ json: { vaults: [failingVault] } });
    },
  );
  const [bound] = bindings;
  if (!bound) throw new Error("HR Portal has no Rotation binding");
  return { path, bound };
}

/** Each row of the bindings table: its top in the window, and its height. */
function rowBoxes(page: Page) {
  return page
    .getByRole("table", { name: /^Rotation bindings of/ })
    .locator("tbody > tr")
    .evaluateAll((rows) =>
      rows.map((r) => {
        const { top, height, bottom } = r.getBoundingClientRect();
        return { top, height, bottom };
      }),
    );
}

test("the app registration page's tabs fit a phone and have no accessibility violations, whatever its state", async ({
  page,
}) => {
  test.setTimeout(240_000);
  await bindHrPortal(page, "E2E App page");
  let change: (detail: Detail) => void = () => undefined;
  const { path, bound } = await patchDetail(page, (detail) => {
    change(detail);
  });
  const bindings = bindingsInEachState(bound);
  const all = (d: Detail) => {
    d.bindings = bindings.mixed ?? [];
  };
  const readOnly = (d: Detail) => {
    all(d);
    d.canManageBindings = false;
    d.canEditNotes = false;
  };

  /** Opens tab, and checks it in both themes, on a desktop and on a phone. */
  async function check(tab: string, ready: Locator) {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(tab === "" ? path : `${path}?tab=${tab}`);
    await expect(ready).toBeVisible();
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      for (const width of [1280, 1024, 390]) {
        await page.setViewportSize({ width, height: 844 });
        await expect.poll(() => pageWidth(page)).toBe(width);
        expect(await cutPills(page)).toEqual([]);
        if (width !== 1024) expect(await pageAxeViolations(page)).toEqual([]);
      }
    }
  }

  const table = page.getByRole("table", { name: "Rotation bindings of Contoso HR Portal" });
  for (const [state, shown] of Object.entries(bindings)) {
    await test.step(`bindings: ${state}`, async () => {
      change = (d) => {
        d.bindings = shown;
      };
      await check(
        "",
        shown.length === 0
          ? page.getByText("No Rotation bindings yet")
          : table.getByRole("row").nth(shown.length),
      );
    });
  }
  for (const [who, shown] of [
    ["a Team member", readOnly],
    [
      "anyone else",
      (d: Detail) => {
        readOnly(d);
        d.canSeeActivity = false;
      },
    ],
    [
      "one deleted in Entra",
      (d: Detail) => {
        all(d);
        d.appRegistration.deletedInEntraAt = new Date().toISOString();
      },
    ],
    [
      "one Lookout can't write to",
      (d: Detail) => {
        all(d);
        d.appRegistration.writeAccess = false;
      },
    ],
  ] as const) {
    await test.step(`bindings: ${who}`, async () => {
      change = shown;
      await check("", table.getByRole("row").nth(6));
      await expect(page.getByRole("button", { name: "Create a Rotation binding" })).toHaveCount(0);
      await expect(table.getByRole("button")).toHaveCount(0);
    });
  }
  await test.step("bindings: unclaimed", async () => {
    change = (d) => {
      d.bindings = [];
      d.appRegistration.teamId = null;
      d.appRegistration.teamName = null;
      d.canManageBindings = false;
    };
    await check("", page.getByText("Claim it for a Team before binding"));
  });
  await test.step("bindings: a connection's", async () => {
    change = (d) => {
      d.bindings = [];
      d.appRegistration.isEntraConnection = true;
      d.appRegistration.teamId = null;
    };
    await check("", page.getByText(/rotates its client secret itself and keeps it encrypted/));
    await expect(page.getByRole("tab").first()).toHaveText("Client secret rotation");
  });
  for (const [tab, ready] of [
    ["client-secrets", page.getByRole("table", { name: "Client secrets of Contoso HR Portal" })],
    ["certificates", page.getByRole("table", { name: "Certificates of Contoso HR Portal" })],
    ["details", page.getByText("Application (client) ID")],
    ["activity", page.getByRole("table", { name: "Activity of Contoso HR Portal" })],
  ] as const) {
    await test.step(tab, async () => {
      change = all;
      await check(tab, ready);
    });
  }
  await test.step("details: with no Entra owners, and Lookout not one of them", async () => {
    await page.route(
      (url) => url.pathname.endsWith("/entra-tenants"),
      async (route) => {
        const response = await route.fetch();
        const body = (await response.json()) as {
          entraTenants: { writeMode: { mode: string } }[];
        };
        for (const t of body.entraTenants) t.writeMode.mode = "owned_only";
        await route.fulfill({ response, json: body });
      },
    );
    change = (d) => {
      d.appRegistration.ownerObjectIds = [];
    };
    await check("details", page.getByText(/Lookout’s Entra connection isn’t one of them/));
  });

  await test.step("with the Notes being edited, on a phone", async () => {
    change = all;
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`${path}?tab=client-secrets`);
    await page.getByRole("button", { name: "Add a Note on the client secret hr-portal" }).click();
    await expect(page.getByRole("form", { name: /^Edit the Note on/ })).toBeVisible();
    await expect.poll(() => pageWidth(page)).toBe(390);
    await page.goto(`${path}?tab=details`);
    await page.getByRole("button", { name: "Add a Note on Contoso HR Portal" }).click();
    await expect(page.getByRole("form", { name: /^Edit the Note on/ })).toBeVisible();
    await expect.poll(() => pageWidth(page)).toBe(390);
  });
});

test("a person lands on the Rotation bindings: they're in the first screen, a row each", async ({
  page,
}) => {
  test.setTimeout(150_000);
  await bindHrPortal(page, "E2E First screen");
  let shown: object[] = [];
  const { path, bound } = await patchDetail(page, (d) => {
    d.bindings = shown;
  });
  const bindings = bindingsInEachState(bound);

  await test.step("at 1280x800, with six, in every state", async () => {
    shown = bindings.mixed ?? [];
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(path);
    await expect(page.getByText("1 writes to a vault that’s failing")).toBeVisible();
    const rows = await rowBoxes(page);
    expect(rows).toHaveLength(6);
    expect(rows.filter((r) => r.bottom <= 800).length).toBeGreaterThanOrEqual(3);
    for (const r of rows) {
      expect(r.height).toBeGreaterThan(56);
      expect(r.height).toBeLessThanOrEqual(68);
    }
  });

  await test.step("at 1280x800, with twelve, whose long names are cut short", async () => {
    shown = bindings["many, with long names"] ?? [];
    await page.goto(path);
    await expect(page.getByRole("tab", { name: "Rotation bindings, 12" })).toBeVisible();
    const rows = await rowBoxes(page);
    expect(rows.filter((r) => r.bottom <= 800).length).toBeGreaterThanOrEqual(3);
    // The seventh's last rotation failed, which takes a second line to say.
    for (const [n, r] of rows.entries()) expect(r.height).toBeLessThanOrEqual(n === 6 ? 80 : 68);
    // Named by what's seen, then its vault.
    const link = page.getByRole("link", { name: /^contoso-payroll-eu-west.*-0-client-secret, / });
    expect(await link.evaluate((a) => a.scrollWidth > a.clientWidth)).toBe(true);
    await expect(link).toHaveAttribute("title", /-0-client-secret$/);
    // Cut short, it's still on one line; and nothing scrolls sideways, even in the table.
    const box = await link.boundingBox();
    expect(box?.height).toBeLessThan(24);
    await expect(page.getByRole("region", { name: /^Rotation bindings of/ })).toHaveCount(0);
  });

  await test.step("at 1024 and 820, no taller than its name and its State need", async () => {
    for (const width of [1024, 820]) {
      await page.setViewportSize({ width, height: 800 });
      for (const state of ["mixed", "many, with long names"]) {
        shown = bindings[state] ?? [];
        await page.goto(path);
        await expect(
          page.getByRole("tab", { name: `Rotation bindings, ${String(shown.length)}` }),
        ).toBeVisible();
        await expect(page.getByText("Vault failing", { exact: true }).first()).toBeVisible();
        // Not the phone's layout.
        await expect(page.getByRole("columnheader", { name: "State" })).toBeVisible();
        const rows = await rowBoxes(page);
        // A line of name more than at 1280, or two for a very long one.
        const tallest = state === "mixed" ? 86 : 106;
        for (const r of rows) expect(r.height).toBeLessThanOrEqual(tallest);
        // The State column adds nothing to them, but with three Pills.
        const lines = await page
          .getByRole("table", { name: /^Rotation bindings of/ })
          .locator("tbody > tr > td:nth-child(2) > span")
          .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().height));
        expect(lines.filter((h) => h > 34)).toEqual([]);
        await expect(page.getByRole("region", { name: /^Rotation bindings of/ })).toHaveCount(0);
      }
    }
  });

  await test.step("names that differ only at their ends are told apart at any width", async () => {
    const base = bindings.mixed?.[1] ?? {};
    const envs = ["development", "staging", "production", "production-eu"];
    // One of them rotating, so the actions take the most room they do.
    shown = envs.map((env, n) => ({
      ...base,
      ...(n === 0 ? {} : { rotation: null, rotationQueued: false }),
      id: `00000000-0000-4000-8000-00000000010${String(n)}`,
      keyVaultSecretName: `contoso-payroll-reporting-service-${env}`,
    }));
    for (const width of [1280, 1024, 820, 390, 320]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(path);
      const links = page.getByRole("link", { name: /^contoso-payroll-reporting-service-/ });
      await expect(links).toHaveCount(4);
      await expect(page.getByRole("button", { name: /^Write now to/ })).toBeVisible();
      // The end of each is drawn inside its link, which hides what's outside.
      const ends = await links.evaluateAll((as) =>
        as.map((a) => {
          const text = a.firstChild as Text;
          const range = document.createRange();
          range.setStart(text, text.length - 3);
          range.setEnd(text, text.length);
          const end = range.getBoundingClientRect();
          const box = a.getBoundingClientRect();
          return end.right <= box.right + 1 && end.bottom <= box.bottom + 1;
        }),
      );
      expect(ends, `at ${String(width)}px`).toEqual([true, true, true, true]);
    }
  });

  await test.step("a long unbroken word in an error widens nothing, nor does a Pill at 320", async () => {
    const host = `${"kvcontosopayrollproduction".repeat(4)}.vault.azure.net`;
    const [first, ...rest] = bindings.mixed ?? [];
    shown = [
      {
        ...first,
        consecutiveFailures: 3,
        lastError: `${host} refused Lookout. Grant it Key Vault Secrets Officer, then try again.`,
        vaultUri: `https://${host}/`,
      },
      ...rest,
    ];
    for (const width of [1280, 1024, 820, 390, 320]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(path);
      const line = page.getByText(/^Last rotation failed, 3 in a row/);
      await expect(line).toBeVisible();
      // Two lines of it at most.
      expect((await line.boundingBox())?.height).toBeLessThanOrEqual(33);
      await expect(page.getByRole("region", { name: /^Rotation bindings of/ })).toHaveCount(0);
      await expect.poll(() => pageWidth(page)).toBe(width);
      const over = await page
        .getByRole("table", { name: /^Rotation bindings of/ })
        .locator(".rounded-pill")
        .evaluateAll((pills) =>
          pills
            .filter((p) => {
              const cell = p.closest("td")?.getBoundingClientRect();
              return cell && p.getBoundingClientRect().right > cell.right;
            })
            .map((p) => p.textContent),
        );
      expect(over).toEqual([]);
    }
  });

  await test.step("at 390x844, with six, in every state", async () => {
    shown = bindings.mixed ?? [];
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(path);
    await expect(page.getByText("1 writes to a vault that’s failing")).toBeVisible();
    await expect.poll(async () => (await rowBoxes(page))[0]?.height).toBeGreaterThan(100);
    const rows = await rowBoxes(page);
    expect(rows[0]?.bottom).toBeLessThanOrEqual(844);
    await expect(page.getByRole("columnheader", { name: "State" })).toHaveCount(0);
  });
});

test("?binding= marks a binding's row, which the filter keeps, and the keyboard works the table", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const { org } = await bindHrPortal(page, "E2E Marked");
  // Each is named vault first, by its unregistered vault's host (#398).
  const named = (name: string) => vaultFirst(org, name);
  // A row's link: what's seen, then its vault.
  const linkName = (name: string) => `${name}, e2e-${org.suffix.slice(-8)}.vault.azure.net`;
  let shown: { id: string; keyVaultSecretName: string }[] = [];
  const { path, bound } = await patchDetail(page, (d) => {
    d.bindings = shown;
  });
  const table = page.getByRole("table", { name: "Rotation bindings of Contoso HR Portal" });
  const marked = table.locator('tr[aria-current="true"]');
  const bindings = bindingsInEachState(bound) as Record<string, typeof shown>;

  await test.step("a row past the first screen is scrolled to, and marked in both themes", async () => {
    shown = bindings["many, with long names"] ?? [];
    const last = shown.at(-1);
    if (!last) throw new Error("no bindings");
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 600 });
      await page.goto(`${path}?tab=details&binding=${last.id}`);
      await expect(marked).toContainText(last.keyVaultSecretName);
      await expect(marked).toBeInViewport({ ratio: 0.9 });
      await expect(page).toHaveURL(path);
      await expect.poll(() => pageWidth(page)).toBe(width);
      for (const theme of themes) {
        await page.emulateMedia({ colorScheme: theme });
        expect(await pageAxeViolations(page)).toEqual([]);
        // Past the scroll, the first cell has the accent bar on its left.
        expect(
          await marked
            .locator("td")
            .first()
            .evaluate((td) => getComputedStyle(td).boxShadow),
        ).toContain("inset");
      }
    }
  });

  await test.step("it's scrolled to once: not on coming back to the tab, nor on resizing", async () => {
    const scroll = () => page.evaluate(() => window.scrollY);
    for (const [width, other] of [
      [390, 360],
      [1280, 900],
    ] as const) {
      await page.setViewportSize({ width, height: 600 });
      await page.goto(`${path}?binding=${shown.at(-1)?.id ?? ""}`);
      await expect(marked).toBeInViewport({ ratio: 0.9 });
      await page.evaluate(() => {
        window.scrollTo(0, 0);
      });
      await openTab(page, /^Details/);
      await openTab(page, /^Rotation bindings/);
      await expect(marked).toBeVisible();
      await page.waitForTimeout(300);
      expect(await scroll()).toBe(0);
      await page.setViewportSize({ width: other, height: 600 });
      await page.waitForTimeout(300);
      expect(await scroll()).toBe(0);
      await expect(marked).toHaveCount(1);
    }
  });

  await test.step("the filter keeps it", async () => {
    shown = bindings.mixed ?? [];
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`${path}?binding=${bound.id}`);
    await expect(marked).toHaveCount(1);
    const only = page.getByRole("button", { name: "Show only those" });
    await only.focus();
    await page.keyboard.press("Enter");
    await expect(table.locator("tbody > tr")).toHaveCount(4);
    await expect(marked).toContainText("contoso-payroll-api-production-client-secret");
    const status = page.getByRole("status").filter({ hasText: "of 6 Rotation bindings" });
    await expect(status).toHaveText("4 of 6 Rotation bindings · 3 need attention");
    expect(await pageAxeViolations(page)).toEqual([]);
    await expect(page.getByRole("button", { name: "Show all" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(table.locator("tbody > tr")).toHaveCount(6);
  });

  await test.step("one that's not there is no matter", async () => {
    await page.goto(`${path}?binding=${randomUUID()}`);
    await expect(table.locator("tbody > tr")).toHaveCount(6);
    await expect(marked).toHaveCount(0);
    await expect(page).toHaveURL(path);
  });

  await test.step("Tab goes from the tabs through the rows, and the arrows move in each", async () => {
    await page.goto(path);
    await page.getByRole("tab", { name: "Rotation bindings, 6" }).focus();
    await page.keyboard.press("ArrowRight");
    await expect(page.getByRole("tab", { name: /^Client secrets/ })).toBeFocused();
    // The arrows only move focus: the tab they pass isn't opened.
    await expect(page.getByRole("tab", { name: "Rotation bindings, 6" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page).toHaveURL(path);
    await page.keyboard.press("ArrowLeft");
    await expect(page.getByRole("tab", { name: "Rotation bindings, 6" })).toBeFocused();
    const reached: string[] = [];
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press("Tab");
      reached.push(
        await page.evaluate(() => {
          const el = document.activeElement;
          return el?.getAttribute("aria-label") ?? el?.textContent ?? "";
        }),
      );
    }
    // After the panel itself.
    expect(reached.slice(1)).toEqual([
      "Show only those",
      linkName("contoso-payroll-api-production-client-secret"),
      `More actions for ${named("contoso-payroll-api-production-client-secret")}`,
      linkName("payroll-reporting-client-secret"),
      `Write now to ${named("payroll-reporting-client-secret")}`,
      `More actions for ${named("payroll-reporting-client-secret")}`,
      linkName("payroll-ledger-sync-client-secret"),
    ]);
    const more = page.getByRole("button", {
      name: `More actions for ${named("payroll-webhook-client-secret")}`,
    });
    await more.focus();
    await page.keyboard.press("Enter");
    const menu = page.getByRole("menu", {
      name: `More actions for ${named("payroll-webhook-client-secret")}`,
    });
    await expect(menu.getByRole("menuitem")).toHaveText([
      "Open",
      "Repair…",
      "Force rotation…",
      "Edit…",
    ]);
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await pageAxeViolations(page)).toEqual([]);
    }
    await page.keyboard.press("ArrowDown");
    await expect(menu.getByRole("menuitem", { name: "Repair…" })).toBeFocused();
    // The table reloads itself meanwhile, as one of them rotates.
    await page.waitForResponse((r) => r.url().endsWith(path.replace(/^\/o\//, "/orgs/")));
    await expect(menu.getByRole("menuitem", { name: "Repair…" })).toBeFocused();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", {
      name: `Repair the Rotation binding ${named("payroll-webhook-client-secret")}`,
    });
    await expect(dialog).toBeVisible();
    await page.waitForResponse((r) => r.url().endsWith(path.replace(/^\/o\//, "/orgs/")));
    await expect(dialog).toBeVisible();
    expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);
    await page.keyboard.press("Escape");
    await expect(more).toBeFocused();

    // The header's menu too.
    const header = page.getByRole("button", { name: "More actions for Contoso HR Portal" });
    await header.focus();
    await page.keyboard.press("Enter");
    await expect(
      page.getByRole("menuitem", { name: "Subscribe to Contoso HR Portal" }),
    ).toBeFocused();
    expect(await pageAxeViolations(page)).toEqual([]);
    await page.keyboard.press("Escape");
    await expect(header).toBeFocused();
  });

  await test.step("its dialogs have no accessibility violations", async () => {
    const row = table.getByRole("row", { name: "contoso-payroll-api-production-client-secret" });
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      for (const [item, name] of [
        ["Edit…", /^Edit the Rotation binding e2e-.+ \/ contoso-payroll-api/],
        ["Force rotation…", /^Force a rotation e2e-.+ \/ contoso-payroll-api/],
      ] as const) {
        await choose(row, item);
        await expect(page.getByRole("dialog", { name })).toBeVisible();
        expect(await pageAxeViolations(page)).toEqual([]);
        await page.keyboard.press("Escape");
        await expect(row.getByRole("button", { name: /^More actions/ })).toBeFocused();
      }
    }
  });
});

test("a Team's defaults change no Rotation binding that exists, which say what a new one would use", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { org, row, named } = await bindHrPortal(page, "E2E Team defaults");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  const bindingPath = await openBindingPage(page, row);
  const details = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Details", exact: true }) });
  await expect(details).toContainText("Rotation30 days before expiry");
  await expect(details).not.toContainText("New bindings use");

  await test.step("a Team owner sets the Team's rotation threshold", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Defaults" }).click();
    const form = page.getByRole("form", { name: `Team defaults of ${team}` });
    const threshold = form.getByRole("textbox", { name: "Rotation" });
    await expect(threshold).toHaveAttribute("placeholder", "Organization default: 30");
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await axeViolations(page, { include: '[role="tabpanel"]' }), theme).toEqual([]);
    }
    await page.emulateMedia({ colorScheme: null });
    await threshold.fill("21");
    await expect(form).toContainText("Not saved yet.");
    await form
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(form.getByRole("status")).toHaveText("Saved 1 change.");
    await page.reload();
    await page.getByRole("tab", { name: "Defaults" }).click();
    await expect(
      page
        .getByRole("form", { name: `Team defaults of ${team}` })
        .getByRole("textbox", { name: "Rotation" }),
    ).toHaveValue("21");
  });

  await test.step("the binding keeps its own, and its page and dialog say what a new one would use", async () => {
    await page.goto(bindingPath);
    await expect(details).toContainText("Rotation30 days before expiryNew bindings use 21 days.");
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await pageAxeViolations(page), theme).toEqual([]);
    }
    await page.emulateMedia({ colorScheme: null });
    await page.getByRole("button", { name: `Edit ${named}` }).click();
    const form = page.getByRole("form", { name: `Edit ${named}` });
    await expect(form.getByRole("textbox", { name: "Rotation" })).toHaveValue("30");
    await expect(form).toContainText("New bindings use 21 days.");
    await page.keyboard.press("Escape");
  });

  await test.step("the Team's Activity records the change", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Activity" }).click();
    await expect(
      page.getByText(
        `Changed the ${team} Team’s defaults: Rotation Organization default → 21 days`,
      ),
    ).toBeVisible();
  });

  await test.step("a link in the dialog fills in what a new one would use, and saves", async () => {
    await page.goto(bindingPath);
    const edit = page.getByRole("button", { name: `Edit ${named}` });
    const form = page.getByRole("form", { name: `Edit ${named}` });
    const rotation = form.getByRole("textbox", { name: "Rotation" });
    await edit.click();
    await rotation.fill("25");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(details).toContainText("Rotation25 days before expiryNew bindings use 21 days.");
    await edit.click();
    await form.getByRole("button", { name: "Use 21 days for the Rotation" }).click();
    await expect(rotation).toHaveValue("21");
    await expect(rotation).toBeFocused();
    await form.getByRole("button", { name: "Save" }).click();
    await expect(details).toContainText("Rotation21 days before expiry");
    await expect(details).not.toContainText("New bindings use");
  });

  await test.step("and one on the Team's Defaults tab goes back to the Organization default", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Defaults" }).click();
    const form = page.getByRole("form", { name: `Team defaults of ${team}` });
    await form.getByRole("button", { name: "Follow the Organization default" }).click();
    await expect(form.getByRole("textbox", { name: "Rotation" })).toHaveValue("");
    await form
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(form.getByRole("status")).toHaveText("Saved 1 change.");
    await page.goto(bindingPath);
    await expect(details).toContainText("Rotation21 days before expiryNew bindings use 30 days.");
  });
});

test("a Team Lock holds for new bindings and edits, and leaves the bindings that exist", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { org, row, named } = await bindHrPortal(page, "E2E Team Lock");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  const bindingPath = await openBindingPage(page, row);
  const details = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Details", exact: true }) });

  await test.step("the binding has another rotation threshold than its Team", async () => {
    await page.getByRole("button", { name: `Edit ${named}` }).click();
    const form = page.getByRole("form", { name: `Edit ${named}` });
    await form.getByRole("textbox", { name: "Rotation" }).fill("25");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(page.getByRole("status").filter({ hasText: `Saved ${named}.` })).toBeVisible();
    await expect(details).toContainText("Rotation25 days before expiryNew bindings use 30 days.");
  });

  await test.step("a Team owner Locks the Team's", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Defaults" }).click();
    const form = page.getByRole("form", { name: `Team defaults of ${team}` });
    await form.getByRole("checkbox", { name: "Lock the rotation" }).check();
    // A Lock holds the value in force until another is typed.
    await expect(form.getByRole("textbox", { name: "Rotation" })).toHaveValue("30");
    await form.getByRole("textbox", { name: "Rotation" }).fill("21");
    await expect(form.getByText(/clears/)).toHaveCount(0);
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await axeViolations(page, { include: '[role="tabpanel"]' }), theme).toEqual([]);
    }
    await page.emulateMedia({ colorScheme: null });
    await form
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(form.getByRole("status")).toHaveText("Saved 2 changes.");
    await expect(form.getByRole("checkbox", { name: "Lock the rotation" })).toBeChecked();
  });

  await test.step("the binding keeps its own, and its dialog can only take the Lock's", async () => {
    await page.goto(bindingPath);
    await expect(details).toContainText(
      `Rotation25 days before expiryNew bindings use 21 days, Locked by ${team}.`,
    );
    await page.getByRole("button", { name: `Edit ${named}` }).click();
    const form = page.getByRole("form", { name: `Edit ${named}` });
    const rotation = form.getByRole("textbox", { name: "Rotation" });
    await expect(rotation).toBeDisabled();
    await expect(rotation).toHaveValue("25");
    await expect(form).toContainText(
      `New bindings use 21 days, Locked by the ${team} Team’s defaults. This binding can keep 25 days.`,
    );
    await expect(form.getByRole("link", { name: `${team} Team’s defaults` })).toBeVisible();
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await axeViolations(page, { include: '[role="dialog"]' }), theme).toEqual([]);
    }
    await page.emulateMedia({ colorScheme: null });
    await form.getByRole("button", { name: "Use 21 days for the Rotation" }).click();
    await expect(rotation).toHaveValue("21");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(details).toContainText("Rotation21 days before expiry");
    await expect(details).not.toContainText("New bindings use");
  });

  await test.step("the Team's Activity records the Lock, which cleared nothing", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Activity" }).click();
    await expect(
      page.getByText(
        `Changed the ${team} Team’s defaults: Rotation Organization default → 21 days, Locked`,
      ),
    ).toBeVisible();
    await expect(page.getByRole("row").filter({ hasText: /cleared/ })).toHaveCount(0);
  });
});

test("a Team's Locked default Key Vault is where new bindings go, until the vault is removed", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = await claimHrPortal(page, "E2E Team vault");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  const vaultUri = `https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`;

  await test.step("an Organization admin registers a vault for the Team", async () => {
    await orgTab(page, "Key Vaults").click();
    await page.getByRole("button", { name: "Register a vault" }).click();
    const form = page.getByRole("form", { name: "Register a vault" });
    await form.getByLabel("Name").fill("Payments production");
    await form.getByLabel("Vault URI").fill(vaultUri);
    await form.getByLabel("Connection").selectOption({ label: `Contoso ${org.slug}` });
    await form.getByRole("combobox", { name: "Add a Team" }).fill(team);
    await page.getByRole("option", { name: team }).click();
    await form.getByRole("button", { name: "Test and register" }).click();
    await expect(form).toBeHidden();
  });

  await test.step("a Team owner makes it the Team's default, and Locks it", async () => {
    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Defaults" }).click();
    const form = page.getByRole("form", { name: `Team defaults of ${team}` });
    const picker = form.getByRole("radiogroup", { name: "Key Vault for new Rotation bindings" });
    await expect(picker.getByRole("radio", { name: /No default/ })).toBeChecked();
    await picker.getByRole("radio", { name: /Payments production/ }).check();
    await form.getByRole("checkbox", { name: "Lock the Key Vault" }).check();
    for (const theme of themes) {
      await page.emulateMedia({ colorScheme: theme });
      expect(await axeViolations(page, { include: '[role="tabpanel"]' }), theme).toEqual([]);
    }
    await page.emulateMedia({ colorScheme: null });
    await form
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(form.getByRole("status")).toHaveText("Saved 2 changes.");
  });

  await test.step("a new binding's dialog offers only that vault", async () => {
    await orgTab(page, "App registrations").click();
    await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
    await page.getByRole("button", { name: "Create a Rotation binding" }).click();
    const form = page.getByRole("form", { name: "Create a Rotation binding" });
    const options = form.getByRole("radiogroup", { name: "Key Vault" }).getByRole("radio");
    await expect(options).toHaveCount(1);
    await expect(options.first()).toBeChecked();
    await expect(options.first()).toHaveAccessibleName("Payments production Team default");
    await expect(form).toContainText(
      `Locked by the ${team} Team’s defaults. Every new Rotation binding of ${team} writes here.`,
    );
    expect(await axeViolations(page, { include: '[role="dialog"]' })).toEqual([]);
    await page.keyboard.press("Escape");
  });

  await test.step("removing the vault says it clears the default, and does", async () => {
    await orgTab(page, "Key Vaults").click();
    await page.getByRole("link", { name: "Payments production" }).click();
    await page.getByRole("button", { name: "Remove" }).click();
    const form = page.getByRole("form", { name: "Remove Payments production" });
    await expect(form).toContainText(
      `It’s the default Key Vault of ${team} (Locked). Removing it clears that, and the Lock.`,
    );
    await form.getByLabel("Type Payments production to confirm").fill("Payments production");
    await form.getByRole("button", { name: "Remove vault" }).click();
    await expect(page.getByText("Removed Payments production.")).toBeVisible();

    await orgTab(page, "Teams").click();
    await page.getByRole("link", { name: team }).click();
    await page.getByRole("tab", { name: "Activity" }).click();
    await expect(
      page.getByText(
        `Removing Payments production cleared the ${team} Team’s default Key Vault, and its Lock`,
      ),
    ).toBeVisible();
  });
});

test("an Organization Lock leaves a binding's value, and the binding still saves", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const { row, named } = await bindHrPortal(page, "E2E Locked default");
  const bindingPath = await openBindingPage(page, row);
  const details = page
    .locator("section")
    .filter({ has: page.getByRole("heading", { name: "Details", exact: true }) });
  const edit = async () => {
    await page.getByRole("button", { name: `Edit ${named}` }).click();
    return page.getByRole("form", { name: `Edit ${named}` });
  };

  // Avery gives the binding its own rotation threshold, 21 days,
  let form = await edit();
  await form.getByRole("textbox", { name: "Rotation" }).fill("21");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("status").filter({ hasText: `Saved ${named}.` })).toBeVisible();
  await expect(details).toContainText("Rotation21 days before expiryNew bindings use 30 days.");

  // then Locks the Organization's at 30. The page says what that leaves alone
  // before she saves.
  await orgTab(page, "Defaults").click();
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("checkbox", { name: "Lock the rotation" }).check();
  const leaves = defaults.getByText(
    "Saving changes no Rotation binding. From then on a new one, or one whose Rotation is edited, must use 30 days. One that has another Rotation keeps it.",
  );
  await expect(leaves).toBeVisible();
  await expect(defaults.getByText(/Locking clears/)).toHaveCount(0);
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");
  await expect(leaves).toHaveCount(0);

  // The binding keeps its own.
  await page.goto(bindingPath);
  const kept = "Rotation21 days before expiryNew bindings use 30 days, Locked by the Organization.";
  await expect(details).toContainText(kept);

  // The dialog shows it too, though it can't be typed, and the rest still saves.
  form = await edit();
  const threshold = form.getByRole("textbox", { name: "Rotation" });
  await expect(threshold).toBeDisabled();
  await expect(threshold).toHaveValue("21");
  await expect(form).toContainText(
    "New bindings use 30 days, Locked by the Organization defaults. This binding can keep 21 days.",
  );
  await form.getByRole("textbox", { name: "Heads-up email" }).fill("45");
  await form.getByRole("button", { name: "Save" }).click();
  await expect(page.getByRole("status").filter({ hasText: `Saved ${named}.` })).toBeVisible();
  await expect(details).toContainText(
    "Heads-up email45 days before expiryNew bindings use 40 days.",
  );
  await expect(details).toContainText(kept);
});

test("update a Rotation binding to the current defaults, on a phone too, and see it rotate straight away, as the dialog says", async ({
  page,
}) => {
  // As above, a rotation may wait for the scheduler.
  test.setTimeout(180_000);
  const { org, row, named } = await bindHrPortal(page, "E2E Update to defaults");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  const appPath = new URL(page.url()).pathname;
  const update = "Update to current defaults…";

  // While nothing differs, it isn't there.
  await row.getByRole("button", { name: /^More actions for/ }).click();
  await expect(page.getByRole("menuitem", { name: "Edit…" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: update })).toHaveCount(0);
  await page.keyboard.press("Escape");
  const bindingPath = await openBindingPage(page, row);
  await expect(page.getByRole("button", { name: `Edit ${named}` })).toBeVisible();
  await expect(page.getByRole("button", { name: update })).toHaveCount(0);

  // Its client secret has 180 days left, inside the Team's new 200.
  await orgTab(page, "Teams").click();
  await page.getByRole("link", { name: team }).click();
  await page.getByRole("tab", { name: "Defaults" }).click();
  const defaults = page.getByRole("form", { name: `Team defaults of ${team}` });
  await defaults.getByRole("textbox", { name: "Lifetime" }).fill("365");
  await defaults.getByRole("textbox", { name: "Heads-up email" }).fill("250");
  await defaults.getByRole("textbox", { name: "Rotation" }).fill("200");
  await defaults
    .getByRole("region", { name: "Unsaved changes" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 3 changes.");

  const dialog = page.getByRole("dialog", { name: `Update to current defaults ${named}` });
  const says = dialog.getByRole("status");
  const headsUp = dialog.getByRole("checkbox", { name: "Heads-up email" });
  const rotates =
    /It rotates straight away\. Its current client secret expires in 180 days, on [^.]+, which is inside the new 200\. The superseded one keeps working until then\./;
  const desktop = page.viewportSize();
  if (!desktop) throw new Error("no viewport");
  /** The dialog, open, with what it says of each kind, fits and has no violations. */
  const check = async () => {
    await expect(says).toHaveText(rotates);
    await expect(says).toContainText("Its next client secret lasts 365 days.");
    expect(await axeInEachTheme(page, { include: "[role=dialog]" })).toEqual([]);
    await headsUp.uncheck();
    await expect(says).toHaveText(
      "These values don’t fit together. The Heads-up email, 40 days, must go out before the rotation, 200 days before expiry. Tick Heads-up email too, or untick Rotation. Nothing is changed until they do.",
    );
    await expect(dialog.getByRole("button", { name: "Update 2 values" })).toBeDisabled();
    expect(await axeInEachTheme(page, { include: "[role=dialog]" })).toEqual([]);
    // Nothing in it scrolls sideways.
    expect(
      await dialog
        .locator("*")
        .evaluateAll(
          (els) =>
            els.filter(
              (el) =>
                el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX === "auto",
            ).length,
        ),
    ).toBe(0);
    await headsUp.check();
  };

  await test.step("on a phone, from its row's menu", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(appPath);
    await choose(row, update);
    await expect(dialog.getByRole("row", { name: /^Rotation/ })).toContainText(
      "Saved: 30 days before expiryNew bindings use: 200 days",
    );
    await check();
    await page.keyboard.press("Escape");
    await expect(row.getByRole("button", { name: /^More actions/ })).toBeFocused();
  });

  await test.step("on its page, where it's saved", async () => {
    await page.setViewportSize(desktop);
    await page.goto(bindingPath);
    expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);
    await page.getByRole("button", { name: update }).click();
    await expect(dialog.getByRole("row", { name: /^Deletion warning email/ })).toHaveText(
      "Deletion warning email15 days before expiry15 days",
    );
    await expect(dialog.getByRole("checkbox")).toHaveCount(3);
    await check();
    await dialog.getByRole("button", { name: "Update 3 values" }).click();
    await expect(
      page.getByRole("status").filter({ hasText: `Updated 3 values of ${named}.` }),
    ).toBeVisible();
    await expect(page.getByRole("button", { name: update })).toHaveCount(0);
    await expect(page.getByRole("button", { name: `Force rotation of ${named}` })).toBeFocused();
    const details = page
      .locator("section")
      .filter({ has: page.getByRole("heading", { name: "Details", exact: true }) });
    await expect(details).toContainText("Lifetime365 days");
    await expect(details).toContainText("Rotation200 days before expiry");
    await expect(details).not.toContainText("New bindings use");
  });

  await test.step("and Lookout does rotate it, with nobody asking", async () => {
    await expect(async () => {
      await page.reload();
      await expect(page.getByRole("button", { name: `Write now to ${named}` })).toBeVisible({
        timeout: 2_000,
      });
    }).toPass({ timeout: 90_000 });
  });
});
