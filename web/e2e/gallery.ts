import { expect, type Page } from "@playwright/test";

import { defaultPalette, palettes, type Palette } from "../src/palettes";
import { pageReady } from "./helpers";

// What the component gallery's specs share: components.spec.ts and
// components-a11y.spec.ts.

/** Opens the gallery in palette, and waits for its fonts. */
export async function openGallery(page: Page, palette: Palette = palettes[0]) {
  await page.goto("/dev/components");
  // Vite compiles the gallery on its first load, which can take longer than
  // the default 5 seconds.
  await expect(page.getByRole("heading", { name: "Component gallery" })).toBeVisible(pageReady);
  if (palette.id !== defaultPalette) {
    await page
      .getByRole("group", { name: "Colour scheme" })
      .getByRole("button", { name: palette.name })
      .click();
    await expect(page.locator("html")).toHaveAttribute("data-palette", palette.id);
  }
  await page.evaluate(() => document.fonts.ready);
}
