import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  allowUnregisteredVaults,
  builtInSchedule,
  createOrganization,
  createTeam,
  csrf,
  registerFakeContoso,
  signIn,
  unique,
} from "./helpers";

// Holding every Rotation binding to a Locked Lifetime (slice 3 of
// docs/design/proposals/defaults-grandfathering.md): Lock it, review the
// bindings that differ, filter to the Lifetime, update that value alone, and
// see the count reach zero.

const schedules = {
  "long-lived": {
    lifetimeDays: 365,
    headsUpOffsetDays: 60,
    rotationThresholdDays: 45,
    deletionWarningOffsetDays: 20,
    gracePeriodDays: 3,
  },
  ordinary: builtInSchedule,
  // Its Heads-up email and its Rotation come before a 90-day client secret is created.
  "early-rotation": {
    ...builtInSchedule,
    headsUpOffsetDays: 130,
    rotationThresholdDays: 120,
  },
};

type Name = keyof typeof schedules;
type Schedule = typeof builtInSchedule;

/**
 * Signs Avery in to a new Organization whose Team, Payments, has claimed
 * HR Portal, with a Rotation binding of each of the schedules. Returns the
 * Organization, and what each binding's values are now.
 */
async function setUp(page: Page) {
  const org = unique("E2E Update");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await allowUnregisteredVaults(page, org.slug);
  await registerFakeContoso(page, { tenantId: randomUUID(), displayName: "Contoso" });
  const teamId = (await createTeam(page, "Payments")).split("/").at(-1) ?? "";
  const api = `/api/v1/orgs/${org.slug}`;
  const headers = await csrf(page);
  const { appRegistrations } = (await (
    await page.request.get(`${api}/app-registrations?name=Portal`)
  ).json()) as { appRegistrations: { id: string }[] };
  const app = `${api}/app-registrations/${appRegistrations[0]?.id ?? ""}`;
  expect((await page.request.post(`${app}/claim`, { headers, data: { teamId } })).status()).toBe(
    200,
  );
  const ids = new Map<Name, string>();
  for (const [name, schedule] of Object.entries(schedules) as [Name, Schedule][]) {
    const created = await page.request.post(`${app}/bindings`, {
      headers,
      data: {
        startFrom: "new",
        vaultUri: `https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`,
        keyVaultSecretName: name,
        schedule,
      },
    });
    expect(created.status()).toBe(201);
    ids.set(name, ((await created.json()) as { id: string }).id);
  }
  const values = async (name: Name) =>
    (
      (await (await page.request.get(`${app}/bindings/${ids.get(name) ?? ""}`)).json()) as {
        schedule: Schedule;
      }
    ).schedule;
  return { org, values };
}

