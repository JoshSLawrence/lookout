import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import { createOrganization, csrf, inviteMallory, signIn, unique } from "./helpers";

// The Key Vaults page's Connections tab lists the Key Vault connections as a
// table, and each has a page of its own, in tabs: what an Organization admin
// sees and does there, at 1280px and on a phone, and what nobody else can.
// States that take Lookout hours to reach are the API's answers, changed.
// Each test has an Organization of its own, set up through the API, so each
// stays well inside the time a test may take, axe checks and all.

async function post(page: Page, path: string, data: object) {
  const res = await page.request.post(path, { headers: await csrf(page), data });
  expect(res.status()).toBe(201);
  return (await res.json()) as { id: string };
}

/** Answers GET path from now on with what the API answers now, once change has changed it. */
async function change(
  page: Page,
  path: string,
  changeBody: (body: Record<string, unknown>) => void,
) {
  const response = await page.request.get(path);
  expect(response.status()).toBe(200);
  const body = (await response.json()) as Record<string, unknown>;
  changeBody(body);
  await page.route(`**${path}`, (route) =>
    route.request().method() === "GET" ? route.fulfill({ json: body }) : route.fallback(),
  );
}

const minutesAgo = (n: number) => new Date(Date.now() - n * 60_000).toISOString();

/**
 * Signs in as an Organization admin of a new Organization with two Key Vault
 * connections, Vault writer, which two Registered vaults are reached with,
 * and Spare writer, which nothing uses.
 */
async function setUp(page: Page) {
  const org = unique("E2E Vault writers");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const add = (displayName: string) =>
    post(page, `${api}/key-vault-connections`, {
      displayName,
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    });
  const writer = await add("Vault writer");
  const spare = await add("Spare writer");
  const host = (name: string) =>
    `${name}-${org.suffix}`.slice(0, 24).replace(/-$/, "") + ".vault.azure.net";
  for (const [name, prefix] of [
    ["Payments production", "kv-p"],
    ["Shared platform", "kv-s"],
  ] as const) {
    await post(page, `${api}/key-vaults`, {
      name,
      vaultUri: `https://${host(prefix)}/`,
      connection: { kind: "key_vault", id: writer.id },
      sharing: { allTeams: true },
    });
  }
  const tab = `/o/${org.slug}/key-vaults/connections`;
  const table = page.getByRole("table", { name: "Key Vault connections" });
  return {
    org,
    api,
    writer,
    spare,
    tab,
    pagePath: `${tab}/${writer.id}`,
    table,
    row: (name: string) => table.getByRole("row", { name: new RegExp(`^${name}`) }),
    tabs: page.getByRole("tablist", { name: "Vault writer" }),
    heading: (name = "Vault writer") => page.getByRole("heading", { level: 1, name }),
  };
}

