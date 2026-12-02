import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  createOrganization,
  createTeam,
  orgTab,
  registerFakeContoso,
  signIn,
  unique,
} from "./helpers";

// Exemptions (#339): a Team owner exempts a client secret, or a whole app
// registration, with a reason, and the app registration reads Exempt
// (D2) wherever it's counted; a release ends its exemptions (D9).

const payroll = "Contoso Payroll API";

/** The app registration's page, open on its Client secrets. */
async function openClientSecrets(page: Page) {
  await orgTab(page, "App registrations").click();
  await page
    .getByRole("row", { name: new RegExp(payroll) })
    .getByRole("link", { name: payroll, exact: true })
    .click();
  await expect(page.getByRole("heading", { name: payroll })).toBeVisible();
  await page.getByRole("tab", { name: /^Client secrets/ }).click();
  return page.getByRole("tabpanel", { name: /^Client secrets/ });
}

const header = (page: Page) => page.getByRole("main").locator("header").first();

test("exempt a client secret, and then a whole app registration, and release it", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const org = unique("E2E Exemptions");
  const team = `Payments ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await createTeam(page, team);
  await registerFakeContoso(page, { tenantId: randomUUID(), displayName: `Contoso ${org.suffix}` });

  // Payroll API has one client secret that works, payroll-prod, and one
  // that's expired. Claimed, it's Partially managed by the first.
  const row = page.getByRole("row", { name: new RegExp(payroll) });
  await row.getByRole("button", { name: `Claim ${payroll}` }).click();
  await page
    .getByRole("dialog", { name: `Claim the app registration ${payroll}` })
    .getByRole("button", { name: "Claim for this Team" })
    .click();
  await expect(row).toContainText("Partially managed");

  // Exempt it from its row, with a reason.
  let secrets = await openClientSecrets(page);
  const prod = secrets.getByRole("row", { name: /payroll-prod/ });
  const actions = prod.getByRole("button", { name: "Actions for the client secret payroll-prod" });
  await actions.click();
  await page.getByRole("menuitem", { name: "Exempt…" }).click();
  const dialog = page.getByRole("dialog", { name: "Exempt the client secret payroll-prod" });
  await dialog.getByLabel("Reason").fill("Pasted into the vendor’s portal by hand.");
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await dialog.getByRole("button", { name: "Exempt" }).click();
  await expect(dialog).toBeHidden();
  await expect(actions).toBeFocused();

  // Nothing bound and everything that works exempt: Exempt (D2).
  await expect(header(page)).toContainText("Exempt");
  await expect(header(page)).not.toContainText("Partially managed");
  await expect(secrets.getByRole("status")).toHaveText(
    "2 client secrets · 1 unmanaged, expired · 1 exempt",
  );
  await expect(prod).toContainText("Exempt");
  await expect(prod).toContainText(
    /By Avery Operator, .*: “Pasted into the vendor’s portal by hand\.”/,
  );
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  // The list, its Management filter, the Overview and the Team count it.
  await orgTab(page, "App registrations").click();
  await expect(row).toContainText("Exempt");
  await expect(row).toContainText("No Rotation bindings · 1 exempt");
  const status = page.getByRole("status");
  await page.getByRole("combobox", { name: "Management" }).selectOption("Exempt");
  await expect(status).toHaveText("1 app registration · matching these filters");
  await expect(row).toBeVisible();
  await orgTab(page, "Overview").click();
  await expect(
    page.getByRole("link", { name: /^Unmanaged client secrets\b/ }),
  ).toHaveAccessibleName(/, 1 is exempt$/);
  await orgTab(page, "Teams").click();
  await page.getByRole("link", { name: team }).click();
  await page
    .getByRole("region", { name: `${team} at a glance` })
    .getByRole("link", { name: "1 exempt client secret" })
    .click();
  await expect(status).toHaveText(/^1 app registration · /);

  // Removing it asks first, and it's Partially managed again.
  secrets = await openClientSecrets(page);
  await secrets.getByRole("button", { name: "Actions for the client secret payroll-prod" }).click();
  await page.getByRole("menuitem", { name: "Remove exemption…" }).click();
  const remove = page.getByRole("dialog", { name: "Remove the exemption payroll-prod" });
  await expect(remove.getByRole("button", { name: "Keep exemption" })).toBeVisible();
  await remove.getByRole("button", { name: "Remove exemption" }).click();
  await expect(header(page)).toContainText("Partially managed · 1 unmanaged");

  // The whole app registration, from the header's ⋯: it covers payroll-prod.
  await header(page)
    .getByRole("button", { name: `More actions for ${payroll}` })
    .click();
  await page.getByRole("menuitem", { name: "Exempt this app registration…" }).click();
  const whole = page.getByRole("dialog", { name: `Exempt the app registration ${payroll}` });
  await whole.getByLabel("Reason").fill("The vendor rotates these under contract.");
  // Turning expiry warnings off says what Lookout then leaves unsaid.
  await whole.getByRole("checkbox", { name: "Keep expiry warnings" }).uncheck();
  await expect(whole.getByRole("status")).toContainText(
    "Lookout will say nothing when its exempt client secrets expire. No Expiry warning or Expired email, and they aren’t counted on the Overview or in a digest. Client secrets with a Rotation binding aren’t affected, and one whose own exemption keeps expiry warnings still gets them.",
  );
  expect(await axeInEachTheme(page, { include: '[role="dialog"]' })).toEqual([]);
  await whole.getByRole("button", { name: "Exempt" }).click();
  await expect(whole).toBeHidden();
  await expect(page.getByText("Exempt from management")).toBeVisible();
  await expect(page.getByRole("main")).toContainText("“The vendor rotates these under contract.”");
  await expect(page.getByRole("main")).toContainText(
    "Lookout doesn’t count its client secrets that have no Rotation binding as unmanaged. Expiry warnings are off.",
  );
  await expect(secrets.getByRole("row", { name: /payroll-prod/ })).toContainText(
    "With its app registration Expiry warnings off",
  );
  expect(await axeInEachTheme(page, { include: "main" })).toEqual([]);

  // Releasing says it ends the exemption, and does (D9).
  await header(page)
    .getByRole("button", { name: `Release ${payroll}` })
    .click();
  const release = page.getByRole("dialog", { name: `Release the app registration ${payroll}` });
  await expect(release).toContainText("It also ends its exemption");
  await release.getByRole("button", { name: "Release" }).click();
  await expect(release).toBeHidden();
  await expect(page.getByText("Exempt from management")).toBeHidden();
  await expect(header(page)).toContainText("Unmanaged");

  // Activity says who exempted what, and why.
  await page.getByRole("tab", { name: "Activity" }).click();
  const activity = page.getByRole("tabpanel", { name: "Activity" });
  await expect(activity).toContainText(
    `Exempted ${payroll} from management, with expiry warnings off: “The vendor rotates these under contract.”`,
  );
  await expect(activity).toContainText(
    `Exempted the client secret payroll-prod of ${payroll} from management: “Pasted into the vendor’s portal by hand.”`,
  );
  await expect(activity).toContainText(
    `Removed the exemption of the client secret payroll-prod of ${payroll}`,
  );
  await expect(activity).toContainText(`Released ${payroll} from ${team}, ending 1 exemption`);
});
