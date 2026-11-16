import { expect, test, type Page } from "@playwright/test";

// These run against the Compose stack in fake mode, whose database outlives
// each run, so every test creates Organizations with names of its own.

function unique(prefix: string) {
  const suffix = `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`;
  return {
    name: `${prefix} ${suffix}`,
    slug: `${prefix.toLowerCase().replace(/ /g, "-")}-${suffix}`,
  };
}

async function signIn(page: Page, who: RegExp) {
  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await page.getByRole("link", { name: who }).click();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
}

/** Creates an Organization in the operator console, and opens it. */
async function createOrganization(page: Page, org: { name: string; slug: string }) {
  await page.goto("/platform");
  await page.getByRole("textbox", { name: "Name" }).fill(org.name);
  await expect(page.getByRole("textbox", { name: "Slug" })).toHaveValue(org.slug);
  await page.getByRole("button", { name: "Create Organization" }).click();
  const row = page.getByRole("row", { name: new RegExp(org.name) });
  await expect(row).toContainText(org.slug);
  await row.getByRole("link", { name: `Open ${org.name}` }).click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(page.getByRole("heading", { name: org.name })).toBeVisible();
}

function orgTab(page: Page, name: string) {
  return page.getByRole("navigation", { name: "Organization" }).getByRole("link", { name });
}

test("a Platform operator creates an Organization and becomes its admin", async ({ page }) => {
  const org = unique("E2E Create");
  await signIn(page, /Avery Operator/);
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Operator console" })
    .click();
  await expect(page.getByRole("heading", { name: "Operator console" })).toBeVisible();
  await createOrganization(page, org);
  await expect(page.getByText("Organization admin", { exact: true })).toBeVisible();

  await orgTab(page, "Audit log").click();
  await expect(page.getByRole("row", { name: /Created the Organization/ })).toContainText(
    "Avery Operator",
  );
});

test("an invitee signs in, accepts the Invitation and sees the Organization", async ({
  page,
  browser,
}) => {
  const org = unique("E2E Invite");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Invitations").click();
  await page.getByRole("textbox", { name: "Email address" }).fill("dana@fabrikam.example");
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Pending");

  // Dana is from another Entra tenant; the Invitation is what lets her in.
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await dana
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Account" })
    .click();
  await dana.getByRole("button", { name: `Accept the Invitation to ${org.name}` }).click();
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}$`));
  await expect(dana.getByRole("heading", { name: org.name })).toBeVisible();
  await expect(dana.getByText("Member", { exact: true })).toBeVisible();
  await danaContext.close();

  await orgTab(page, "Members").click();
  await expect(page.getByRole("row", { name: /Dana Invitee/ })).toContainText("Member");
  await orgTab(page, "Invitations").click();
  await expect(page.getByRole("row", { name: /dana@fabrikam\.example/ })).toContainText("Accepted");
});

test("the Organization switcher moves between Organizations", async ({ page }) => {
  const first = unique("E2E Switch A");
  const second = unique("E2E Switch B");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, first);
  await createOrganization(page, second);

  const switcher = page.getByRole("combobox", { name: "Organization" });
  await expect(switcher).toHaveValue(second.slug);
  await switcher.selectOption({ label: first.name });
  await expect(page).toHaveURL(new RegExp(`/o/${first.slug}$`));
  await expect(page.getByRole("heading", { name: first.name })).toBeVisible();

  await orgTab(page, "Members").click();
  await switcher.selectOption({ label: second.name });
  await expect(page).toHaveURL(new RegExp(`/o/${second.slug}$`));
  await expect(page.getByRole("heading", { name: second.name })).toBeVisible();
});

test("an Organization admin changes and locks the Organization defaults", async ({ page }) => {
  const org = unique("E2E Defaults");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await orgTab(page, "Defaults").click();

  const threshold = page.getByRole("textbox", { name: "Rotation threshold (days)" });
  const headsUp = page.getByRole("textbox", { name: "Heads-up offset (days)" });
  const save = page.getByRole("button", { name: "Save defaults" });
  await expect(threshold).toHaveValue("30");

  // The page checks the rules as you type.
  await threshold.fill("40");
  await expect(headsUp).toHaveAccessibleDescription(
    /must be more than the rotation threshold \(40 days\)/,
  );
  await expect(save).toBeDisabled();

  await headsUp.fill("45");
  await page.getByRole("checkbox", { name: "Lock the rotation threshold" }).check();
  await save.click();
  await expect(page.getByRole("status")).toHaveText("Saved.");

  await page.reload();
  await expect(threshold).toHaveValue("40");
  await expect(page.getByRole("checkbox", { name: "Lock the rotation threshold" })).toBeChecked();

  await orgTab(page, "Audit log").click();
  await expect(
    page.getByRole("row", {
      name: /Changed the Organization defaults: rotation threshold, heads-up offset/,
    }),
  ).toContainText("Avery Operator");
});
