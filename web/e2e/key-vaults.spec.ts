import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import {
  allowUnregisteredVaults,
  createOrganization,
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
    // Its State column has room for its line, ahead of the others.
    await page.setViewportSize({ width: 1024, height: 800 });
    const state = page
      .getByRole("row", { name: /Contoso Payroll API/ })
      .getByRole("cell")
      .last();
    expect((await state.boundingBox())?.width).toBeGreaterThanOrEqual(248);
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
    await mallory.getByRole("button", { name: `Edit ${name}` }).click();
    const form = mallory.getByRole("form", { name: `Edit ${name}` });
    await expect(form.getByRole("radio", { name: host("kv-raw") })).toBeChecked();
    await form.getByLabel("Key Vault secret name").fill("renamed");
    await expect(form).toContainText("Another name moves this Rotation binding");
    await expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await form.getByLabel("Key Vault secret name").fill(name);
    await form.getByLabel("Rotation threshold (days)").fill("21");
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
      ).toContainText(`Superseded of ${kvName}`, { timeout: 2_000 });
    }).toPass({ timeout: 60_000 });
    await mallory.getByRole("tab", { name: /^Rotation bindings/ }).click();
    await expect(bindingRow(mallory)).toContainText("Payments production");
    await expect(bindingRow(mallory)).not.toContainText(host("kv-p"));
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await bindingRow(mallory).getByRole("link", { name: kvName }).click();
    const rail = (p: Page) => p.getByRole("complementary", { name: `About ${kvName}` });
    await expect(rail(mallory)).toContainText("Payments production");
    await expect(rail(mallory)).toContainText(uri("kv-p"));
    await expect(rail(mallory).getByRole("link", { name: "Payments production" })).toHaveCount(0);
    // Only Organization admins may open the vault's page.
    await page.goto(appPath);
    await bindingRow(page).getByRole("link", { name: kvName }).click();
    await rail(page).getByRole("link", { name: "Payments production" }).click();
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
    const form = mallory.getByRole("form", { name: "Edit contoso-hr-portal-client-secret" });
    const kept = form.getByRole("radio", {
      name: `Payments production no longer shared with ${teamName}`,
    });
    await bindingRow(mallory)
      .getByRole("button", { name: `More actions for ${kvName}` })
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
    await form.getByLabel("Rotation threshold (days)").fill("21");
    await form.getByRole("button", { name: "Save" }).click();
    await expect(form).toBeHidden();
    await expect(bindingRow(mallory)).toContainText("Payments production");
  });
  await mallory.context().close();
});
