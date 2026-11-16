import { expect, test } from "@playwright/test";

import { signIn } from "./helpers";

// The page background, --bg, in each theme.
const lightBg = "rgb(247, 245, 242)";
const darkBg = "rgb(15, 14, 13)";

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

    const theme = page.getByRole("group", { name: "Theme" });
    await theme.getByRole("button", { name: "Dark" }).click();
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);

    await page.reload();
    expect(await page.evaluate(bodyBackground)).toBe(darkBg);
    await expect(theme.getByRole("button", { name: "Dark" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );

    await theme.getByRole("button", { name: "System" }).click();
    expect(await page.evaluate(bodyBackground)).toBe(lightBg);
  });
});
