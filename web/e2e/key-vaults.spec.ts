import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import {
  builtInSchedule,
  allowUnregisteredVaults,
  createOrganization,
  fakeContoso,
  createTeam,
  csrf,
  inviteMallory,
  orgTab,
  registerFakeContoso,
  signIn,
  unique,
} from "./helpers";

// Organization admins register, share, test, change and remove vaults, and
// Team owners bind to those shared with their Team. The Key Vaults pages and
// the binding dialogs have no accessibility violations, with dialogs open or
// not.

interface AppRegistrations {
  appRegistrations: {
    id: string;
    displayName: string;
    clientSecrets: { id: string; displayName: string | null }[];
  }[];
}

/** Claims an app registration for the Team, through the API, and returns it. */
async function claim(page: Page, slug: string, team: string, app: string) {
  const headers = await csrf(page);
  const api = `/api/v1/orgs/${slug}/app-registrations`;
  const list = (await (await page.request.get(api)).json()) as AppRegistrations;
  const found = list.appRegistrations.find((a) => a.displayName === app);
  if (!found) throw new Error(`There's no ${app}`);
  const claimed = await page.request.post(`${api}/${found.id}/claim`, {
    headers,
    data: { teamId: team.split("/").at(-1) },
  });
  expect(claimed.status()).toBe(200);
  return found;
}

/**
 * Binds an app registration's client secret to a vault URI that isn't
 * registered, for the Team, through the API.
 */
async function bind(page: Page, slug: string, team: string, app: string, vaultUri: string) {
  const found = await claim(page, slug, team, app);
  const secret = found.clientSecrets[0];
  if (!secret) throw new Error(`${app} has no client secret`);
  const bound = await page.request.post(
    `/api/v1/orgs/${slug}/app-registrations/${found.id}/bindings`,
    {
      headers: await csrf(page),
      data: {
        clientSecretId: secret.id,
        vaultUri,
        keyVaultSecretName: "contoso-payroll",
        schedule: builtInSchedule,
        adoptCurrentValue: true,
      },
    },
  );
  expect(bound.status()).toBe(201);
}

interface Vault {
  id: string;
  version: number;
}

/** Registers a vault through the API, as an Organization admin. */
async function register(
  page: Page,
  slug: string,
  vault: { name: string; vaultUri: string; connection: object; sharing: object },
) {
  const res = await page.request.post(`/api/v1/orgs/${slug}/key-vaults`, {
    headers: await csrf(page),
    data: vault,
  });
  expect(res.status()).toBe(201);
  return (await res.json()) as Vault;
}

