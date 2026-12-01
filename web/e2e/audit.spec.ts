import { randomUUID } from "node:crypto";
import { readFile } from "node:fs/promises";

import { expect, test } from "@playwright/test";

import { axeInBothThemes } from "./axe";
import { createOrganization, csrf, orgTab, signIn, unique } from "./helpers";
import { expectStacked } from "./stacked";

test("an Organization admin filters the audit log, and the filters stay in the URL", async ({
  page,
}) => {
  const org = unique("E2E Audit");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // Something to filter for: a settings change.
  await orgTab(page, "Defaults").click();
  await page
    .getByRole("form", { name: "Organization defaults" })
    .getByRole("combobox", { name: "Organization time zone" })
    .selectOption("Europe/London");
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");

  await orgTab(page, "Audit log").click();
  const created = page.getByRole("row", { name: /Created the Organization/ });
  const timeZone = page.getByRole("row", { name: /Changed the Organization’s time zone/ });
  await expect(created).toBeVisible();
  await expect(timeZone).toBeVisible();

  const filters = page.getByRole("search", { name: "Filter the audit log" });
  await filters.getByRole("combobox", { name: "Action" }).selectOption("group:settings");
  await expect(page).toHaveURL(/[?&]group=settings/);
  await expect(timeZone).toBeVisible();
  await expect(created).toHaveCount(0);
  await expect(page.getByRole("status")).toHaveText("1 entry · matching these filters");

  // A shared link opens the same filtered log.
  await page.reload();
  await expect(timeZone).toBeVisible();
  await expect(created).toHaveCount(0);

  // Lookout itself changed nothing here.
  await filters.getByRole("button", { name: "More filters" }).click();
  await filters.getByRole("combobox", { name: "Actor" }).fill("lookout");
  await filters.getByRole("option", { name: "Lookout (system)" }).click();
  await expect(page.getByText("Nothing matches these filters")).toBeVisible();

  await filters.getByRole("button", { name: "Clear filters" }).click();
  await expect(page).not.toHaveURL(/\?/);
  await expect(created).toBeVisible();
  await expect(timeZone).toBeVisible();
});

