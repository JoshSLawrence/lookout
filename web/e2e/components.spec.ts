import { expect, test, type Page } from "@playwright/test";

import { axeViolations } from "./axe";
import { requireScreenshotBrowser } from "./helpers";

// The component gallery, /dev/components, on the Vite dev server (see the
// components project in playwright.config.ts): every UI component in every
// variant, in both themes.

async function openGallery(page: Page) {
  await page.goto("/dev/components");
  await expect(page.getByRole("heading", { name: "Component gallery" })).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

for (const theme of ["light", "dark"] as const) {
  test.describe(`in the ${theme} theme`, () => {
    test.use({ colorScheme: theme });

    // In the components-visual project, whose browser is in the pinned
    // Playwright container that rendered the baseline.
    test("looks as it did", { tag: "@visual" }, async ({ page }, testInfo) => {
      requireScreenshotBrowser(testInfo);
      await page.setViewportSize({ width: 1280, height: 900 });
      await openGallery(page);
      await expect(page).toHaveScreenshot(`gallery-${theme}.png`, { fullPage: true });
    });

    test("has no accessibility violations", async ({ page }) => {
      await openGallery(page);
      expect(await axeViolations(page)).toEqual([]);

      // Nor with the overlays open.
      await page.getByRole("button", { name: "Claim…" }).click();
      await expect(page.getByRole("dialog", { name: "Claim Payroll API" })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");

      await page.getByRole("button", { name: "Account" }).click();
      await expect(page.getByRole("menu")).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");

      // External links with a description, and a line of text.
      await page.getByRole("button", { name: "Help" }).click();
      await expect(page.getByRole("menu", { name: "Help" })).toBeVisible();
      expect(await axeViolations(page)).toEqual([]);
      await page.keyboard.press("Escape");

      await page.getByRole("button", { name: "Toast: danger" }).click();
      await expect(page.getByRole("region", { name: "Notifications" })).toContainText(
        "A danger toast.",
      );
      expect(await axeViolations(page, { withToasts: true })).toEqual([]);
    });

    test("fits a phone without scrolling sideways", async ({ page }) => {
      await page.setViewportSize({ width: 390, height: 844 });
      await openGallery(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
    });
  });
}

test("a stat card's Pills stay inside it on a phone", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openGallery(page);
  const section = page.locator("section", {
    has: page.getByRole("heading", { name: "Stat cards" }),
  });
  const cards = section.getByRole("listitem").getByRole("link");
  await expect(cards.first()).toBeVisible();
  // What sticks out of its card: anything shown, past its edges.
  const overflow = await cards.evaluateAll((links) =>
    links.flatMap((link) => {
      const card = link.getBoundingClientRect();
      return [...link.querySelectorAll("*")]
        .filter((el) => !el.closest(".sr-only"))
        .map((el) => ({ el, box: el.getBoundingClientRect() }))
        .filter(
          ({ box }) =>
            box.width > 0 && (box.left < card.left - 0.5 || box.right > card.right + 0.5),
        )
        .map(({ el }) => `${link.textContent}: ${el.textContent}`);
    }),
  );
  expect(overflow).toEqual([]);
});

test("a loading button keeps its width", async ({ page }) => {
  await openGallery(page);
  const claim = page.getByTestId("loading-demo");
  const before = await claim.boundingBox();

  await page.getByRole("button", { name: "Start loading" }).click();
  await expect(claim).toHaveAttribute("aria-busy", "true");
  await expect(claim).toHaveAccessibleName("Claiming…");
  const during = await claim.boundingBox();

  expect(during?.width).toBe(before?.width);
  expect(during?.height).toBe(before?.height);
});

test("an icon-only button is a square with no side padding, at every size", async ({ page }) => {
  await openGallery(page);
  const buttons = page.getByTestId("icon-button");
  await expect(buttons).toHaveCount(3);
  for (const button of await buttons.all()) {
    await expect(button).toHaveCSS("padding-left", "0px");
    await expect(button).toHaveCSS("padding-right", "0px");
    const box = await button.boundingBox();
    expect(box?.width).toBe(box?.height);
  }
});

test("a stacked action group is one column of buttons as wide as each other, primary first", async ({
  page,
}) => {
  await openGallery(page);
  const group = page.getByTestId("stacked-action-group");
  const [claim, request] = [
    await group.getByRole("button", { name: "Claim" }).boundingBox(),
    await group.getByRole("button", { name: "Request" }).boundingBox(),
  ];
  if (!claim || !request) throw new Error("the stacked action group isn't rendered");
  // One over the other, Claim on top, at one width and one left edge.
  expect(request.y).toBeGreaterThanOrEqual(claim.y + claim.height);
  expect(claim.x).toBe(request.x);
  expect(claim.width).toBe(request.width);
});

test("a link in running text is underlined", async ({ page }) => {
  await openGallery(page);
  const link = page.getByRole("link", { name: "Members page" });
  await expect(link).toHaveCSS("text-decoration-line", "underline");
  expect(await axeViolations(page, { rules: ["link-in-text-block"] })).toEqual([]);
});

test("a data link is underlined at rest, and turns --link on hover", async ({ page }) => {
  await openGallery(page);
  const links = page.locator("section", {
    has: page.getByRole("heading", { name: "Links", exact: true }),
  });
  const name = links.getByRole("link", { name: "Payroll API" });
  const colour = (token: string) =>
    page.evaluate((t) => {
      const probe = document.createElement("span");
      probe.style.color = `var(${t})`;
      document.body.append(probe);
      const { color } = getComputedStyle(probe);
      probe.remove();
      return color;
    }, token);

  await expect(name).toHaveCSS("text-decoration-line", "underline");
  await expect(name).toHaveCSS("text-decoration-color", await colour("--fg-3"));
  await expect(name).toHaveCSS("color", await colour("--fg"));

  await name.hover();
  await expect(name).toHaveCSS("color", await colour("--link"));
  await expect(name).toHaveCSS("text-decoration-color", await colour("--link"));
  await expect(name).toHaveCSS("text-decoration-thickness", "2px");

  // A Pill link's underline is the Pill's, in the Pill's own colour.
  const pill = links.getByRole("link", { name: /14, 19%, many/ }).locator(":scope > *");
  await expect(pill).toHaveCSS("text-decoration-line", "underline");
  await expect(pill).toHaveCSS("text-decoration-color", await colour("--danger-soft-fg"));
  // A popover's trigger is dotted, so it isn't taken for a link.
  await expect(links.getByRole("button", { name: "Yes: through" })).toHaveCSS(
    "text-decoration-style",
    "dotted",
  );
});

test("a vault picker's list starts with the vault chosen in view, and the page doesn't move", async ({
  page,
}) => {
  await openGallery(page);
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
  const list = page
    .getByRole("group", { name: "Many, starting with one further down" })
    .getByRole("radiogroup", { name: "Key Vault" });
  const shown = async (name: string) => {
    const view = await list.boundingBox();
    const radio = await list.getByRole("radio", { name, exact: true }).boundingBox();
    if (!view || !radio) throw new Error(`${name} isn't laid out`);
    return radio.y >= view.y && radio.y + radio.height <= view.y + view.height;
  };
  await expect(list.getByRole("radio", { name: "Vault 9" })).toBeChecked();
  expect(await shown("Vault 9")).toBe(true);
  expect(await shown("Vault 1")).toBe(false);
});
