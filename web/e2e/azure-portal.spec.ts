import { randomUUID } from "node:crypto";

import { expect, test } from "@playwright/test";

import { axeInEachTheme } from "./axe";
import { createOrganization, registerFakeContoso, signIn, unique } from "./helpers";

// An app registration's page links to it in the Azure portal, in its Entra
// tenant, from the end of the header's line. The portal itself is never
// reached: a stub stands in for it, so the test sees what Lookout sends.

test("an app registration's page opens it in the Azure portal, in a new tab", async ({
  page,
  context,
}) => {
  const org = unique("E2E Azure portal");
  const tenantId = randomUUID();
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);
  await registerFakeContoso(page, { tenantId, displayName: `Contoso ${org.suffix}` });
  await page.getByRole("link", { name: "Contoso Payroll API", exact: true }).click();
  const header = page.getByRole("main").locator("header").first();
  await expect(header.getByRole("heading", { name: "Contoso Payroll API" })).toBeVisible();

  await page.getByRole("tab", { name: "Details" }).click();
  const detail = (term: string) =>
    page
      .getByRole("main")
      .locator("dt", { hasText: term })
      .locator("xpath=following-sibling::dd[1]")
      .innerText();
  const appId = await detail("Application (client) ID");
  const objectId = await detail("Object ID");
  for (const id of [appId, objectId]) expect(id).toMatch(/^[0-9a-f-]{36}$/);
  expect(objectId).not.toBe(appId);

  const link = header.getByRole("link", { name: "Open in the Azure portal (opens in a new tab)" });
  const url = `https://portal.azure.com/#@${tenantId}/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/${appId}/objectId/${objectId}/isMSAApp~/false`;
  await expect(link).toHaveAttribute("href", url);
  await expect(link).toHaveAttribute("target", "_blank");
  await expect(link).toHaveAttribute("rel", "noopener noreferrer");
  await expect(link).toHaveCSS("text-decoration-line", "underline");
  await expect(link).toHaveCSS("white-space", "nowrap");
  await expect(link.locator("xpath=../..")).toHaveText(
    new RegExp(
      `^Contoso ${org.suffix}(?: · [^·]+)? · Unclaimed · Open in the Azure portal \\(opens in a new tab\\)$`,
    ),
  );

  expect(await axeInEachTheme(page, { include: "main header" })).toEqual([]);

  // Reached with the keyboard, it opens a tab that can't reach back to
  // Lookout, and is told nothing of the page it came from.
  const referers: (string | undefined)[] = [];
  await context.route("https://portal.azure.com/**", async (route) => {
    referers.push((await route.request().headerValue("referer")) ?? undefined);
    await route.fulfill({ contentType: "text/html", body: "<title>Azure portal</title>" });
  });
  await link.focus();
  await expect(link).toBeFocused();
  const [portal] = await Promise.all([context.waitForEvent("page"), page.keyboard.press("Enter")]);
  await portal.waitForLoadState();
  // The fragment never reaches the server, so it's checked on the tab.
  expect(portal.url()).toBe(url);
  expect(await portal.evaluate(() => [window.opener === null, document.referrer])).toEqual([
    true,
    "",
  ]);
  expect(referers).toEqual([undefined]);
  await portal.close();

  // On a phone the line wraps, and the link keeps to a line of its own,
  // starting it with its dot rather than leaving the dot at the end of the
  // line before.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(link).toBeVisible();
  const withDot = link.locator("xpath=..");
  await expect(withDot).toHaveText(/^· Open in the Azure portal/);
  await expect(withDot).toHaveCSS("white-space", "nowrap");
  const box = await withDot.boundingBox();
  const lineHeight = await link.evaluate((el) => parseFloat(getComputedStyle(el).lineHeight));
  expect(box?.height).toBeLessThanOrEqual(lineHeight + 1);
  const team = await header.getByText("Unclaimed", { exact: false }).boundingBox();
  // It's on the line after Unclaimed's.
  expect(box?.y).toBeGreaterThan((team?.y ?? 0) + lineHeight / 2);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(
    true,
  );
});