test("hold every Rotation binding to a Locked Lifetime", async ({ page }) => {
  test.setTimeout(180_000);
  const { org, values } = await setUp(page);
  const main = page.getByRole("main");
  const phone = { width: 390, height: 844 };
  const desktop = page.viewportSize() ?? { width: 1280, height: 720 };
  const status = main.getByRole("status").filter({ hasText: / · / });
  const bar = page.getByRole("toolbar", { name: "Actions for the selected Rotation bindings" });
  const noAxeViolations = async (include: string) => {
    for (const size of [desktop, phone]) {
      await page.setViewportSize(size);
      expect(await axeInEachTheme(page, { include }), `at ${String(size.width)}px`).toEqual([]);
      // Nothing makes the page wider than the window.
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(
        size.width,
      );
    }
    await page.setViewportSize(desktop);
  };

  await test.step("Lock the Lifetime at 90 days, which changes no binding", async () => {
    await page.goto(`/o/${org.slug}/defaults`);
    const form = page.getByRole("form", { name: "Organization defaults" });
    await expect(form).toContainText(
      "2 of 3 Rotation bindings differ from the current defaults. Review them",
    );
    await form.getByRole("textbox", { name: "Lifetime", exact: true }).fill("90");
    await form.getByRole("checkbox", { name: "Lock the Lifetime" }).check();
    await form.getByRole("button", { name: "Save", exact: true }).click();
    await expect(form).toContainText(
      "3 of 3 Rotation bindings differ from the current defaults. Review them",
    );
    expect(await values("ordinary")).toEqual(schedules.ordinary);
  });

  await test.step("filter those that differ to the Lifetime", async () => {
    await main.getByRole("link", { name: "Review them" }).click();
    await expect(
      page.getByRole("heading", {
        name: "Rotation bindings that differ from the current defaults",
      }),
    ).toBeVisible();
    await expect(status).toHaveText("3 Rotation bindings · any value differs");
    await expect(main.getByRole("row").filter({ hasText: "long-lived" })).toContainText(
      "Rotation 45 days · new bindings use 30",
    );
    await noAxeViolations("main");
    await page.getByRole("combobox", { name: "Differs in" }).selectOption("Lifetime");
    await expect(status).toHaveText("3 Rotation bindings · Lifetime differs");
    await expect(main.getByText("Locked by the Organization")).toHaveCount(3);
  });

  await test.step("update the Lifetime alone, of all of them", async () => {
    await main.getByRole("checkbox", { name: "Select all 3 shown" }).check();
    await bar.getByRole("button", { name: "Update to current defaults…" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Update 3 Rotation bindings to current defaults",
    });
    await expect(dialog.getByRole("checkbox", { name: "Lifetime" })).toBeChecked();
    await expect(dialog.getByRole("checkbox", { checked: true })).toHaveCount(1);
    await noAxeViolations("[role=dialog]");
    await dialog
      .getByRole("textbox", { name: "Type update 3 rotation bindings to confirm" })
      .fill("update 3 rotation bindings");
    await dialog.getByRole("button", { name: "Update 3 Rotation bindings" }).click();
    await expect(
      main.getByText("Updated 2 Rotation bindings to current defaults.").first(),
    ).toBeVisible({ timeout: 30_000 });
    await expect(main).toContainText("1 was left as it is, and its result says why.");
    // Only the Lifetime changed, and the one it wouldn't fit kept its own.
    expect(await values("long-lived")).toEqual({ ...schedules["long-lived"], lifetimeDays: 90 });
    expect(await values("ordinary")).toEqual({ ...schedules.ordinary, lifetimeDays: 90 });
    expect(await values("early-rotation")).toEqual(schedules["early-rotation"]);
    await expect(status).toHaveText("1 Rotation binding · Lifetime differs");
  });

  await test.step("the result says why one was left", async () => {
    await main.getByRole("link", { name: "See each result" }).click();
    const left = main.getByRole("row").filter({ hasText: "early-rotation" });
    await expect(left).toContainText("Skipped");
    await expect(left).toContainText(
      "Left as it is. The rotation must come after the client secret is created",
    );
    await expect(main.getByRole("row").filter({ hasText: "long-lived" })).toContainText(
      "Updated Lifetime from 365 to 90 days.",
    );
    await noAxeViolations("main");
    await main.getByRole("link", { name: "early-rotation" }).click();
    await expect(page.getByRole("heading", { name: "early-rotation" })).toBeVisible();
    await page.goBack();
    await page.goBack();
  });

  await test.step("on a phone, update the last with the values that fit, and see zero", async () => {
    await page.setViewportSize(phone);
    await expect(status).toHaveText("1 Rotation binding · Lifetime differs");
    await main.getByRole("checkbox", { name: "Select all 1 shown" }).check();
    await expect(
      main.getByRole("checkbox", { name: /^Select e2e-.* \/ early-rotation$/ }),
    ).toBeChecked();
    await expect(bar).toContainText("1 selected");
    await bar.getByRole("button", { name: "Update to current defaults…" }).click();
    const dialog = page.getByRole("dialog", {
      name: "Update 1 Rotation binding to current defaults",
    });
    await dialog.getByRole("checkbox", { name: "Heads-up email" }).check();
    await dialog.getByRole("checkbox", { name: "Rotation" }).check();
    // One needs no phrase.
    await expect(dialog.getByRole("textbox")).toHaveCount(0);
    await dialog.getByRole("button", { name: "Update 1 Rotation binding" }).click();
    await expect(
      main.getByText("No Rotation binding’s Lifetime differs from the current defaults"),
    ).toBeVisible({ timeout: 30_000 });
    await expect(status).toHaveText("0 Rotation bindings · Lifetime differs");
    await noAxeViolations("main");
    expect(await values("early-rotation")).toEqual({ ...builtInSchedule, lifetimeDays: 90 });
  });
});
