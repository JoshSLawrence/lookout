import { expect, test } from "@playwright/test";

// The sign-in page is the first thing anyone sees, and needs no session.
test("the sign-in page shows the server version", async ({ page }) => {
  const consoleErrors: string[] = [];
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });

  await page.goto("/sign-in");
  await expect(page.getByRole("heading", { name: "Lookout" })).toBeVisible();
  await expect(page.getByText(/^Server version \S+/)).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);

  // Catches Content-Security-Policy violations and failed requests too.
  expect(consoleErrors).toEqual([]);
});
