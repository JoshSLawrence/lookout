import { expect, type Page } from "@playwright/test";

import { defaultPalette, palettes, type Palette } from "../src/palettes";

/**
 * Opens the component gallery, /dev/components, in palette, and waits for
 * its fonts.
 */
export async function openGallery(page: Page, palette: Palette = palettes[0]) {
  await page.goto("/dev/components");
  await expect(page.getByRole("heading", { name: "Component gallery" })).toBeVisible();
  if (palette.id !== defaultPalette) {
    await page
      .getByRole("group", { name: "Colour scheme" })
      .getByRole("button", { name: palette.name })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-palette", palette.id);
  }
  await page.evaluate(() => document.fonts.ready);
}
