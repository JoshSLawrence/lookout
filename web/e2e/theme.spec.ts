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