test("the Connections tab lists Key Vault connections as rows, and a row's menu tests one", async ({
  page,
}) => {
  const { tab, pagePath, row } = await setUp(page);

  await test.step("the Connections tab lists them as rows", async () => {
    await page.goto(tab);
    await expect(page.getByRole("status").filter({ hasText: /Key Vault connection/ })).toHaveText(
      "2 Key Vault connections",
    );
    await expect(row("Vault writer")).toContainText("Healthy");
    await expect(
      row("Vault writer").getByRole("link", { name: "2 vaults use Vault writer" }),
    ).toHaveAttribute("href", `${pagePath}?tab=vaults`);
    await expect(row("Spare writer")).toContainText("0");
    // The Entra connections table stays, read-only.
    await expect(page.getByRole("heading", { name: "Entra connections" })).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("a row's menu tests its connection", async () => {
    await row("Vault writer").getByRole("button", { name: "Actions for Vault writer" }).click();
    const menu = page.getByRole("menu", { name: "Actions for Vault writer" });
    await expect(menu.getByRole("menuitem")).toHaveText([
      "Open",
      "Test the connection",
      "Edit…",
      "Remove…",
    ]);
    expect(await axeInBothThemes(page)).toEqual([]);
    // What the test finds is said in a status region that's there, empty,
    // before it's pressed, so a screen reader announces it.
    await expect(page.getByRole("status").and(page.locator(":empty"))).toHaveCount(1);
    await menu.getByRole("menuitem", { name: "Test the connection" }).click();
    await expect(page.getByRole("status").filter({ hasText: /^Vault writer: / })).toContainText(
      "Lookout got a Key Vault token with it",
    );
  });
});

test("a Key Vault connection's page has its tabs in the URL, and is linked to", async ({
  page,
}) => {
  const { org, writer, tab, pagePath, row, tabs, heading } = await setUp(page);
  await page.goto(tab);

  await test.step("its name opens its page, on the Connection tab", async () => {
    await row("Vault writer").getByRole("link", { name: "Vault writer", exact: true }).click();
    await expect(heading()).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`${pagePath}$`));
    const crumbs = page.getByRole("navigation", { name: "Breadcrumb" });
    await expect(crumbs.getByRole("link", { name: "Key Vaults", exact: true })).toBeVisible();
    await expect(crumbs.getByRole("link", { name: "Connections", exact: true })).toHaveAttribute(
      "href",
      tab,
    );
    await expect(crumbs.getByText("Vault writer", { exact: true })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await expect(tabs.getByRole("tab")).toHaveText([
      "Connection",
      "Vaults 2",
      "Details",
      "Activity",
    ]);
    await expect(tabs.getByRole("tab", { name: "Connection" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page.getByRole("region", { name: "Client secret" })).toBeVisible();
    await expect(page.getByRole("region", { name: "Access" })).toContainText(
      "Lookout checks this connection every 6 hours.",
    );
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("it has self-rotation turned off from its page", async () => {
    // Its page has its Test's status region before Test is pressed.
    await expect(page.getByRole("status").and(page.locator(":empty"))).toHaveCount(1);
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
  });

  await test.step("its tabs are in the URL", async () => {
    await tabs.getByRole("tab", { name: /^Vaults/ }).click();
    await expect(page).toHaveURL(new RegExp(`${pagePath}\\?tab=vaults$`));
    const vaults = page.getByRole("table", { name: "Vaults that use Vault writer" });
    await expect(vaults.getByRole("link", { name: "Payments production" })).toBeVisible();
    await expect(vaults.getByRole("link", { name: "Shared platform" })).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.goto(`${pagePath}?tab=details`);
    await expect(tabs.getByRole("tab", { name: "Details" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(page.getByRole("region", { name: "Details" })).toContainText(writer.id);
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.goto(`${pagePath}?tab=activity`);
    await expect(
      page.getByText(/^Added the Key Vault connection Vault writer/).first(),
    ).toBeVisible();
    await expect(page.getByText(/Spare writer/)).toHaveCount(0);
    expect(await axeInBothThemes(page)).toEqual([]);
    await tabs.getByRole("tab", { name: "Connection" }).click();
    await expect(page).toHaveURL(new RegExp(`${pagePath}$`));
  });

  await test.step("an old link to it on the Connections tab opens its page", async () => {
    await page.goto(`${tab}#${writer.id}`);
    await expect(heading()).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`${pagePath}$`));
  });

  await test.step("a vault's page names it as a link to its page", async () => {
    await page.goto(`/o/${org.slug}/key-vaults`);
    await page.getByRole("link", { name: "Payments production" }).click();
    await page.getByRole("link", { name: "Vault writer", exact: true }).click();
    await expect(heading()).toBeVisible();
  });
});

test("a Key Vault connection no vault uses, and an ID there's no connection for", async ({
  page,
}) => {
  const { spare, tab, heading } = await setUp(page);

  await test.step("a connection no vault uses says so on its Vaults tab", async () => {
    await page.goto(`${tab}/${spare.id}?tab=vaults`);
    await expect(heading("Spare writer")).toBeVisible();
    await expect(page.getByText("No Registered vault uses this connection yet")).toBeVisible();
    expect(await axeInBothThemes(page)).toEqual([]);
  });

  await test.step("an ID there's no connection for", async () => {
    await page.goto(`${tab}/${randomUUID()}`);
    await expect(heading("Key Vault connection not found")).toBeVisible();
    await expect(page.getByRole("alert")).toBeVisible();
  });
});

test("a failing Key Vault connection whose client secret Lookout can't rotate, and on a phone", async ({
  page,
}) => {
  const { api, writer, tab, pagePath, table, row, heading } = await setUp(page);

  await test.step("a failing connection whose client secret Lookout can't rotate", async () => {
    const unreachable = "Entra rejected the client secret.";
    const failing = {
      health: "failing",
      failingSince: minutesAgo(24 * 60),
      lastTest: {
        ok: false,
        problem: "invalid_secret",
        message: unreachable,
        testedAt: minutesAgo(4),
      },
    };
    const blocked =
      "Lookout rotates the Key Vault connection's client secret through the Entra connection of the same Entra tenant, and this Organization has no such Entra tenant registered. Register it to let Lookout rotate it.";
    await change(page, `${api}/key-vault-connections/${writer.id}`, (c) => {
      Object.assign(c, failing);
      Object.assign(c.selfRotation as object, {
        status: "blocked",
        expiryStatus: "unseen",
        expiresAt: null,
        problem: blocked,
      });
    });
    await change(page, `${api}/key-vault-connections`, (list) => {
      for (const c of list.connections as { id: string }[]) {
        if (c.id === writer.id) Object.assign(c, failing);
      }
    });
    await page.goto(pagePath);
    await expect(heading()).toBeVisible();
    const panel = page.getByRole("tabpanel");
    // The Callout, first, says since when; the Access card has it too.
    await expect(panel.getByText(/^Failing since \w/)).toBeVisible();
    await expect(panel).toContainText("Its 2 vaults fail with it");
    await expect(page.getByText("Self-rotation: Can’t rotate")).toBeVisible();
    await expect(page.getByRole("region", { name: "Client secret" })).toContainText(blocked);
    // It was so when the page loaded, so nothing is read out.
    await expect(page.getByRole("alert")).toHaveCount(0);
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.goto(tab);
    await expect(row("Vault writer")).toContainText("Failing");
    await expect(page.getByRole("status").filter({ hasText: /Key Vault connection/ })).toHaveText(
      "2 Key Vault connections · 1 failing",
    );
  });

  await test.step("on a phone", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(tab);
    await expect(row("Vault writer")).toContainText("Failing");
    await expect(row("Vault writer")).toContainText("2 vaults");
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    expect(await axeInBothThemes(page)).toEqual([]);
    await page.goto(pagePath);
    await expect(heading()).toBeVisible();
    await expect(page.getByRole("button", { name: "Remove…" })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    expect(await axeInBothThemes(page)).toEqual([]);
    // The narrowest phone too: the table, the page and each of its tabs.
    await page.setViewportSize({ width: 320, height: 640 });
    // Each with its own content loaded, which is what could be too wide.
    for (const [path, loaded] of [
      [tab, table.getByRole("link", { name: "Vault writer", exact: true })],
      [pagePath, page.getByRole("region", { name: "Client secret" })],
      [
        `${pagePath}?tab=vaults`,
        page
          .getByRole("table", { name: "Vaults that use Vault writer" })
          .getByRole("link", { name: "Payments production" }),
      ],
      [
        `${pagePath}?tab=details`,
        page.getByRole("region", { name: "Details" }).getByText(writer.id),
      ],
      [
        `${pagePath}?tab=activity`,
        page.getByText(/^Added the Key Vault connection Vault writer/).first(),
      ],
    ] as const) {
      await page.goto(path);
      await expect(loaded).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBe(320);
    }
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.unrouteAll();
  });
});

test("a Key Vault connection removed from its page goes back to the Connections tab", async ({
  page,
}) => {
  const { spare, tab, row } = await setUp(page);

  await test.step("removed from its page, it goes back to the Connections tab", async () => {
    await page.goto(`${tab}/${spare.id}`);
    await page.getByRole("button", { name: "Remove…" }).click();
    const dialog = page.getByRole("dialog", { name: "Remove Spare writer?" });
    await dialog.getByLabel("Type Spare writer to confirm").fill("Spare writer");
    await dialog.getByRole("button", { name: "Remove connection" }).click();
    await expect(page).toHaveURL(new RegExp(`${tab}$`));
    await expect(page.getByRole("heading", { name: "Key Vault connections" })).toBeFocused();
    await expect(row("Spare writer")).toHaveCount(0);
  });
});

test("nobody but Organization admins sees Key Vault connections", async ({ page, browser }) => {
  const { org, pagePath } = await setUp(page);

  await test.step("nobody else sees them", async () => {
    const mallory = await inviteMallory(page, browser, org);
    await mallory.goto(pagePath);
    await expect(mallory.getByText(/Only Organization admins can see/)).toBeVisible();
    await expect(mallory.getByRole("button", { name: "Test connection" })).toHaveCount(0);
    expect(await axeInBothThemes(mallory)).toEqual([]);
    await mallory.context().close();
  });
});
