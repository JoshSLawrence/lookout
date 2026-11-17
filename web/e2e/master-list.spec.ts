import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { createOrganization, orgTab, signIn, unique } from "./helpers";

// The fake Graph's Contoso connection. In fake mode any tenant ID works with
// it, as a copy of the fake Contoso tenant, so each run registers an Entra
// tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

/**
 * Registers a copy of fake Contoso in the Organization open in page, and
 * waits on the master list until the worker has synced its six app
 * registrations.
 */
async function registerFakeContoso(page: Page, org: { slug: string }) {
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const form = page.getByRole("form", { name: "Register an Entra tenant" });
  await form.getByLabel("Tenant ID").fill(randomUUID());
  await form.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await form.getByLabel("Client ID").fill(fakeContoso.clientId);
  await form.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await form.getByRole("button", { name: "Register" }).click();

  // The worker syncs it within seconds.
  await orgTab(page, "App registrations").click();
  await expect(async () => {
    await page.reload();
    await expect(page.getByRole("status")).toHaveText("6 app registrations.", {
      timeout: 2_000,
    });
  }).toPass({ timeout: 45_000 });
}

test("filter the master list, open an app registration, edit its Note and refresh it", async ({
  page,
}) => {
  const org = unique("E2E Master");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await registerFakeContoso(page, org);
  const status = page.getByRole("status");

  // Filter: only the payroll API has an expired client secret.
  await page.getByRole("button", { name: "More filters" }).click();
  await page.getByRole("combobox", { name: "Expired client secrets" }).selectOption("yes");
  await expect(status).toHaveText("1 app registration matches these filters.");
  await expect(page).toHaveURL(/hasExpiredClientSecrets=true/);
  const row = page.getByRole("row", { name: /Contoso Payroll API/ });
  await expect(row).toContainText("Unclaimed");
  await row.getByRole("button", { name: "Show the client secrets of Contoso Payroll API" }).click();
  await expect(page.getByRole("cell", { name: "payroll-old", exact: true })).toBeVisible();

  // The filter survives a reload, so it can be shared.
  await page.reload();
  await expect(status).toHaveText("1 app registration matches these filters.");

  // Open it and write its Note.
  await row.getByRole("link", { name: "Contoso Payroll API" }).click();
  await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
  await page.getByRole("button", { name: "Edit the Note on Contoso Payroll API" }).click();
  const editor = page.getByRole("form", { name: "Edit the Note on Contoso Payroll API" });
  await editor.getByRole("textbox").fill("Ask **the payroll team** first. <b>not bold</b>");
  await editor.getByRole("button", { name: "Save Note" }).click();
  const note = page.getByRole("region", { name: "Note on Contoso Payroll API" });
  await expect(note.locator("strong")).toHaveText("the payroll team");
  await expect(note.locator("b")).toHaveCount(0);
  await expect(note).toContainText("by Avery Operator");

  // Refresh it from Entra, once.
  await page.getByRole("button", { name: "Refresh from Entra" }).click();
  await expect(page.getByText("Refreshed from Entra.")).toBeVisible();
  await expect(page.getByText("Last refreshed")).toBeVisible();
  await page.getByRole("button", { name: "Refresh from Entra" }).click();
  await expect(page.getByText(/at most once every 10 seconds/)).toBeVisible();

  // The edit is audited.
  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", { name: /Edited the Note on Contoso Payroll API/ }),
  ).toBeVisible();
});

test.describe("at 1280px", () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  test("every master list row stays one line, claimed or not", async ({ page }) => {
    const org = unique("E2E Rows");
    const team = `Payments ${org.suffix.slice(-6)}`;
    await signIn(page, /Avery Operator/);
    await createOrganization(page, org);
    await orgTab(page, "Teams").click();
    await page.getByRole("textbox", { name: "Team name" }).fill(team);
    await page.getByRole("button", { name: "Create Team" }).click();
    await expect(page.getByRole("heading", { name: team })).toBeVisible();
    await registerFakeContoso(page, org);

    // Avery, an Organization admin, claims one, so the list has both kinds.
    const claimed = page.getByRole("row", { name: /Contoso Payroll API/ });
    await claimed.getByRole("button", { name: "Claim Contoso Payroll API" }).click();
    await page
      .getByRole("dialog", { name: "Claim Contoso Payroll API" })
      .getByRole("button", { name: "Claim for this Team" })
      .click();
    await expect(
      claimed.getByRole("button", { name: "Release Contoso Payroll API" }),
    ).toBeVisible();
    const unclaimed = page.getByRole("row", { name: /Contoso HR Portal/ });
    await expect(unclaimed.getByRole("button", { name: "Claim Contoso HR Portal" })).toBeVisible();
    await expect(
      unclaimed.getByRole("button", { name: "Request Contoso HR Portal" }),
    ).toBeVisible();

    const rows = page.getByRole("table").locator("tbody > tr");
    await expect(rows).toHaveCount(6);
    const heights = await rows.evaluateAll((trs) =>
      trs.map((tr) => tr.getBoundingClientRect().height),
    );
    const heightOf = async (row: typeof claimed) => {
      const box = await row.boundingBox();
      if (!box) throw new Error("the row isn't rendered");
      return box.height;
    };
    // One line of content, with 28px buttons or 22px pills: two lines of
    // text would be 60px or more.
    for (const h of heights) expect(h).toBeLessThanOrEqual(52);
    expect(Math.abs((await heightOf(claimed)) - (await heightOf(unclaimed)))).toBeLessThanOrEqual(
      8,
    );
    expect(Math.max(...heights) - Math.min(...heights)).toBeLessThanOrEqual(8);

    // Beside the sidebar, every column fits: nothing scrolls sideways, and
    // every name shows in full, give or take a subpixel.
    await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
    const table = page.getByRole("table");
    const fit = await table.evaluate((t) => {
      const wrap = t.parentElement as HTMLElement;
      return { scrollWidth: wrap.scrollWidth, clientWidth: wrap.clientWidth };
    });
    expect(fit.scrollWidth).toBeLessThanOrEqual(fit.clientWidth);
    const names = table.locator("tbody > tr > td:nth-child(2) a");
    await expect(names).toHaveCount(6);
    const clipped = await names.evaluateAll((links) =>
      links.filter((a) => a.scrollWidth > a.clientWidth + 1).map((a) => a.textContent),
    );
    expect(clipped).toEqual([]);
    // A pill beside a name shows whole, or wraps out of sight: never cut.
    const cutPills = await names.evaluateAll((links) =>
      links.flatMap((a) => {
        const pills = a.nextElementSibling as HTMLElement;
        const box = pills.getBoundingClientRect();
        return [...pills.children]
          .map((p) => p.getBoundingClientRect())
          .filter((p) => p.width > 0 && p.top < box.bottom && p.right > box.right + 1)
          .map(() => a.textContent);
      }),
    );
    expect(cutPills).toEqual([]);
  });
});
