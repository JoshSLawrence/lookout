import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import {
  allowUnregisteredVaults,
  createOrganization,
  createTeam,
  csrf,
  inviteMallory,
  orgTab,
  registerFakeContoso,
  seriousAxeViolations,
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

for (const colorScheme of ["light", "dark"] as const) {
  test(`an Organization admin registers and manages a vault in the ${colorScheme} theme`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    await page.emulateMedia({ colorScheme });
    const org = unique(`E2E Vaults ${colorScheme}`);
    const team = `Payments ${org.suffix.slice(-6)}`;
    const tenant = `Contoso ${org.suffix}`;
    const vault = `kv-${org.suffix}`.slice(0, 24).replace(/-$/, "");
    const uri = `https://${vault}.vault.azure.net/`;
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const teamPath = await createTeam(page, team);
    await registerFakeContoso(page, { tenantId: randomUUID(), displayName: tenant });
    await allowUnregisteredVaults(page, org.slug);
    await bind(page, org.slug, teamPath, "Contoso Payroll API", uri);
    const registeredVaults = page.getByRole("table", { name: "Registered vaults", exact: true });

    await test.step("register it", async () => {
      await orgTab(page, "Key Vaults").click();
      await expect(page.getByText("No Registered vaults yet")).toBeVisible();
      expect(await seriousAxeViolations(page)).toEqual([]);

      await page.getByRole("button", { name: "Register a vault" }).click();
      const form = page.getByRole("form", { name: "Register a vault" });
      await expect(form.getByLabel("Name")).toBeFocused();
      await form.getByLabel("Name").fill("Payments production");
      // A vault that refuses Lookout isn't saved.
      await form.getByLabel("Vault URI").fill("https://lookout-fake-forbidden.vault.azure.net/");
      await form.getByLabel("Connection").selectOption({ label: tenant });
      await form.getByRole("combobox", { name: "Add a Team" }).fill(team);
      await form.getByRole("option", { name: team }).click();
      await expect(form.getByRole("button", { name: `Remove ${team}` })).toBeVisible();
      expect(await seriousAxeViolations(page)).toEqual([]);
      await form.getByRole("button", { name: "Test and register" }).click();
      await expect(form.getByRole("alert")).toContainText(
        `Grant ${tenant}'s Entra connection (client ID`,
      );
      expect(await seriousAxeViolations(page)).toEqual([]);
      await form.getByLabel("Vault URI").fill(uri);
      await form.getByRole("button", { name: "Test and register" }).click();
      await expect(form).toBeHidden();
    });

    await test.step("list it", async () => {
      await expect(page.getByText("1 Registered vault · 0 Rotation bindings")).toBeVisible();
      const row = registeredVaults.getByRole("row", { name: /Payments production/ });
      await expect(row).toContainText(`${vault}.vault.azure.net`);
      await expect(row).toContainText("1 more as an unregistered vault");
      await expect(row.getByRole("link", { name: team })).toHaveAttribute("href", teamPath);
      expect(await seriousAxeViolations(page)).toEqual([]);
      await row.getByRole("link", { name: "Payments production" }).click();
    });

    await test.step("its page", async () => {
      await expect(
        page.getByRole("heading", { name: "Payments production", level: 1 }),
      ).toBeVisible();
      await expect(page.getByText("Reachable")).toBeVisible();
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
      await page.getByRole("button", { name: "Test vault" }).click();
      await expect(page.getByRole("status").getByText("The test passed.")).toBeVisible();
      expect(await seriousAxeViolations(page)).toEqual([]);
      await page.getByRole("button", { name: "Test vault" }).click();
      await expect(page.getByRole("alert")).toContainText("at most once every 10 seconds");
    });

    await test.step("edit it", async () => {
      await page.getByRole("button", { name: "Edit" }).click();
      const form = page.getByRole("form", { name: "Edit Payments production" });
      await expect(form.getByLabel("Vault URI")).toBeHidden();
      expect(await seriousAxeViolations(page)).toEqual([]);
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
      await page.getByRole("button", { name: `Remove ${tenant}` }).click();
      const form = page.getByRole("form", { name: `Remove ${tenant}` });
      await form.getByLabel(/to confirm/).fill(tenant);
      await form.getByRole("button", { name: "Remove Entra tenant" }).click();
      await expect(form.getByRole("alert")).toContainText("The Registered vault Payments prod");
      expect(await seriousAxeViolations(page)).toEqual([]);
      await form.getByRole("link", { name: "Open Key Vaults" }).click();
    });

    await test.step("remove it", async () => {
      await registeredVaults.getByRole("link", { name: "Payments prod" }).click();
      await page.getByRole("button", { name: "Remove", exact: true }).click();
      const form = page.getByRole("form", { name: "Remove Payments prod" });
      await expect(form.getByRole("button", { name: "Remove vault" })).toBeDisabled();
      expect(await seriousAxeViolations(page)).toEqual([]);
      await form.getByLabel(/to confirm/).fill("Payments prod");
      await form.getByRole("button", { name: "Remove vault" }).click();
      await expect(page.getByText("No Registered vaults yet")).toBeVisible();
    });

    await test.step("it's in the audit log, and the Team's Activity", async () => {
      await orgTab(page, "Audit log").click();
      await expect(
        page.getByText(`Registered the vault Payments production (${uri})`),
      ).toBeVisible();
      await expect(
        page.getByText("Shared the Registered vault Payments prod with All Teams"),
      ).toBeVisible();
      await page.goto(`${teamPath}?tab=activity`);
      await expect(
        page.getByText(`Shared the Registered vault Payments production with ${team}`),
      ).toBeVisible();
      await expect(page.getByText(/Registered the vault/)).toBeHidden();
    });
  });
}

