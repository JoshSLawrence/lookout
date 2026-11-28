import { readFileSync } from "node:fs";
import { join } from "node:path";

import { expect, test } from "@playwright/test";

import { openAccountMenu, signIn } from "./helpers";

// The page background, --bg, in each theme, read from index.css's light
// block and its data-theme="dark" block, as getComputedStyle reports it.
const css = readFileSync(join(import.meta.dirname, "../src/index.css"), "utf8");

function bgToken(block: string) {
  const start = css.indexOf(`${block} {`);
  const hex = /--bg:\s*#([0-9a-f]{6});/i.exec(css.slice(start))?.[1];
  if (start < 0 || !hex) throw new Error(`index.css has no --bg in its ${block} block`);
  const channels = [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16));
  return `rgb(${channels.join(", ")})`;
}

const lightBg = bgToken("\n:root");
const darkBg = bgToken(':root[data-theme="dark"]');

// Evergreen's --bg, from its file's light block and its two dark blocks.
const evergreen = readFileSync(join(import.meta.dirname, "../src/palettes/evergreen.css"), "utf8");
function evergreenBg(block: string) {
  const start = evergreen.indexOf(block);
  const hex = /--bg:\s*#([0-9a-f]{6});/i.exec(evergreen.slice(start))?.[1];
  if (start < 0 || !hex) throw new Error(`evergreen.css has no --bg in its ${block} block`);
  return `rgb(${[0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(", ")})`;
}
const evergreenLightBg = evergreenBg(':root[data-palette="evergreen"],');
const evergreenDarkBg = evergreenBg(':root[data-theme="dark"][data-palette="evergreen"],');
const evergreenDarkPreferredBg = evergreenBg(
  ':root:not([data-theme="light"])[data-palette="evergreen"],',
);

function favicon() {
  return document.querySelector('link[rel="icon"][type="image/svg+xml"]')?.getAttribute("href");
}

function bodyBackground() {
  return getComputedStyle(document.body).backgroundColor;
}

// The signed-out page, which doesn't start sign-in by itself.
test.describe("with a browser that prefers dark", () => {
  test.use({ colorScheme: "dark" });

  test("the page is dark when no theme is stored", async ({ page }) => {
    await page.goto("/sign-in?signedOut=true");
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);
  });

  test("a stored Light choice wins from the first paint", async ({ page }) => {
    const consoleErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    await page.addInitScript(() => {
      localStorage.setItem("lookout-theme", "light");
    });

    await page.goto("/sign-in?signedOut=true");
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);
    expect(await page.evaluate(() => document.documentElement.dataset.theme)).toBe("light");

    // The inline script that applies it passes the Content-Security-Policy.
    await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
    expect(consoleErrors).toEqual([]);
  });

  test("a stored colour scheme wins from the first paint, with its mark and favicon", async ({
    page,
  }) => {
    const consoleErrors: string[] = [];
    page.on("console", (msg) => {
      if (msg.type() === "error") consoleErrors.push(msg.text());
    });
    await page.addInitScript(() => {
      localStorage.setItem("lookout-palette", "evergreen");
      localStorage.setItem("lookout-theme", "dark");
    });

    await page.goto("/sign-in?signedOut=true");
    expect(await page.evaluate(bodyBackground)).toBe(evergreenDarkBg);
    expect(await page.evaluate(() => document.documentElement.dataset.palette)).toBe("evergreen");
    expect(await page.evaluate(favicon)).toBe("/favicon-evergreen.svg");
    await expect(page.getByTestId("brand-mark")).toHaveAttribute("data-palette-mark", "evergreen");
    expect(consoleErrors).toEqual([]);
  });

  test("a stored colour scheme alone follows the browser's dark preference", async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("lookout-palette", "evergreen");
    });
    await page.goto("/sign-in?signedOut=true");
    expect(await page.evaluate(() => document.documentElement.dataset.theme)).toBeUndefined();
    expect(await page.evaluate(bodyBackground)).toBe(evergreenDarkPreferredBg);
    expect(await page.evaluate(favicon)).toBe("/favicon-evergreen.svg");
  });

  test("a stored name that isn't a colour scheme shows the default", async ({ page }) => {
    await page.addInitScript(() => {
      localStorage.setItem("lookout-palette", "sepia");
    });
    await page.goto("/sign-in?signedOut=true");
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);
    expect(await page.evaluate(() => document.documentElement.dataset.palette)).toBeUndefined();
    expect(await page.evaluate(favicon)).toBe("/favicon.svg");
  });
});

test.describe("with a browser that prefers light", () => {
  test.use({ colorScheme: "light" });

  test("the theme switch's choice survives a reload", async ({ page }) => {
    await signIn(page, /Avery Operator/);
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);

    // The theme is in the Account menu.
    let theme = (await openAccountMenu(page)).getByRole("group", { name: "Theme" });
    await theme.getByRole("menuitemradio", { name: "Dark" }).click();
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);

    await page.reload();
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);
    theme = (await openAccountMenu(page)).getByRole("group", { name: "Theme" });
    await expect(theme.getByRole("menuitemradio", { name: "Dark" })).toHaveAttribute(
      "aria-checked",
      "true",
    );

    await theme.getByRole("menuitemradio", { name: "System" }).click();
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);
  });
});

test.describe("the colour scheme", () => {
  test.use({ colorScheme: "light" });

  test("is chosen on the Account page, and the choice survives a reload", async ({ page }) => {
    await signIn(page, /Avery Operator/);
    await page.goto("/account");
    const appearance = page.getByRole("region", { name: "Appearance" });
    const schemes = appearance.getByRole("radiogroup", { name: "Colour scheme" });
    await expect(schemes.getByRole("radio", { name: "Tidewater Default" })).toBeChecked();
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);

    await schemes.getByRole("radio", { name: "Evergreen" }).click();
    expect(await page.evaluate(bodyBackground)).toBe(evergreenLightBg);
    expect(await page.evaluate(favicon)).toBe("/favicon-evergreen.svg");
    const mark = page.getByRole("navigation", { name: "Main" }).getByTestId("brand-mark");
    await expect(mark).toHaveAttribute("data-palette-mark", "evergreen");

    await page.reload();
    await expect(schemes.getByRole("radio", { name: "Evergreen" })).toBeChecked();
    expect(await page.evaluate(bodyBackground)).toBe(evergreenLightBg);
    await expect(mark).toHaveAttribute("data-palette-mark", "evergreen");

    // The arrow keys move and choose, as radios do.
    await schemes.getByRole("radio", { name: "Evergreen" }).focus();
    await page.keyboard.press("ArrowUp");
    await expect(schemes.getByRole("radio", { name: "Tidewater Default" })).toBeChecked();
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);
    expect(await page.evaluate(favicon)).toBe("/favicon.svg");
    await expect(mark).toHaveAttribute("data-palette-mark", "tidewater");
    expect(await page.evaluate(() => localStorage.getItem("lookout-palette"))).toBeNull();
  });

  test("the Account page's theme switch and the Account menu's stay in step", async ({ page }) => {
    await signIn(page, /Avery Operator/);
    await page.goto("/account");
    await page
      .getByRole("region", { name: "Appearance" })
      .getByRole("group", { name: "Theme" })
      .getByRole("button", { name: "Dark" })
      .click();
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);
    const theme = (await openAccountMenu(page)).getByRole("group", { name: "Theme" });
    await expect(theme.getByRole("menuitemradio", { name: "Dark" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
  });
});
