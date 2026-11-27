import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import { createOrganization, csrf, signIn, unique } from "./helpers";

// How Registered vaults and Key Vault connections are doing, as Organization
// admins see it: what's really so of ones that work, and the states that take
// Lookout minutes or hours to find, as the API would return them. The server's
// own tests cover how it finds them.

interface Failing {
  health: string;
  failingSince: string | null;
  lastTest: { ok: boolean; problem: string | null; message: string; testedAt: string };
}

/** What the API answers with, of what these change. */
interface Body {
  vaults: { id: string }[];
  vault: object;
  /** The Key Vault connections, or the Overview's count of what's wrong. */
  connections: object;
}

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();

function failed(health: "failing" | "retrying", problem: string, message: string): Failing {
  return {
    health,
    failingSince: health === "failing" ? minutesAgo(24 * 60) : null,
    lastTest: { ok: false, problem, message, testedAt: minutesAgo(4) },
  };
}

/**
 * Answers from now on with what the API does now, once changeBody has changed it. It
 * asks only now, so nothing is still being asked for when the page moves on.
 */
async function change(page: Page, path: string, changeBody: (body: Body) => void) {
  const response = await page.request.get(path);
  expect(response.status()).toBe(200);
  const body = (await response.json()) as Body;
  await page.route(`**${path}`, (route) => {
    changeBody(body);
    return route.fulfill({ json: body });
  });
}

async function post(page: Page, path: string, data: object) {
  const res = await page.request.post(path, { headers: await csrf(page), data });
  expect(res.status()).toBe(201);
  return (await res.json()) as { id: string };
}

test("Organization admins see how vaults and connections are doing", async ({ page }) => {
  const org = unique("E2E Vault health");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const connection = await post(page, `${api}/key-vault-connections`, {
    displayName: "Vault writer",
    tenantId: randomUUID(),
    clientId: randomUUID(),
    clientSecret: "a-fake-secret",
  });
  const host = (name: string) =>
    `${name}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
  const register = (name: string, prefix: string) =>
    post(page, `${api}/key-vaults`, {
      name,
      vaultUri: `https://${host(prefix)}/`,
      connection: { kind: "key_vault", id: connection.id },
      sharing: { allTeams: true },
    });
  const payments = await register("Payments production", "kv-p");
  await register("Shared platform", "kv-s");

  const vaults = page.getByRole("table", { name: "Registered vaults", exact: true });
  const connectionPage = `/o/${org.slug}/key-vaults/connections/${connection.id}`;
  const access = page.getByRole("region", { name: "Access" });
  const openVault = async () => {
    await page.goto(`/o/${org.slug}/key-vaults/${payments.id}`);
    await expect(
      page.getByRole("heading", { name: /Payments production/, level: 1 }),
    ).toBeVisible();
  };

  await test.step("what has just been tested is healthy", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await expect(vaults.getByText("Healthy")).toHaveCount(2);
    await expect(vaults.getByText(/^Checked /)).toHaveCount(2);
    await openVault();
    await expect(page.getByText("Lookout checks this vault every 6 hours.")).toBeVisible();
    await page.getByRole("button", { name: "Test vault" }).click();
    await expect(page.getByRole("status")).toContainText("The test passed.");
    await page.goto(connectionPage);
    await expect(access.getByText("Healthy")).toBeVisible();
    await expect(access).toContainText("Lookout checks this connection every 6 hours.");
  });

  const unreachable =
    "Lookout can't reach this vault. Check DNS and private endpoint line-of-sight from Lookout to the vault, or whether the vault still exists: a deleted vault's name no longer resolves. Then try again.";
  let health = failed("failing", "unreachable", unreachable);
  await change(page, `${api}/key-vaults`, ({ vaults }) => {
    for (const v of vaults) if (v.id === payments.id) Object.assign(v, health);
  });
  await change(page, `${api}/key-vaults/${payments.id}`, ({ vault }) => {
    Object.assign(vault, health);
  });
  await change(page, `${api}/key-vault-connections`, ({ connections }) => {
    for (const c of connections as object[]) {
      Object.assign(c, failed("failing", "invalid_secret", "Entra rejected the client secret."));
    }
  });
  await change(page, `${api}/key-vault-connections/${connection.id}`, (body) => {
    Object.assign(body, failed("failing", "invalid_secret", "Entra rejected the client secret."));
  });
  await change(
    page,
    `${api}/app-registration-summary?expiringWithinDays=30&includeConnections=true`,
    (summary) => {
      const first = {
        connection: "vault",
        name: "Payments production",
        registeredVaultId: payments.id,
        problem: "check_failing",
        checkProblem: "unreachable",
        at: minutesAgo(24 * 60),
      };
      summary.connections = {
        total: 3,
        withProblems: 1,
        mailHasProblems: false,
        keyVaultWithProblems: 0,
        vaultsWithProblems: 1,
        first,
        objects: [first],
      };
    },
  );

  await test.step("a vault that's failing", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await expect(page.getByRole("status").filter({ hasText: /Registered vault/ })).toContainText(
      "· 1 failing",
    );
    await expect(vaults.getByRole("row", { name: /Payments production/ })).toContainText(
      "FailingSince",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    await openVault();
    await expect(page.getByText(unreachable)).toBeVisible();
    await expect(page.getByText(/Rotations into this vault fail until it passes/)).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("one that Lookout is trying again", async () => {
    health = failed("retrying", "unreachable", unreachable);
    await openVault();
    await expect(page.getByText("Check failed, retrying")).toBeVisible();
    await expect(page.getByText(/This may pass by itself/)).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("a connection that's failing, on a phone too", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(connectionPage);
    await expect(access.getByText("Failing", { exact: true })).toBeVisible();
    await expect(page.getByRole("tabpanel")).toContainText(
      "Its 2 vaults fail with it and are listed once",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    await page.goto(`/o/${org.slug}/key-vaults`);
    await expect(vaults).toContainText("Check failed, retrying");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  });

  await test.step("the Overview", async () => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(`/o/${org.slug}`);
    const callout = page.getByRole("alert");
    await expect(callout).toContainText("1 of 3 connections and vaults has a problem");
    await expect(callout).toContainText("or the vault was deleted.");
    expect(await axeInBothThemes(page)).toEqual([]);
    await callout.getByRole("link", { name: "Open Payments production" }).click();
    await expect(page).toHaveURL(new RegExp(`/key-vaults/${payments.id}$`));
  });
});