test("an Organization admin downloads the filtered audit log, and the download is audited", async ({
  page,
}) => {
  const org = unique("E2E Audit export");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await orgTab(page, "Defaults").click();
  await page
    .getByRole("form", { name: "Organization defaults" })
    .getByRole("combobox", { name: "Organization time zone" })
    .selectOption("Europe/London");
  const defaults = page.getByRole("form", { name: "Organization defaults" });
  await defaults.getByRole("button", { name: "Save" }).click();
  await expect(defaults.getByRole("status")).toHaveText("Saved 1 change.");

  await orgTab(page, "Audit log").click();
  const filters = page.getByRole("search", { name: "Filter the audit log" });
  await filters.getByRole("combobox", { name: "Action" }).selectOption("group:settings");
  await expect(page.getByRole("status")).toHaveText("1 entry · matching these filters");

  const downloading = page.waitForEvent("download");
  await filters.getByRole("button", { name: "Export" }).click();
  await page.getByRole("menuitem", { name: "Download CSV" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toMatch(/^lookout-audit-[a-z0-9-]+-\d{8}T\d{6}Z\.csv$/);
  const csv = await readFile(await download.path(), "utf8");
  const [header, ...rows] = csv.trim().split("\n");
  expect(header).toBe(
    "id,at,actorType,actorId,actorDisplayName,actingRole,action,targetType,targetId,appRegistrationId,teamId,entraTenantId,details",
  );
  expect(rows).toHaveLength(1);
  expect(rows[0]).toContain("organization.time_zone_changed");

  // The download shows in the audit log, under its own action group.
  await filters.getByRole("combobox", { name: "Action" }).selectOption("group:audit_log");
  await expect(
    page.getByRole("row", { name: /Exported the audit log as CSV, filtered: 1 entry/ }),
  ).toBeVisible();
});

test("an Organization admin opens a Key Vault connection, a Registered vault and the Mail connection from the audit log", async ({
  page,
}) => {
  const org = unique("E2E Audit links");
  const api = `/api/v1/orgs/${org.slug}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const headers = await csrf(page);
  const added = await page.request.post(`${api}/key-vault-connections`, {
    headers,
    data: {
      displayName: "Vault writer",
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    },
  });
  expect(added.status()).toBe(201);
  const writer = (await added.json()) as { id: string };
  const addedSpare = await page.request.post(`${api}/key-vault-connections`, {
    headers,
    data: {
      displayName: "Spare writer",
      tenantId: randomUUID(),
      clientId: randomUUID(),
      clientSecret: "a-fake-secret",
    },
  });
  expect(addedSpare.status()).toBe(201);
  const spare = (await addedSpare.json()) as { id: string };
  const host = `kv-a-${org.suffix}`.slice(0, 24).replace(/-$/, "");
  const registered = await page.request.post(`${api}/key-vaults`, {
    headers,
    data: {
      name: "Payments production",
      vaultUri: `https://${host}.vault.azure.net/`,
      connection: { kind: "key_vault", id: writer.id },
      sharing: { allTeams: true },
    },
  });
  expect(registered.status()).toBe(201);
  const vault = (await registered.json()) as { id: string; version: number };
  // Moved to Spare writer and back, so one entry names three objects.
  for (const [version, id] of [
    [vault.version, spare.id],
    [vault.version + 1, writer.id],
  ] as const) {
    const moved = await page.request.patch(`${api}/key-vaults/${vault.id}`, {
      headers,
      data: { version, connection: { kind: "key_vault", id } },
    });
    expect(moved.status()).toBe(200);
  }
  const mail = await page.request.put(`${api}/mail-connection`, {
    headers,
    data: {
      tenantId: randomUUID(),
      clientId: randomUUID(),
      senderMailbox: `lookout-${org.suffix}@contoso.example`,
      clientSecret: "fake-mode-ignores-this-value",
    },
  });
  expect(mail.ok()).toBe(true);

  const audit = `/o/${org.slug}/audit`;
  const registeredRow = page.getByRole("row", { name: /Registered the vault Payments production/ });
  // The What column's links: Who links Avery too, for an Organization admin.
  const what = (row: typeof registeredRow) => row.getByRole("cell").last().getByRole("link");

  await test.step("registering a vault links the vault and the connection that reaches it", async () => {
    await page.goto(audit);
    await expect(what(registeredRow)).toHaveCount(2);
    expect(await axeInBothThemes(page)).toEqual([]);
    await registeredRow.getByRole("link", { name: "Vault writer, Key Vault connection" }).click();
    await expect(page).toHaveURL(new RegExp(`/key-vaults/connections/${writer.id}$`));
    await expect(page.getByRole("heading", { level: 1, name: "Vault writer" })).toBeVisible();
  });

  await test.step("the vault's name opens its page", async () => {
    await page.goto(audit);
    await registeredRow
      .getByRole("link", { name: "Payments production, Registered vault" })
      .click();
    await expect(page).toHaveURL(new RegExp(`/key-vaults/${vault.id}$`));
    await expect(
      page.getByRole("heading", { level: 1, name: "Payments production" }),
    ).toBeVisible();
  });

  await test.step("a sentence with three links fits a phone", async () => {
    await page.goto(audit);
    const moved = page.getByRole("row").filter({
      hasText:
        /from the Key Vault connection Spare writer to the Key Vault connection Vault writer/,
    });
    await expect(what(moved)).toHaveText(["Payments production", "Spare writer", "Vault writer"]);
    const table = page.getByRole("table", { name: "Audit log" });
    for (const width of [320, 390]) {
      await page.setViewportSize({ width, height: 720 });
      await expect(what(moved)).toHaveCount(3);
      // Neither the page nor the table scrolls sideways: its cells stack.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(width);
      await expectStacked(page, table, moved, "Audit log");
    }
    expect(await axeInBothThemes(page)).toEqual([]);

    // The table stacks by its own width, not the window's.
    await page.setViewportSize({ width: 1280, height: 720 });
    await expect
      .poll(() => table.locator("thead").evaluate((el) => el.getBoundingClientRect().width))
      .toBeGreaterThan(600);
    await expect(page.getByRole("region", { name: "Audit log" })).toHaveCount(0);
    await table.locator("xpath=..").evaluate((card) => {
      card.style.width = "500px";
    });
    await expectStacked(page, table, moved, "Audit log");
    await table.locator("xpath=..").evaluate((card) => {
      card.style.width = "";
    });
  });

  await test.step("the Mail connection opens the Email page", async () => {
    await page.goto(audit);
    await page
      .getByRole("row", { name: /Set up the Mail connection/ })
      .getByRole("link", { name: "Mail connection", exact: true })
      .click();
    await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email$`));
    await expect(page.getByRole("heading", { level: 1, name: "Email" })).toBeVisible();
  });
});