test("only Organization admins see Key Vaults", async ({ page, browser }) => {
  const org = unique("E2E Vault Members");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const mallory = await inviteMallory(page, browser, org);
  await expect(orgTab(mallory, "Teams")).toBeVisible();
  await expect(orgTab(mallory, "Key Vaults")).toBeHidden();
  await mallory.goto(`/o/${org.slug}/key-vaults`);
  await expect(mallory.getByText(/Only Organization admins can see/)).toBeVisible();
  expect(await seriousAxeViolations(mallory)).toEqual([]);
  await mallory.context().close();
});

interface Vault {
  id: string;
  version: number;
}

/** Registers a vault through the API, as an Organization admin. */
async function register(
  page: Page,
  slug: string,
  vault: { name: string; vaultUri: string; entraTenantId: string; sharing: object },
) {
  const res = await page.request.post(`/api/v1/orgs/${slug}/key-vaults`, {
    headers: await csrf(page),
    data: vault,
  });
  expect(res.status()).toBe(201);
  return (await res.json()) as Vault;
}

for (const colorScheme of ["light", "dark"] as const) {
  test(`a Team owner binds to a Registered vault shared with their Team in the ${colorScheme} theme`, async ({
    page,
    browser,
  }) => {
    test.setTimeout(150_000);
    await page.emulateMedia({ colorScheme });
    const org = unique(`E2E Bind Vault ${colorScheme}`);
    const teamName = `Payments ${org.suffix.slice(-6)}`;
    const entraTenantId = randomUUID();
    const host = (prefix: string) =>
      `${prefix}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
    const appName = "Contoso HR Portal";

    // Mallory is a plain Organization member who owns a Team. Avery, an
    // Organization admin, claims an app registration for it and shares two
    // of three vaults with it.
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const mallory = await inviteMallory(page, browser, org);
    await mallory.emulateMedia({ colorScheme });
    const teamPath = await createTeam(mallory, teamName);
    const teamId = teamPath.split("/").at(-1);
    await registerFakeContoso(page, {
      tenantId: entraTenantId,
      displayName: `Contoso ${org.suffix}`,
    });
    const app = await claim(page, org.slug, teamPath, appName);
    await allowUnregisteredVaults(page, org.slug);
    const uri = (prefix: string) => `https://${host(prefix)}/`;
    const production = await register(page, org.slug, {
      name: "Payments production",
      vaultUri: uri("kv-p"),
      entraTenantId,
      sharing: { allTeams: false, teamIds: [teamId] },
    });
    await register(page, org.slug, {
      name: "Shared platform",
      vaultUri: uri("kv-s"),
      entraTenantId,
      sharing: { allTeams: true },
    });
    await register(page, org.slug, {
      name: "Executive vault",
      vaultUri: uri("kv-x"),
      entraTenantId,
      sharing: { allTeams: false, teamIds: [] },
    });

    const appPath = `/o/${org.slug}/app-registrations/${app.id}`;
    const card = (p: Page) =>
      p.getByRole("listitem", { name: "Rotation binding contoso-hr-portal-client-secret" });

    await test.step("choose a vault", async () => {
      await mallory.goto(appPath);
      await mallory.getByRole("button", { name: "Create a Rotation binding" }).click();
      const form = mallory.getByRole("form", { name: "Create a Rotation binding" });
      await expect(form.getByLabel("Client secret", { exact: true })).toBeFocused();
      const group = form.getByRole("radiogroup", { name: "Key Vault" });
      await expect(group.getByRole("radio")).toHaveCount(3);
      await expect(group).toContainText(host("kv-p"));
      await expect(group).toContainText("All Teams");
      await expect(form).not.toContainText("Executive vault");
      await expect(form.getByRole("button", { name: "Create and rotate" })).toBeDisabled();
      expect(await seriousAxeViolations(mallory)).toEqual([]);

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
      expect(await seriousAxeViolations(mallory)).toEqual([]);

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
      expect(await seriousAxeViolations(mallory)).toEqual([]);
      await form.getByRole("button", { name: "Create and rotate" }).click();
      await expect(form).toBeHidden();
    });

    await test.step("it rotates there, and its card names the vault", async () => {
      await expect(async () => {
        await mallory.reload();
        await expect(
          card(mallory).getByRole("list", {
            name: "Superseded client secrets of contoso-hr-portal-client-secret",
          }),
        ).toContainText("hr-portal", { timeout: 2_000 });
      }).toPass({ timeout: 60_000 });
      await expect(card(mallory)).toContainText("Payments production");
      await expect(card(mallory)).toContainText(uri("kv-p"));
      await expect(card(mallory).getByRole("link", { name: "Payments production" })).toHaveCount(0);
      expect(await seriousAxeViolations(mallory)).toEqual([]);
      // Only Organization admins may open the vault's page.
      await page.goto(appPath);
      await card(page).getByRole("link", { name: "Payments production" }).click();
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
      const edit = card(mallory).getByRole("button", {
        name: "Edit contoso-hr-portal-client-secret",
      });
      const form = mallory.getByRole("form", { name: "Edit contoso-hr-portal-client-secret" });
      const kept = form.getByRole("radio", {
        name: `Payments production no longer shared with ${teamName}`,
      });
      await edit.click();
      await expect(kept).toBeChecked();
      await expect(kept).toBeFocused();
      expect(await seriousAxeViolations(mallory)).toEqual([]);
      await form.getByLabel("Key Vault secret name").fill("renamed");
      await form.getByRole("button", { name: "Save" }).click();
      await expect(form.getByRole("alert")).toContainText("can't bind to this vault");
      await expect(form.getByRole("alert")).toBeInViewport();
      await expect(kept).toBeFocused();
      await form.getByLabel("Key Vault secret name").fill("contoso-hr-portal-client-secret");
      await form.getByLabel("Rotation threshold (days)").fill("21");
      await form.getByRole("button", { name: "Save" }).click();
      await expect(form).toBeHidden();
      await expect(card(mallory)).toContainText("Payments production");
    });
    await mallory.context().close();
  });
}

