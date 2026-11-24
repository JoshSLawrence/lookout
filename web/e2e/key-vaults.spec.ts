import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import {
  createOrganization,
  createTeam,
  inviteMallory,
  orgTab,
  registerFakeContoso,
  seriousAxeViolations,
  signIn,
  unique,
} from "./helpers";

// Organization admins register, share, test, change and remove vaults, and
// the Key Vaults pages have no accessibility violations, with dialogs open
// or not.

interface Me {
  csrfToken: string;
}

interface AppRegistrations {
  appRegistrations: {
    id: string;
    displayName: string;
    clientSecrets: { id: string; displayName: string | null }[];
  }[];
}

/**
 * Binds an app registration's client secret to a vault URI, for the Team,
 * through the API: as an unregistered vault, as every binding is today.
 */
async function bind(page: Page, slug: string, team: string, app: string, vaultUri: string) {
  const headers = {
    "X-Lookout-CSRF": ((await (await page.request.get("/api/v1/me")).json()) as Me).csrfToken,
  };
  const api = `/api/v1/orgs/${slug}/app-registrations`;
  const list = (await (await page.request.get(api)).json()) as AppRegistrations;
  const found = list.appRegistrations.find((a) => a.displayName === app);
  const secret = found?.clientSecrets[0];
  if (!found || !secret) throw new Error(`${app} has no client secret`);
  const claimed = await page.request.post(`${api}/${found.id}/claim`, {
    headers,
    data: { teamId: team.split("/").at(-1) },
  });
  expect(claimed.status()).toBe(200);
  const bound = await page.request.post(`${api}/${found.id}/bindings`, {
    headers,
    data: {
      clientSecretId: secret.id,
      vaultUri,
      keyVaultSecretName: "contoso-payroll",
      adoptCurrentValue: true,
    },
  });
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
    await bind(page, org.slug, teamPath, "Contoso Payroll API", uri);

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
      const row = page.getByRole("row", { name: /Payments production/ });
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
      await page.getByRole("link", { name: "Payments prod" }).click();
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
