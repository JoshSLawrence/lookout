import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import {
  allowUnregisteredVaults,
  createOrganization,
  fakeContoso,
  orgTab,
  signIn,
  unique,
} from "./helpers";

/** The axe violations inside selector, in the light and dark themes. */
function axeViolations(page: Page, selector: string) {
  return axeInEachTheme(page, { include: selector });
}

test("an Organization admin chooses the Allowed domains, and removing one blocks the extra addresses in it everywhere", async ({
  page,
}) => {
  test.setTimeout(150_000);
  const org = unique("E2E Allowed domains");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  const digestAddress = `ops-${org.suffix}@fabrikam.example`;
  const teamAddress = `team-${org.suffix}@fabrikam.example`;
  const vendor = `vendor-${org.suffix}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // A Mail connection, whose sender's domain is the first allowed one.
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();

  // A Team that claims HR Portal.
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();
  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();
  const teamUrl = new URL(page.url()).pathname;
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  const appUrl = new URL(page.url()).pathname;
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(page.getByRole("link", { name: team, exact: true })).toBeVisible();

  const settingsPath = `/o/${org.slug}/email/extra-addresses`;
  const domains = page.getByRole("region", { name: "Allowed domains" });
  const allowed = domains.getByRole("list", { name: /^Allowed domains( not saved)?$/ });
  const settings = page.getByRole("form", { name: "Extra addresses" });
  /** Presses the page's Save, and waits for its status line to say it saved n changes. */
  const save = async (n: number) => {
    await settings
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    await expect(settings.locator(':scope > p[role="status"]')).toHaveText(
      `Saved ${String(n)} change${n === 1 ? "" : "s"}.`,
    );
  };

  await test.step("they start as the sender's domain; Avery allows fabrikam.example too", async () => {
    await page.goto(settingsPath);
    await expect(allowed.getByRole("listitem")).toHaveText(["contoso.example · sender"]);
    const field = domains.getByRole("textbox", { name: "Add a domain" });
    await field.fill("*.fabrikam.example");
    await domains.getByRole("button", { name: "Add" }).click();
    await expect(field).toHaveAccessibleDescription(/no wildcards/);
    await field.fill("Fabrikam.Example");
    await domains.getByRole("button", { name: "Add" }).click();
    await save(1);
    await expect(allowed.getByRole("listitem")).toHaveText([
      "contoso.example · sender",
      "fabrikam.example",
    ]);
    // A domain in another script only in its ASCII form.
    await field.fill("bücher.example");
    await domains.getByRole("button", { name: "Add" }).click();
    await expect(field).toHaveAccessibleDescription(/Use the domain’s ASCII form/);

    // A domain too long for a phone's line wraps, its end in view.
    const long = "payments-and-payroll-notifications.eu-west-1.long-subsidiary.fabrikam.example";
    await field.fill(long);
    // Enter adds it, and doesn't save the page.
    await field.press("Enter");
    await expect(allowed.getByRole("listitem").filter({ hasText: long })).toBeVisible();
    await expect(settings.getByRole("region", { name: "Unsaved changes" })).toContainText(
      "1 unsaved change",
    );
    await page.setViewportSize({ width: 390, height: 844 });
    const chip = allowed.getByRole("listitem").filter({ hasText: long });
    const box = await chip.boundingBox();
    expect(box && box.x + box.width).toBeLessThanOrEqual(390);
    expect(await chip.evaluate((li) => li.scrollWidth <= li.clientWidth)).toBe(true);
    await page.setViewportSize({ width: 1280, height: 720 });
    // Removed again, it's no change: the bar goes.
    await domains.getByRole("button", { name: `Remove ${long}` }).click();
    await expect(settings.getByRole("region", { name: "Unsaved changes" })).toHaveCount(0);

    const contact = page
      .getByRole("region", { name: "Notification contact" })
      .getByRole("textbox", { name: "Address for readers of extra addresses" });
    await contact.fill(`lookout-admins-${org.suffix}@contoso.example`);

    await domains.getByRole("switch", { name: "Any domain" }).click();
    await expect(domains.getByText(/Team owners can send .*’s email/)).toBeVisible();
    expect(await axeViolations(page, "main")).toEqual([]);
    await domains.getByRole("switch", { name: "Any domain not saved" }).click();
    await expect(domains.getByRole("switch", { name: "Any domain" })).not.toBeChecked();
    await save(1);

    await page.reload();
    await expect(allowed.getByRole("listitem")).toHaveCount(2);
    await expect(contact).toHaveValue(`lookout-admins-${org.suffix}@contoso.example`);
  });

  await test.step("an extra address in fabrikam.example on the Organization digest, a Team and a Rotation binding", async () => {
    const digest = page.getByRole("region", { name: "Organization digest" });
    await digest.getByRole("button", { name: "Add an address" }).click();
    let dialog = page.getByRole("dialog", { name: "Add an address to the Organization digest" });
    await dialog.getByRole("textbox", { name: "Email address" }).fill(digestAddress);
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${digestAddress}.`)).toBeVisible();

    await page.goto(`${teamUrl}?tab=notifications`);
    const teamCard = page.getByRole("region", { name: "Who gets this Team’s email" });
    await teamCard.getByRole("button", { name: "Add an address" }).click();
    dialog = page.getByRole("dialog", { name: `Add an address to the ${team} Team’s email` });
    await expect(
      dialog.getByRole("textbox", { name: "Email address" }),
    ).toHaveAccessibleDescription(
      "Must be at contoso.example or fabrikam.example. Organization admins choose the allowed domains.",
    );
    await dialog.getByRole("textbox", { name: "Email address" }).fill(teamAddress);
    await dialog.getByRole("button", { name: "Add address" }).click();
    await expect(page.getByText(`Added ${teamAddress}.`)).toBeVisible();

    await allowUnregisteredVaults(page, org.slug);
    await page.goto(appUrl);
    await page.getByRole("button", { name: "Create a Rotation binding" }).click();
    const form = page.getByRole("form", { name: "Create a Rotation binding" });
    await form.getByLabel("Vault URI").fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
    await form.getByLabel(/This vault already holds its value/).check();
    const field = form.getByRole("textbox", { name: "Extra addresses" });
    await field.fill(`${vendor}@tailspin.example`);
    await form.getByRole("button", { name: "Create" }).click();
    await expect(field).toHaveAccessibleDescription(/tailspin\.example isn't an allowed domain/);
    await field.fill(`${vendor}@fabrikam.example`);
    await form.getByRole("button", { name: "Create" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    // Its row has the rest of it on its own page.
    await page
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("link", { name: "contoso-hr-portal-client-secret" })
      .click();
    const extra = page.getByRole("list", {
      // Its vault first: its host, as it's unregistered (#398).
      name: `Extra addresses of e2e-${org.suffix.slice(-8)}.vault.azure.net / contoso-hr-portal-client-secret`,
    });
    await expect(
      extra.getByRole("listitem", { name: `${vendor}@fabrikam.example` }),
    ).not.toContainText("Blocked");
  });

  await test.step("removing fabrikam.example warns how many it blocks, and blocks them", async () => {
    await page.goto(settingsPath);
    await domains.getByRole("button", { name: "Remove fabrikam.example" }).click();
    // Nothing is asked, or blocked, until Save.
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await settings
      .getByRole("region", { name: "Unsaved changes" })
      .getByRole("button", { name: "Save" })
      .click();
    const confirm = page.getByRole("dialog", { name: "Remove fabrikam.example?" });
    await expect(confirm).toContainText("This blocks 3 extra addresses");
    expect(await axeViolations(page, '[role="dialog"]')).toEqual([]);
    await confirm.getByRole("button", { name: "Block 3 extra addresses" }).click();
    await expect(settings.locator(':scope > p[role="status"]')).toHaveText(
      "Saved 1 change. 3 extra addresses now get nothing until their domains are allowed again.",
    );
    await expect(allowed.getByRole("listitem")).toHaveText(["contoso.example · sender"]);

    const row = page.getByRole("row").filter({ hasText: digestAddress });
    await expect(row).toContainText("Blocked: domain not allowed");
    await expect(
      row.getByRole("combobox", { name: `Version for ${digestAddress}` }),
    ).toBeDisabled();
    expect(await axeViolations(page, "main")).toEqual([]);

    await page.goto(`${teamUrl}?tab=notifications`);
    const teamRow = page.getByRole("listitem", { name: teamAddress });
    await expect(teamRow).toContainText("Blocked: domain not allowed");
    for (const s of await teamRow.getByRole("switch").all()) await expect(s).toBeDisabled();
    expect(await axeViolations(page, "main")).toEqual([]);

    await page.goto(appUrl);
    await page
      .getByRole("table", { name: "Rotation bindings of Contoso HR Portal" })
      .getByRole("link", { name: "contoso-hr-portal-client-secret" })
      .click();
    const extra = page.getByRole("list", {
      // Its vault first: its host, as it's unregistered (#398).
      name: `Extra addresses of e2e-${org.suffix.slice(-8)}.vault.azure.net / contoso-hr-portal-client-secret`,
    });
    await expect(extra.getByRole("listitem", { name: `${vendor}@fabrikam.example` })).toContainText(
      "Blocked: domain not allowed",
    );
    expect(await axeViolations(page, "main")).toEqual([]);
  });
});