for (const colorScheme of ["light", "dark"] as const) {
  test(`an Organization admin allows unregistered vaults, and then doesn't, in the ${colorScheme} theme`, async ({
    page,
    browser,
  }) => {
    test.setTimeout(150_000);
    await page.emulateMedia({ colorScheme });
    const org = unique(`E2E Raw Vaults ${colorScheme}`);
    const teamName = `Payments ${org.suffix.slice(-6)}`;
    const tenant = `Contoso ${org.suffix}`;
    const entraTenantId = randomUUID();
    const host = (prefix: string) =>
      `${prefix}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
    const uri = (prefix: string) => `https://${host(prefix)}/`;

    // Mallory is a plain Organization member who owns a Team.
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    const mallory = await inviteMallory(page, browser, org);
    await mallory.emulateMedia({ colorScheme });
    const teamPath = await createTeam(mallory, teamName);
    await registerFakeContoso(page, { tenantId: entraTenantId, displayName: tenant });
    const app = await claim(page, org.slug, teamPath, "Contoso HR Portal");
    const appPath = `/o/${org.slug}/app-registrations/${app.id}`;
    const create = async () => {
      await mallory.goto(appPath);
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
      expect(await seriousAxeViolations(page)).toEqual([]);

      const form = await create();
      await expect(form).toContainText(`No Key Vault is shared with ${teamName}`);
      await expect(form).toContainText(
        `${org.name} only allows new Rotation bindings to Registered vaults. Ask an Organization admin`,
      );
      await expect(form.getByLabel("Vault URI")).toHaveCount(0);
      await expect(form.getByRole("button", { name: "Create and rotate" })).toBeDisabled();
      expect(await seriousAxeViolations(mallory)).toEqual([]);
    });

    await test.step("allow them, with one connection", async () => {
      await change.click();
      await expect(settings.getByRole("radio", { name: "Registered vaults only" })).toBeChecked();
      expect(await seriousAxeViolations(page)).toEqual([]);
      await settings.getByRole("radio", { name: "Registered vaults, or any vault URI" }).check();
      await settings
        .getByLabel("Connection for unregistered vaults")
        .selectOption({ label: tenant });
      await expect(settings).toContainText(
        `Any Team owner can then write to any vault ${tenant}’s Entra connection can write to`,
      );
      expect(await seriousAxeViolations(page)).toEqual([]);
      await settings.getByRole("button", { name: "Save" }).click();
      await expect(settings).toBeHidden();
      await expect(change).toBeFocused();
      await expect(region).toContainText("Allowed");
      await expect(region.getByRole("link", { name: tenant })).toBeVisible();
    });

    await test.step("a Team owner binds to one by its URI", async () => {
      const form = await create();
      await form.getByLabel("Vault URI").fill(uri("kv-raw"));
      await form.getByRole("button", { name: "Create and rotate" }).click();
      await expect(form).toBeHidden();
      await expect(
        mallory.getByRole("listitem", {
          name: "Rotation binding contoso-hr-portal-client-secret",
        }),
      ).toContainText(uri("kv-raw"));
    });

    const row = page
      .getByRole("table", { name: "Unregistered vaults" })
      .getByRole("row", { name: host("kv-raw") });

    await test.step("turned off, the binding keeps its vault", async () => {
      await page.reload();
      await expect(row).toContainText(`Reached with ${tenant}`);
      await expect(row.getByRole("link", { name: teamName })).toHaveAttribute("href", teamPath);
      await change.click();
      await settings.getByRole("radio", { name: "Registered vaults only" }).check();
      await expect(settings).toContainText(
        "Nothing changes for the 1 Rotation binding on unregistered vaults.",
      );
      expect(await seriousAxeViolations(page)).toEqual([]);
      await settings.getByRole("button", { name: "Save" }).click();
      await expect(region).toContainText("If you allow them again, the connection is");
      expect(await seriousAxeViolations(page)).toEqual([]);

      await mallory.reload();
      const name = "contoso-hr-portal-client-secret";
      await mallory.getByRole("button", { name: `Edit ${name}` }).click();
      const form = mallory.getByRole("form", { name: `Edit ${name}` });
      await expect(form.getByRole("radio", { name: host("kv-raw") })).toBeChecked();
      await form.getByLabel("Key Vault secret name").fill("renamed");
      await expect(form).toContainText("Another name moves this Rotation binding");
      await expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
      expect(await seriousAxeViolations(mallory)).toEqual([]);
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
      expect(await seriousAxeViolations(page)).toEqual([]);
      await row.getByRole("link", { name: "Review" }).click();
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
    await mallory.context().close();
  });
}
