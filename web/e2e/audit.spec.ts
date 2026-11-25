import { readFile } from "node:fs/promises";

import { expect, test } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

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
  await page.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");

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
  await filters.getByRole("combobox", { name: "Actor" }).selectOption("system");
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
  await page.getByRole("button", { name: "Save defaults" }).click();
  await expect(page.getByRole("status")).toHaveText("Saved.");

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