test("Organization admins manage vaults, and Team owners bind to them", async ({
  page,
  browser,
}) => {
  test.setTimeout(240_000);
  const org = unique("E2E Vaults");
  const teamName = `Payments ${org.suffix.slice(-6)}`;
  const tenant = `Contoso ${org.suffix}`;
  const entraTenantId = randomUUID();
  const host = (prefix: string) =>
    `${prefix}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
  const uri = (prefix: string) => `https://${host(prefix)}/`;

  // Mallory is a plain Organization member who owns a Team, which Avery, an
  // Organization admin, claims app registrations for. One Organization for
  // all of it, as waiting for the first sync of its Entra tenant is slow.
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const mallory = await inviteMallory(page, browser, org);
  await test.step("only Organization admins see Key Vaults", async () => {
    await expect(orgTab(mallory, "Teams")).toBeVisible();
    await expect(orgTab(mallory, "Key Vaults")).toBeHidden();
    await mallory.goto(`/o/${org.slug}/key-vaults`);
    await expect(mallory.getByText(/Only Organization admins can see/)).toBeVisible();
    expect(await axeInBothThemes(mallory)).toEqual([]);
  });
  const teamPath = await createTeam(mallory, teamName);
  const teamId = teamPath.split("/").at(-1);
  await registerFakeContoso(page, { tenantId: entraTenantId, displayName: tenant });
  const raw = await claim(page, org.slug, teamPath, "Contoso Build Pipeline");
  const rawPath = `/o/${org.slug}/app-registrations/${raw.id}`;
  const create = async () => {
    await mallory.goto(rawPath);
    await mallory.getByRole("button", { name: "Create a Rotation binding" }).click();
    return mallory.getByRole("form", { name: "Create a Rotation binding" });
  };
  const region = page.getByRole("region", { name: "New bindings to unregistered vaults" });
  const change = page.getByRole("button", { name: "Change the setting for unregistered vaults" });
  const settings = page.getByRole("form", { name: "Unregistered vaults" });

  await test.step("a new Organization starts with Registered vaults only", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await expect(region).toContainText("Registered vaults only");
    await expect(
      page.getByText("No Rotation binding writes to an unregistered vault."),
    ).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);

    const form = await create();
    await expect(form).toContainText(`No Key Vault is shared with ${teamName}`);
    await expect(form).toContainText(
      `${org.name} only allows new Rotation bindings to Registered vaults. Ask an Organization admin`,
    );
    await expect(form.getByLabel("Vault URI")).toHaveCount(0);
    await expect(form.getByRole("button", { name: "Create and rotate" })).toBeDisabled();
    expect(await axeInBothThemes(mallory)).toEqual([]);
  });

  await test.step("allow them, with one connection", async () => {
    await change.click();
    await expect(settings.getByRole("radio", { name: "Registered vaults only" })).toBeChecked();
    expect(await axeInBothThemes(page)).toEqual([]);
    await settings.getByRole("radio", { name: "Registered vaults, or any vault URI" }).check();
    await settings.getByLabel("Connection for unregistered vaults").selectOption({ label: tenant });
    await expect(settings).toContainText(
      `Any Team owner can then write to any vault ${tenant}’s Entra connection can write to`,
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    await settings.getByRole("button", { name: "Save" }).click();
    await expect(settings).toBeHidden();
    await expect(change).toBeFocused();
    await expect(region).toContainText("Allowed");
    await expect(region.getByRole("link", { name: tenant })).toBeVisible();
  });

  // A third app registration's binding, at the vault that's then registered.
  await bind(page, org.slug, teamPath, "Contoso Payroll API", uri("kv"));
  const registeredVaults = page.getByRole("table", { name: "Registered vaults", exact: true });

  await test.step("register a vault", async () => {
    await orgTab(page, "Key Vaults").click();
    await expect(page.getByText("No Registered vaults yet")).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);

    await page.getByRole("button", { name: "Register a vault" }).click();
    const form = page.getByRole("form", { name: "Register a vault" });
    await expect(form.getByLabel("Name")).toBeFocused();
    await form.getByLabel("Name").fill("Payments production");
    // A vault that refuses Lookout isn't saved.
    await form.getByLabel("Vault URI").fill("https://lookout-fake-forbidden.vault.azure.net/");
    await form.getByLabel("Connection").selectOption({ label: tenant });
    await form.getByRole("combobox", { name: "Add a Team" }).fill(teamName);
    // The list opens in a popover, outside the form.
    await page.getByRole("option", { name: teamName }).click();
    await expect(form.getByRole("button", { name: `Remove ${teamName}` })).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByRole("button", { name: "Test and register" }).click();
    await expect(form.getByRole("alert")).toContainText(
      `Grant ${tenant}'s Entra connection (client ID`,
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByLabel("Vault URI").fill(uri("kv"));
    await form.getByRole("button", { name: "Test and register" }).click();
    await expect(form).toBeHidden();
  });

  await test.step("list the vault", async () => {
    await expect(page.getByText("1 Registered vault · 0 Rotation bindings")).toBeVisible();
    const row = registeredVaults.getByRole("row", { name: /Payments production/ });
    await expect(row).toContainText(host("kv"));
    await expect(row).toContainText("1 more as an unregistered vault");
    await expect(row.getByRole("link", { name: teamName })).toHaveAttribute("href", teamPath);
    expect(await axeInBothThemes(page)).toEqual([]);
    await row.getByRole("link", { name: "Payments production" }).click();
  });

  await test.step("the vault's page", async () => {
    await expect(
      page.getByRole("heading", { name: "Payments production", level: 1 }),
    ).toBeVisible();
    await expect(page.getByText("Healthy")).toBeVisible();
    await expect(
      page.getByText(
        "1 Rotation binding writes to this vault without using it as a Registered vault",
      ),
    ).toBeVisible();
    await page.getByRole("button", { name: "Review this binding" }).click();
    await expect(page.getByRole("heading", { name: /^Rotation bindings/ })).toBeFocused();
    await expect(page.getByRole("row", { name: /Contoso Payroll API/ })).toContainText(
      "Unregistered vault",
    );
    // Where the table is wide, its State column has room for its line,
    // ahead of the others: 248px. At 1280px, and at 1176px, where the
    // table is 860px to 865px wide, the narrowest it has four columns, and
    // the column has least room.
    const table = page.getByRole("table", { name: "Rotation bindings on Payments production" });
    const state = page
      .getByRole("row", { name: /Contoso Payroll API/ })
      .getByRole("cell")
      .last();
    for (const width of [1280, 1176]) {
      await page.setViewportSize({ width, height: 800 });
      if (width === 1176) {
        const tableWidth = (await table.boundingBox())?.width ?? 0;
        expect(tableWidth, "the table at 1176px").toBeGreaterThanOrEqual(860);
        expect(tableWidth, "the table at 1176px").toBeLessThan(866);
      }
      await expect(table.getByRole("columnheader")).toHaveText([
        "App registration",
        "Key Vault secret",
        "Team",
        "State",
      ]);
      expect(
        await state.evaluate((cell) => cell.getBoundingClientRect().width),
        `the State column at ${String(width)}px`,
      ).toBeGreaterThanOrEqual(248);
    }
    // At 1024px the table is under 860px wide, so each binding is a block,
    // in one column.
    await page.setViewportSize({ width: 1024, height: 800 });
    await expect(table.getByRole("columnheader")).toHaveText(["Rotation binding"]);
    await expect(state).toContainText("Unregistered vault");
    await page.setViewportSize({ width: 1280, height: 720 });
    // What the test finds is said in a status region that's there, empty,
    // before it's pressed, so a screen reader announces it.
    const result = page.getByRole("status").and(page.locator(":empty"));
    await expect(result).toHaveCount(1);
    await page.getByRole("button", { name: "Test vault" }).click();
    await expect(page.getByRole("status").getByText("The test passed.")).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.getByRole("button", { name: "Test vault" }).click();
    // Why it couldn't run, too, in the same region: not the bindings' count.
    await expect(
      page.getByRole("status").filter({ hasText: "at most once every 10 seconds" }),
    ).toBeVisible();
  });

  await test.step("edit the vault", async () => {
    await page.getByRole("button", { name: "Edit" }).click();
    const form = page.getByRole("form", { name: "Edit Payments production" });
    await expect(form.getByLabel("Vault URI")).toBeHidden();
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByLabel("Name").fill("Payments prod");
    await form.getByRole("radio", { name: "All Teams" }).check();
    await form.getByRole("button", { name: "Save" }).click();
    await expect(form).toBeHidden();
    await expect(page.getByRole("heading", { name: "Payments prod", level: 1 })).toBeVisible();
    await expect(page.getByText("All Teams", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Edit" })).toBeFocused();
  });

  await test.step("its Entra tenant stays while it uses its connection", async () => {
    await orgTab(page, "Entra tenants").click();
    await page.getByRole("button", { name: `Actions for ${tenant}` }).click();
    await page.getByRole("menuitem", { name: "Remove…" }).click();
    const form = page.getByRole("form", { name: `Remove ${tenant}` });
    await form.getByLabel(/to confirm/).fill(tenant);
    await form.getByRole("button", { name: "Remove Entra tenant" }).click();
    await expect(form.getByRole("alert")).toContainText("The Registered vault Payments prod");
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByRole("link", { name: "Open Key Vaults" }).click();
  });

  await test.step("remove the vault", async () => {
    await registeredVaults.getByRole("link", { name: "Payments prod" }).click();
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    const form = page.getByRole("form", { name: "Remove Payments prod" });
    await expect(form.getByRole("button", { name: "Remove vault" })).toBeDisabled();
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByLabel(/to confirm/).fill("Payments prod");
    await form.getByRole("button", { name: "Remove vault" }).click();
    await expect(page.getByText("No Registered vaults yet")).toBeVisible();
  });

  await test.step("the vault's in the audit log, and the Team's Activity", async () => {
    await orgTab(page, "Audit log").click();
    await expect(
      page.getByText(`Registered the vault Payments production (${uri("kv")})`),
    ).toBeVisible();
    await expect(
      page.getByText("Shared the Registered vault Payments prod with All Teams"),
    ).toBeVisible();
    await page.goto(`${teamPath}?tab=activity`);
    await expect(
      page.getByText(`Shared the Registered vault Payments production with ${teamName}`),
    ).toBeVisible();
    await expect(page.getByText(/Registered the vault/)).toBeHidden();
  });

  await test.step("a Team owner binds to one by its URI", async () => {
    const form = await create();
    await form.getByLabel("Vault URI").fill(uri("kv-raw"));
    await form.getByRole("button", { name: "Create and rotate" }).click();
    await expect(form).toBeHidden();
    await mallory
      .getByRole("table", { name: /^Rotation bindings of/ })
      .getByRole("link", { name: "contoso-build-pipeline-client-secret" })
      .click();
    await expect(mallory.getByRole("complementary", { name: /^About/ })).toContainText(
      uri("kv-raw"),
    );
  });

  const row = page
    .getByRole("table", { name: "Unregistered vaults" })
    .getByRole("row", { name: host("kv-raw") });

  await test.step("turned off, the binding keeps its vault", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await expect(row).toContainText(`Reached with ${tenant}`);
    await expect(row.getByRole("link", { name: teamName })).toHaveAttribute("href", teamPath);
    await change.click();
    await settings.getByRole("radio", { name: "Registered vaults only" }).check();
    await expect(settings).toContainText(
      "Nothing changes for the 2 Rotation bindings on unregistered vaults.",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    await settings.getByRole("button", { name: "Save" }).click();
    await expect(region).toContainText("If you allow them again, the connection is");
    expect(await axeInBothThemes(page)).toEqual([]);

    await mallory.reload();
    const name = "contoso-build-pipeline-client-secret";
    // Named vault first, by its host, as its vault isn't registered (#398).
    const named = `${host("kv-raw")} / ${name}`;
    await mallory.getByRole("button", { name: `Edit ${named}` }).click();
    const form = mallory.getByRole("form", { name: `Edit ${named}` });
    await expect(form.getByRole("radio", { name: host("kv-raw") })).toBeChecked();
    await form.getByLabel("Key Vault secret name").fill("renamed");
    await expect(form).toContainText("Another name moves this Rotation binding");
    await expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await form.getByLabel("Key Vault secret name").fill(name);
    await form.getByRole("textbox", { name: "Rotation" }).fill("21");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(form).toBeHidden();
  });

  await test.step("register it from the list", async () => {
    await row.getByRole("button", { name: "Register" }).click();
    const form = page.getByRole("form", { name: "Register a vault" });
    await expect(form.getByLabel("Vault URI")).toHaveValue(uri("kv-raw"));
    await form.getByLabel("Name").fill("Legacy");
    await form.getByLabel("Connection").selectOption({ label: tenant });
    await form.getByRole("button", { name: "Test and register" }).click();
    await expect(form).toBeHidden();
    await expect(row).toContainText("Registered as Legacy");
    await expect(
      page.getByRole("heading", { name: "Unregistered vaults", exact: true }),
    ).toBeFocused();
    expect(await axeInBothThemes(page)).toEqual([]);
    // With the keyboard: the toast covers it for a while.
    await row.getByRole("link", { name: "Review" }).press("Enter");
    await expect(page.getByRole("heading", { name: "Legacy", level: 1 })).toBeVisible();
  });

  await test.step("it's in the audit log", async () => {
    await orgTab(page, "Audit log").click();
    await expect(
      page.getByText(
        `Changed what new Rotation bindings may use from any vault URI, with ${tenant}’s Entra connection to Registered vaults only`,
      ),
    ).toBeVisible();
  });

  await test.step("add a Key Vault connection", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await page
      .getByRole("navigation", { name: "Key Vaults" })
      .getByRole("link", { name: "Connections" })
      .click();
    await expect(page.getByText("No Key Vault connections yet")).toBeVisible();
    await page.getByRole("button", { name: "Add a Key Vault connection" }).click();
    const form = page.getByRole("form", { name: "Add a Key Vault connection" });
    await form.getByLabel("Display name").fill("Vault writer");
    // In the same Entra tenant as the Entra connection.
    await form.getByLabel("Tenant ID").fill(entraTenantId);
    await expect(form).toContainText(`It’s registered here as ${tenant}.`);
    await expect(form).toContainText(`through ${tenant}’s Entra connection`);
    await form.getByLabel("Client ID").fill(randomUUID());
    // One Entra refuses isn't saved.
    await form.getByLabel("Client secret").fill("lookout-fake-rejected-secret");
    await form.getByRole("button", { name: "Add connection" }).click();
    await expect(form.getByRole("alert")).toContainText("Entra rejected the client secret");
    expect(await axeInBothThemes(page)).toEqual([]);
    await form.getByLabel("Client secret").fill("lookout-fake-secret");
    await form.getByRole("button", { name: "Add connection" }).click();
    await expect(form).toBeHidden();
    await expect(page.getByRole("button", { name: "Add a Key Vault connection" })).toBeFocused();
    // Its row opens its page, where it's managed.
    await page
      .getByRole("table", { name: "Key Vault connections" })
      .getByRole("link", { name: "Vault writer", exact: true })
      .click();
    await expect(page.getByRole("heading", { name: "Vault writer", level: 1 })).toBeVisible();
    await page
      .getByRole("button", {
        name: "Turn off self-rotation of the Key Vault connection Vault writer",
      })
      .click();
    // It asks first.
    await page
      .getByRole("dialog", { name: "Turn off self-rotation?" })
      .getByRole("button", { name: "Turn off self-rotation" })
      .click();
    await expect(page.getByText("Self-rotation: Off")).toBeVisible();
    await page.getByRole("button", { name: "Test connection" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Key Vault token" })).toContainText(
      "Lookout got a Key Vault token with it",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  // Allowed again. Two of three more vaults are shared with the Team, one of
  // them reached with the Key Vault connection.
  const connections = (await (
    await page.request.get(`/api/v1/orgs/${org.slug}/key-vault-connections`)
  ).json()) as { connections: { id: string }[] };
  const writer = { kind: "key_vault", id: connections.connections[0]?.id };
  await allowUnregisteredVaults(page, org.slug);
  const app = await claim(page, org.slug, teamPath, "Contoso HR Portal");
  const production = await register(page, org.slug, {
    name: "Payments production",
    vaultUri: uri("kv-p"),
    connection: { kind: "entra", id: entraTenantId },
    sharing: { allTeams: false, teamIds: [teamId] },
  });
  await register(page, org.slug, {
    name: "Shared platform",
    vaultUri: uri("kv-s"),
    connection: writer,
    sharing: { allTeams: true },
  });
  await register(page, org.slug, {
    name: "Executive vault",
    vaultUri: uri("kv-x"),
    connection: { kind: "entra", id: entraTenantId },
    sharing: { allTeams: false, teamIds: [] },
  });

  const appPath = `/o/${org.slug}/app-registrations/${app.id}`;
  const kvName = "contoso-hr-portal-client-secret";
  const bindingRow = (p: Page) =>
    p
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("row", { name: kvName });

  await test.step("choose a vault", async () => {
    await mallory.goto(appPath);
    await mallory.getByRole("button", { name: "Create a Rotation binding" }).click();
    const form = mallory.getByRole("form", { name: "Create a Rotation binding" });
    // The first field is the choice of client secret.
    await expect(form.getByRole("radio", { name: "An existing client secret" })).toBeFocused();
    const group = form.getByRole("radiogroup", { name: "Key Vault" });
    await expect(group.getByRole("radio")).toHaveCount(3);
    await expect(group).toContainText(host("kv-p"));
    await expect(group).toContainText("All Teams");
    await expect(form).not.toContainText("Executive vault");
    await expect(form.getByRole("button", { name: "Create and rotate" })).toBeDisabled();
    expect(await axeInBothThemes(mallory)).toEqual([]);

    // A registered vault that isn't shared can't be typed either.
    await group.getByText("Another vault…").click();
    await expect(form.getByLabel("Vault URI")).toBeFocused();
    await form.getByLabel("Vault URI").fill(uri("kv-x").toUpperCase().replace("HTTPS", "https"));
    await form.getByRole("button", { name: "Create and rotate" }).click();
    await expect(form.getByRole("alert")).toHaveText(
      `${teamName} can't bind to this vault. Ask an Organization admin.`,
    );
    await expect(form.getByRole("alert")).toBeInViewport();
    await expect(form.getByLabel("Vault URI")).toBeFocused();
    expect(await axeInBothThemes(mallory)).toEqual([]);

    // With the keyboard, focus stays on the radios, and Enter saves nothing.
    await group.getByRole("radio", { name: "Another vault…" }).focus();
    await mallory.keyboard.press("ArrowUp");
    await mallory.keyboard.press("ArrowUp");
    const radio = group.getByRole("radio", { name: "Payments production" });
    await expect(radio).toBeChecked();
    await expect(radio).toBeFocused();
    await mallory.keyboard.press("Enter");
    await expect(form).toBeVisible();
    await expect(form.getByLabel("Vault URI")).toBeHidden();
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await form.getByRole("button", { name: "Create and rotate" }).click();
    await expect(form).toBeHidden();
  });

  await test.step("it rotates there, and its row and its page name the vault", async () => {
    await mallory.goto(`${appPath}?tab=client-secrets`);
    await expect(async () => {
      await mallory.reload();
      await expect(
        mallory
          .getByRole("table", { name: /^Client secrets of/ })
          .getByRole("row")
          .filter({
            has: mallory.getByText("hr-portal", { exact: true }),
          }),
      ).toContainText(`Superseded of Payments production / ${kvName}`, { timeout: 2_000 });
    }).toPass({ timeout: 60_000 });
    await mallory.getByRole("tab", { name: /^Rotation bindings/ }).click();
    await expect(bindingRow(mallory)).toContainText("Payments production");
    await expect(bindingRow(mallory)).not.toContainText(host("kv-p"));
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await bindingRow(mallory).getByRole("link", { name: kvName }).click();
    // The vault is named above the title, in the heading; the rail has its URI.
    const vaultLine = (p: Page) =>
      p.getByRole("main").getByRole("heading", { level: 1 }).locator("> span").first();
    const rail = (p: Page) =>
      p.getByRole("complementary", {
        name: `About Payments production / ${kvName}`,
      });
    await expect(vaultLine(mallory)).toHaveText("Key Vault Payments production");
    await expect(rail(mallory)).toContainText(uri("kv-p"));
    await expect(
      mallory.getByRole("main").getByRole("link", { name: "Payments production" }),
    ).toHaveCount(0);
    // Only Organization admins may open the vault's page.
    await page.goto(appPath);
    await bindingRow(page).getByRole("link", { name: kvName }).click();
    await vaultLine(page).getByRole("link", { name: "Payments production" }).click();
    await expect(
      page.getByRole("heading", { name: "Payments production", level: 1 }),
    ).toBeVisible();
  });

  await test.step("unshared, it stays, but can't move there", async () => {
    const unshared = await page.request.patch(
      `/api/v1/orgs/${org.slug}/key-vaults/${production.id}`,
      {
        headers: await csrf(page),
        data: { version: production.version, sharing: { allTeams: false, teamIds: [] } },
      },
    );
    expect(unshared.status()).toBe(200);
    await mallory.goto(appPath);
    const form = mallory.getByRole("form", {
      name: "Edit Payments production / contoso-hr-portal-client-secret",
    });
    const kept = form.getByRole("radio", {
      name: `Payments production no longer shared with ${teamName}`,
    });
    await bindingRow(mallory)
      .getByRole("button", { name: `More actions for Payments production / ${kvName}` })
      .click();
    await mallory.getByRole("menuitem", { name: "Edit…" }).click();
    await expect(kept).toBeChecked();
    await expect(kept).toBeFocused();
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await form.getByLabel("Key Vault secret name").fill("renamed");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(form.getByRole("alert")).toContainText("can't bind to this vault");
    await expect(form.getByRole("alert")).toBeInViewport();
    await expect(kept).toBeFocused();
    await form.getByLabel("Key Vault secret name").fill("contoso-hr-portal-client-secret");
    await form.getByRole("textbox", { name: "Rotation" }).fill("21");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(form).toBeHidden();
    await expect(bindingRow(mallory)).toContainText("Payments production");
  });
  await mallory.context().close();
});

// The Vaults and Entra connections tables with long names and a vault with
// failing bindings, as the API answers them, changed: every count ends at
// the same edge, Shared with is one Team and a count, and under 640px each
// row is a block, so neither table scrolls sideways
// (ui-review-at-scale.md §5.2).
test("the Vaults and Entra connections tables line up their counts, and are blocks on a phone", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Vault tables");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const connection = await page.request.post(`${api}/key-vault-connections`, {
    headers: await csrf(page),
    data: {
      displayName: "Vault writer",
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    },
  });
  expect(connection.status()).toBe(201);
  const writer = (await connection.json()) as { id: string };
  const host = (prefix: string) =>
    `${prefix}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
  const vaults: Vault[] = [];
  for (const [name, prefix] of [
    ["Payments production", "kv-p"],
    ["Shared platform", "kv-s"],
  ] as const) {
    vaults.push(
      await register(page, org.slug, {
        name,
        vaultUri: `https://${host(prefix)}/`,
        connection: { kind: "key_vault", id: writer.id },
        sharing: { allTeams: true },
      }),
    );
  }
  const [payments, shared] = vaults as [Vault, Vault];

  // A name a person chose, made long.
  const long = (name: string) =>
    `${name} for the Image Resizer Consolidation Programme EU Data Boundary Multi-region Failover`.slice(
      0,
      100,
    );
  const writerName = long("Contoso vault writer");
  const firstTeam = long("Enterprise Site Reliability Working Group");
  const teams = [firstTeam, ...Array.from({ length: 10 }, (_, i) => `Payments ${String(i + 1)}`)];
  const tenantName = long("Contoso workforce");
  const loneTeam = long("Identity and Access Management Platform Engineering");
  await page.route(`**${api}/key-vaults`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const body = (await response.json()) as { vaults: Record<string, unknown>[] };
    for (const v of body.vaults) {
      (v.connection as { displayName: string }).displayName = writerName;
      if (v.id === payments.id) {
        Object.assign(v, {
          name: long("Payments production"),
          sharing: {
            allTeams: false,
            teams: teams.map((name) => ({ id: randomUUID(), name })),
          },
          bindingCount: 48,
          failingBindingCount: 8,
          // A line under the count, and a date rather than "just now": the
          // widest the Bindings and Health cells get.
          unregisteredBindingCount: 3,
          lastTest: {
            ...(v.lastTest as object),
            testedAt: "2026-11-17T09:41:00Z",
          },
        });
      } else {
        Object.assign(v, { bindingCount: 3, failingBindingCount: 0 });
      }
    }
    // And two more, shared with no Team and with one long-named Team.
    const base = body.vaults.find((v) => v.id === shared.id);
    body.vaults.push(
      { ...base, id: randomUUID(), name: "Analytics", sharing: { allTeams: false, teams: [] } },
      {
        ...base,
        id: randomUUID(),
        name: "Identity",
        sharing: { allTeams: false, teams: [{ id: randomUUID(), name: loneTeam }] },
      },
    );
    await route.fulfill({ response, json: body });
  });
  await page.route(`**${api}/key-vault-connections`, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const body = (await response.json()) as Record<string, unknown>;
    body.entraConnections = [
      {
        entraTenantId: randomUUID(),
        displayName: tenantName,
        clientId: randomUUID(),
        writeMode: "tenant_wide",
        uses: {
          vaults: [
            { id: payments.id, name: "Payments production" },
            { id: shared.id, name: "Shared platform" },
          ],
          vaultBindingCount: 51,
          unregisteredVaults: false,
          unregisteredBindingCount: 19,
        },
      },
    ];
    await route.fulfill({ response, json: body });
  });

  const vaultsTable = page.getByRole("table", { name: "Registered vaults", exact: true });
  const entraTable = page.getByRole("table", { name: "Entra connections" });
  const row = vaultsTable.getByRole("row", { name: /^Payments production/ });
  const other = vaultsTable.getByRole("row", { name: /^Shared platform/ });
  const noTeam = vaultsTable.getByRole("row", { name: /^Analytics/ });
  const oneTeam = vaultsTable.getByRole("row", { name: /^Identity/ });
  // Failing counts the unregistered ones too, so it says of how many: 48
  // on the vault and 3 that reach it unregistered (#491).
  const failing = row.getByText("8 of 51 failing", { exact: true });
  /** How far a table scrolls sideways in its box. */
  const scrolls = (table: typeof vaultsTable) =>
    table.evaluate((t) => {
      const box = t.parentElement;
      return box ? box.scrollWidth - box.clientWidth : 0;
    });
  const pageScrolls = () =>
    page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
  /** The tallest row of a table, in pixels. */
  const tallest = async (table: typeof vaultsTable) =>
    Math.max(
      ...(await table
        .locator("tbody > tr")
        .evaluateAll((rows) => rows.map((r) => r.getBoundingClientRect().height))),
    );

  await test.step("at 1280px, every count ends at the same edge, after its Pill", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/o/${org.slug}/key-vaults`);
    const count = row.getByRole("link", { name: /^48 Rotation bindings on/ });
    const plain = other.getByRole("link", { name: "3 Rotation bindings on Shared platform" });
    await expect(count).toHaveText("48");
    const [c, p, f] = await Promise.all([count, plain, failing].map((l) => l.boundingBox()));
    if (!c || !p || !f) throw new Error("a count or the failing Pill isn't shown");
    expect(Math.abs(c.x + c.width - (p.x + p.width)), "the counts' right edges").toBeLessThan(1);
    expect(f.x + f.width, "the failing Pill's right edge").toBeLessThanOrEqual(c.x);
    expect(await scrolls(vaultsTable)).toBe(0);
    expect(await tallest(vaultsTable)).toBeLessThanOrEqual(120);
  });

  await test.step("Shared with is one Team, cut, and a count of the rest", async () => {
    const team = row.getByRole("link", { name: firstTeam });
    // One line, cut, with the whole name in its tooltip.
    expect((await team.boundingBox())?.height).toBeLessThan(24);
    await expect(team.locator("xpath=..")).toHaveAttribute("title", firstTeam);
    await expect(row.getByRole("link", { name: "Payments 1", exact: true })).toHaveCount(0);
    const more = row.getByRole("button", { name: /^and 10 more Teams: Payments 1, / });
    await expect(more).toHaveText("and 10 more Teams");
    await more.click();
    const popover = page.getByRole("dialog", {
      name: `More Teams ${long("Payments production")} is shared with`,
    });
    await expect(popover.getByRole("link")).toHaveCount(10);
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.keyboard.press("Escape");
    await expect(popover).toBeHidden();
    await expect(more).toBeFocused();
    // A lone Team is one cut line, with no count; none is said in words.
    await expect(oneTeam.getByRole("link", { name: loneTeam })).toBeVisible();
    await expect(oneTeam.getByRole("button")).toHaveCount(0);
    await expect(noTeam).toContainText("No Team");
    await page.goto(`/o/${org.slug}/key-vaults/connections`);
    await expect(entraTable.getByRole("link", { name: tenantName })).toBeVisible();
    expect(await scrolls(entraTable)).toBe(0);
    expect(await tallest(entraTable)).toBeLessThanOrEqual(120);
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  for (const width of [390, 320]) {
    await test.step(`at ${String(width)}px, each row is a block`, async () => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/o/${org.slug}/key-vaults`);
      await expect(failing).toBeVisible();
      expect(await scrolls(vaultsTable)).toBe(0);
      expect(await pageScrolls()).toBe(0);
      // No block is taller than its lines: two of the name, the host, the
      // Pills and three 12px lines are 161px. A name wrapping in a 12px line
      // adds 16px or more.
      expect(await tallest(vaultsTable), "the tallest vault's block").toBeLessThanOrEqual(170);
      // Its name, its host, its Pills, then one line of the rest.
      await expect(row).toContainText(host("kv-p"));
      await expect(row.getByText("Healthy", { exact: true })).toBeVisible();
      // The connection is one cut line, and its kind is said to a screen reader.
      const writerLink = row.getByRole("link", { name: writerName });
      await expect(writerLink).toBeVisible();
      expect((await writerLink.boundingBox())?.height).toBeLessThan(24);
      await expect(row).toContainText("Key Vault connection");
      await expect(row.getByRole("link", { name: /^48 Rotation bindings on/ })).toHaveText(
        "48 Rotation bindings",
      );
      const teamsCount = row.getByRole("button", { name: /^11 Teams: / });
      await expect(teamsCount).toHaveText("11 Teams");
      await teamsCount.click();
      await expect(
        page
          .getByRole("dialog", { name: `Teams ${long("Payments production")} is shared with` })
          .getByRole("link"),
      ).toHaveCount(11);
      await page.keyboard.press("Escape");
      await expect(teamsCount).toBeFocused();
      await expect(other).toContainText("All Teams");
      await expect(noTeam).toContainText("No Team");
      // A lone Team is a count too, so a long name doesn't wrap the line.
      await expect(oneTeam.getByRole("link", { name: loneTeam })).toHaveCount(0);
      const oneCount = oneTeam.getByRole("button", { name: `1 Team: ${loneTeam}` });
      await expect(oneCount).toHaveText("1 Team");
      await oneCount.click();
      await expect(page.getByRole("dialog").getByRole("link", { name: loneTeam })).toBeVisible();
      await page.keyboard.press("Escape");
      await expect(oneCount).toBeFocused();
      if (width === 390) expect(await axeInBothThemes(page)).toEqual([]);

      await page.goto(`/o/${org.slug}/key-vaults/connections`);
      const tenant = entraTable.getByRole("row", { name: new RegExp(`^${tenantName}`) });
      await expect(tenant.getByText("Tenant-wide")).toBeVisible();
      await expect(tenant.getByRole("link", { name: "Payments production" })).toBeVisible();
      expect(await scrolls(entraTable)).toBe(0);
      expect(await pageScrolls()).toBe(0);
      if (width === 390) expect(await axeInBothThemes(page)).toEqual([]);
    });
  }
});

