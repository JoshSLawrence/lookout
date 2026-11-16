import { expect, test } from "@playwright/test";

// The signed-out page needs no session, and doesn't start sign-in by
// itself.
test("the signed-out page shows the server version", async ({ page }) => {
  const consoleErrors: string[] = [];
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });

  await page.goto("/sign-in?signedOut=true");
  await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  await expect(page.getByText(/^Server version \S+/)).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);

  // Catches Content-Security-Policy violations and failed requests too.
  expect(consoleErrors).toEqual([]);
});
