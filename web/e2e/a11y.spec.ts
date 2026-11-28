import { randomUUID } from "node:crypto";

import { expect, test, type Page } from "@playwright/test";

import { palettes } from "../src/palettes";
import { seriousAxeViolations } from "./axe";
import {
  actAsNewClient,
  createOrganization,
  createTeam,
  registerFakeContoso,
  signIn,
  unique,
} from "./helpers";

// The key pages, in both themes, have no serious or critical WCAG 2.1 AA
// violations; a keyboard reaches and works the master list's Claim dialog;
// and transitions stop when the browser asks for reduced motion.

/**
 * Signs in as Avery, and creates an Organization with a Team and a synced
 * copy of fake Contoso. Returns the paths of its key pages.
 */
async function setUpOrganization(page: Page, prefix: string) {
  const org = unique(prefix);
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  const team = await createTeam(page, `Payments ${org.suffix.slice(-6)}`);
  await registerFakeContoso(page, { tenantId: randomUUID(), displayName: `Contoso ${org.suffix}` });
  await page.getByRole("link", { name: "Contoso Payroll API" }).click();
  await expect(page.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();
  const base = `/o/${org.slug}`;
  return {
    masterList: `${base}/app-registrations`,
    appRegistration: new URL(page.url()).pathname,
    team,
    defaults: `${base}/defaults`,
    entraTenants: `${base}/entra-tenants`,
    keyVaults: `${base}/key-vaults`,
    notifications: `${base}/notifications`,
  };
}

/** Opens path and waits until its title shows and its data has loaded. */
async function open(page: Page, path: string) {
  await page.goto(path);
  await expect(page.getByRole("main").getByRole("heading", { level: 1 })).toBeVisible();
  await page.waitForLoadState("networkidle");
}

for (const colorScheme of ["light", "dark"] as const) {
  test(`the key pages have no serious accessibility violations in the ${colorScheme} theme`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    await page.emulateMedia({ colorScheme });

    await test.step("sign-in page", async () => {
      await actAsNewClient(page);
      await page.goto("/sign-in?signedOut=true");
      await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
      expect(await seriousAxeViolations(page)).toEqual([]);
    });

    const paths = await setUpOrganization(page, `E2E A11y ${colorScheme}`);
    for (const [name, path] of [
      ["master list", paths.masterList],
      ["app registration", paths.appRegistration],
      ["app registration: Client secrets", `${paths.appRegistration}?tab=client-secrets`],
      ["app registration: Certificates", `${paths.appRegistration}?tab=certificates`],
      ["app registration: Details", `${paths.appRegistration}?tab=details`],
      ["app registration: Activity", `${paths.appRegistration}?tab=activity`],
      ["Team", paths.team],
      ["Defaults", paths.defaults],
      ["Entra tenants", paths.entraTenants],
      ["Key Vaults", paths.keyVaults],
      ["Notifications", paths.notifications],
    ] as const) {
      await test.step(name, async () => {
        await open(page, path);
        expect(await seriousAxeViolations(page)).toEqual([]);
      });
    }
  });
}

// A colour scheme changes only colours, which the component gallery checks
// in every scheme; the pages that show the schemes, the sign-in page and
// the Account page with its picker, are checked here in each.
for (const palette of palettes) {
  for (const colorScheme of ["light", "dark"] as const) {
    test(`the sign-in and Account pages have no serious accessibility violations in ${palette.name}, in the ${colorScheme} theme`, async ({
      page,
    }) => {
      await page.emulateMedia({ colorScheme });
      await page.addInitScript((id) => {
        localStorage.setItem("lookout-palette", id);
      }, palette.id);

      await actAsNewClient(page);
      await page.goto("/sign-in?signedOut=true");
      await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
      expect(await seriousAxeViolations(page)).toEqual([]);

      await signIn(page, /Avery Operator/);
      await open(page, "/account");
      await expect(page.getByRole("radio", { name: new RegExp(`^${palette.name}`) })).toBeChecked();
      expect(await seriousAxeViolations(page)).toEqual([]);
    });
  }
}

test("a keyboard reaches a row's Claim button, opens its dialog and returns to the button", async ({
  page,
}) => {
  test.setTimeout(90_000);
  const paths = await setUpOrganization(page, "E2E Keyboard");
  await open(page, paths.masterList);
  const claim = page
    .getByRole("row", { name: /Contoso Payroll API/ })
    .getByRole("button", { name: "Claim Contoso Payroll API" });

  // Tab from the top of the page, through the sidebar and the filters, to
  // the row's button.
  await page.locator("body").focus();
  for (let tabs = 0; tabs < 100; tabs++) {
    await page.keyboard.press("Tab");
    if (await claim.evaluate((button) => button === document.activeElement)) break;
  }
  await expect(claim).toBeFocused();

  await page.keyboard.press("Enter");
  const dialog = page.getByRole("dialog", {
    name: "Claim the app registration Contoso Payroll API",
  });
  await expect(dialog).toBeVisible();
  expect(await dialog.evaluate((d) => d.contains(document.activeElement))).toBe(true);

  // The Team search lists the Teams before anything is typed (#108). A
  // combobox with its list open takes the first Escape, to close the list;
  // the next closes the dialog.
  const teams = dialog.getByRole("combobox", { name: "Team" });
  await expect(teams).toBeFocused();
  await expect(teams).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.press("Escape");
  await expect(teams).toHaveAttribute("aria-expanded", "false");
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
  await expect(claim).toBeFocused();
});

test.describe("when the browser asks for reduced motion", () => {
  test.use({ reducedMotion: "reduce" });

  test("a button's transitions take 0.01ms", async ({ page }) => {
    await signIn(page, /Avery Operator/);
    await page.goto("/platform");
    const button = page.getByRole("button", { name: "Create Organization" });
    await expect(button).toBeVisible();
    /** The button's computed transition-duration, in milliseconds. */
    const durationMs = () =>
      button.evaluate((b) => parseFloat(getComputedStyle(b).transitionDuration) * 1000);

    expect(await durationMs()).toBeCloseTo(0.01, 6);

    // Without the preference, the button keeps its usual transition.
    await page.emulateMedia({ reducedMotion: "no-preference" });
    expect(await durationMs()).toBeCloseTo(120, 6);
  });
});