// A Key Vault secret's name is unique only within its vault, so four
// Rotation bindings can all be test-secret: a binding's page names its
// vault first, above its title and inside its heading, and a Registered
// vault's own page, which is the vault, names each by the name alone
// (direction.md §3, Detail page layout; ui-review-at-scale.md §5.8, §8).
test("four bindings named test-secret, in four vaults, each say which vault first", async ({
  page,
}) => {
  test.setTimeout(180_000);
  const org = unique("E2E Same name");
  await signIn(page, /Avery Operator/);
  const headers = await csrf(page);
  const api = async <T>(path: string, data: object) => {
    const res = await page.request.post(`/api/v1${path}`, { headers, data });
    expect(res.ok(), `${path}: ${String(res.status())} ${await res.text()}`).toBe(true);
    return (await res.json()) as T;
  };
  await api("/platform/organizations", { name: org.name, slug: org.slug });
  const o = `/orgs/${org.slug}`;
  const entraTenantId = randomUUID();
  await api(`${o}/entra-tenants`, {
    tenantId: entraTenantId,
    displayName: `Contoso ${org.suffix}`,
    clientId: fakeContoso.clientId,
    clientSecret: fakeContoso.clientSecret,
  });
  const team = await api<{ id: string }>(`${o}/teams`, { name: `Payments ${org.suffix}` });
  // The worker syncs the Entra tenant's six app registrations.
  await expect
    .poll(
      async () =>
        (
          (await (
            await page.request.get(`/api/v1${o}/app-registrations`)
          ).json()) as AppRegistrations
        ).appRegistrations.length,
      { timeout: 45_000 },
    )
    .toBe(6);

  const vaults = ["contoso-dev", "contoso-test", "contoso-staging", "contoso-prod"];
  const registered = new Map<string, string>();
  for (const name of vaults) {
    const host = `${name.replace("contoso-", "kv-")}-${org.suffix}`.slice(0, 24).replace(/-$/, "");
    const v = await register(page, org.slug, {
      name,
      vaultUri: `https://${host}.vault.azure.net/`,
      connection: { kind: "entra", id: entraTenantId },
      sharing: { allTeams: true },
    });
    registered.set(name, v.id);
  }
  const vaultId = (name: string) => registered.get(name) ?? "";

  // Two of them on one app registration: its client secret, and one Lookout
  // creates.
  const teamPath = `/teams/${team.id}`;
  const hr = await claim(page, org.slug, teamPath, "Contoso HR Portal");
  const crm = await claim(page, org.slug, teamPath, "Contoso Legacy CRM");
  const pipeline = await claim(page, org.slug, teamPath, "Contoso Build Pipeline");
  const bind = async (
    app: AppRegistrations["appRegistrations"][number],
    vault: string,
    start: object,
  ) => {
    const b = await api<{ id: string }>(`${o}/app-registrations/${app.id}/bindings`, {
      registeredVaultId: vaultId(vault),
      keyVaultSecretName: "test-secret",
      schedule: builtInSchedule,
      ...start,
    });
    return { vault, path: `/o/${org.slug}/app-registrations/${app.id}/bindings/${b.id}` };
  };
  const existing = (app: AppRegistrations["appRegistrations"][number]) => ({
    clientSecretId: app.clientSecrets[0]?.id,
    adoptCurrentValue: true,
  });
  const bindings = [
    await bind(hr, "contoso-dev", existing(hr)),
    await bind(hr, "contoso-test", { startFrom: "new" }),
    // These have no client secret of their own to start from.
    await bind(crm, "contoso-staging", { startFrom: "new" }),
    await bind(pipeline, "contoso-prod", { startFrom: "new" }),
  ];

  const heading = page.getByRole("main").getByRole("heading", { level: 1 });
  for (const b of bindings) {
    await test.step(`${b.vault} / test-secret's page names its vault first`, async () => {
      await page.goto(b.path);
      await expect(heading).toHaveAccessibleName(`Key Vault ${b.vault} test-secret`);
      // The vault's line is the heading's first, and links to its page for
      // an Organization admin; the title, the Key Vault secret's name, is last.
      const line = heading.locator("> span").first();
      await expect(line).toHaveText(`Key Vault ${b.vault}`);
      await expect(line.getByRole("link", { name: b.vault })).toHaveAttribute(
        "href",
        `/o/${org.slug}/key-vaults/${vaultId(b.vault)}`,
      );
      expect(await heading.evaluate((h) => h.lastChild?.textContent)).toBe("test-secret");
      // The breadcrumb's crumb is the name alone, as the header names the vault.
      await expect(
        page.getByRole("navigation", { name: "Breadcrumb" }).locator("[aria-current=page]"),
      ).toHaveText("test-secret");
    });
  }
  expect(await axeInBothThemes(page)).toEqual([]);

  // Elsewhere, where the vault isn't in view, each is named vault first,
  // "contoso-dev / test-secret" (ui-review-at-scale.md §5.8, §8).
  const hrPath = `/o/${org.slug}/app-registrations/${hr.id}`;
  const table = page.getByRole("table", { name: "Rotation bindings of Contoso HR Portal" });
  const rowOf = (vault: string) =>
    table.getByRole("row").filter({ has: page.getByText(vault, { exact: true }) });
  const scrolls = () =>
    page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );

  await test.step("HR Portal's two rows say their vault above the name, and no two buttons share a name", async () => {
    for (const width of [1280, 390, 320]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(hrPath);
      // Each name link says its vault after the name, so the two differ.
      await expect(table.getByRole("link", { name: /^test-secret, / })).toHaveText([
        "test-secret",
        "test-secret",
      ]);
      expect(
        await table
          .getByRole("link", { name: /^test-secret, / })
          .evaluateAll((links) => links.map((a) => a.getAttribute("aria-label") ?? "").sort()),
      ).toEqual(["test-secret, contoso-dev", "test-secret, contoso-test"]);
      for (const vault of ["contoso-dev", "contoso-test"]) {
        const row = rowOf(vault);
        const line = row.getByText(vault, { exact: true });
        const name = row.getByRole("link", { name: `test-secret, ${vault}`, exact: true });
        const [lineBox, nameBox] = [await line.boundingBox(), await name.boundingBox()];
        if (!lineBox || !nameBox) throw new Error(`${vault}'s row isn't showing`);
        // Above, on one line of its own, in the same cell.
        expect(lineBox.y + lineBox.height).toBeLessThanOrEqual(nameBox.y + 1);
        expect(lineBox.height).toBeLessThan(20);
        await expect(
          row.getByRole("button", { name: `More actions for ${vault} / test-secret` }),
        ).toBeVisible();
      }
      const names = await table
        .getByRole("button")
        .evaluateAll((buttons) =>
          buttons.map((b) => b.getAttribute("aria-label") ?? b.textContent),
        );
      expect(new Set(names).size, names.join(", ")).toBe(names.length);
      expect(await scrolls()).toBe(0);
      expect(await axeInBothThemes(page)).toEqual([]);
    }
  });

  await test.step("its Client secrets tab says which binding each is Current of, vault first", async () => {
    await page.setViewportSize({ width: 1280, height: 844 });
    await page.goto(`${hrPath}?tab=client-secrets`);
    const link = page.getByRole("link", { name: "contoso-dev / test-secret", exact: true });
    await expect(link).toHaveText("contoso-dev / test-secret");
    await expect(
      page.getByRole("row").filter({ has: link }).getByText("Current", { exact: true }),
    ).toBeVisible();
    expect(await link.evaluate((a) => a.getAttribute("href"))).toBe(bindings[0]?.path);
  });

  await test.step("Repair says which binding it repaired, vault first", async () => {
    await page.setViewportSize({ width: 1280, height: 844 });
    const dev = bindings[0]?.path.split("/").at(-1) ?? "";
    const detailApi = `/api/v1/orgs/${org.slug}/app-registrations/${hr.id}`;
    let repaired = false;
    // The binding can't break here: its app registration's page says it's
    // Broken, with a client secret to adopt, until the repair is answered.
    await page.route(
      (url) => url.pathname === detailApi,
      async (route) => {
        const response = await route.fetch();
        const body = (await response.json()) as {
          appRegistration: { clientSecrets: Record<string, unknown>[] };
          bindings: Record<string, unknown>[];
        };
        if (!repaired) {
          const [first] = body.appRegistration.clientSecrets;
          if (first) {
            body.appRegistration.clientSecrets.push({
              ...first,
              id: randomUUID(),
              keyId: randomUUID(),
              displayName: "restored-by-hand",
              managed: false,
              exemption: null,
            });
          }
          body.bindings = body.bindings.map((b) =>
            b.id === dev
              ? {
                  ...b,
                  state: "broken",
                  brokenAt: new Date().toISOString(),
                  rotationQueued: false,
                  rotation: null,
                }
              : b,
          );
        }
        await route.fulfill({ response, json: body });
      },
    );
    await page.route(
      (url) => url.pathname === `${detailApi}/bindings/${dev}/repair`,
      async (route) => {
        repaired = true;
        const response = await page.request.get(`${detailApi}/bindings/${dev}`);
        await route.fulfill({ json: (await response.json()) as object });
      },
    );
    await page.goto(hrPath);
    await rowOf("contoso-dev")
      .getByRole("button", { name: "More actions for contoso-dev / test-secret" })
      .click();
    await page.getByRole("menuitem", { name: "Repair…" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Repair the Rotation binding contoso-dev / test-secret",
    });
    await expect(dialog).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
    await dialog.getByRole("button", { name: "Adopt as current" }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("status").filter({ hasText: "Repaired" })).toHaveText(
      "Repaired contoso-dev / test-secret.",
    );
    await page.unrouteAll({ behavior: "wait" });
  });

  await test.step("the Team's Activity names each binding vault first, four different links", async () => {
    // A Note on each, whose entry names its binding.
    for (const b of bindings) {
      const res = await page.request.put(`${b.path.replace(/^\/o\//, "/api/v1/orgs/")}/note`, {
        headers,
        data: { body: `Read by the ${b.vault} job.`, version: 0 },
      });
      expect(res.ok(), await res.text()).toBe(true);
    }
    for (const width of [1280, 390, 320]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/o/${org.slug}/teams/${team.id}?tab=activity`);
      const activity = page.getByRole("table", { name: `Activity of Payments ${org.suffix}` });
      const links = activity.getByRole("link", {
        name: /^contoso-\w+ \/ test-secret, Rotation binding$/,
      });
      // The Notes' entries, and the rotations', name the four: each link
      // says which, where the Key Vault secret's name alone wouldn't.
      await expect(links.first()).toBeVisible();
      expect(new Set(await links.allTextContents())).toEqual(
        new Set(vaults.map((v) => `${v} / test-secret`)),
      );
      for (const vault of vaults) {
        await expect(
          activity.getByRole("row").filter({
            hasText: `Edited the Note on the Rotation binding ${vault} / test-secret of`,
          }),
        ).toHaveCount(1);
      }
      expect(await scrolls()).toBe(0);
      expect(await axeInBothThemes(page)).toEqual([]);
    }
  });

  await test.step("a Registered vault's page names its bindings alone", async () => {
    await page.goto(`/o/${org.slug}/key-vaults/${vaultId("contoso-prod")}`);
    const table = page.getByRole("table", { name: "Rotation bindings on contoso-prod" });
    await expect(table.getByRole("link", { name: "test-secret", exact: true })).toBeVisible();
    await expect(table).not.toContainText("contoso-prod");
  });
});
