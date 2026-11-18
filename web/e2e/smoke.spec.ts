import { expect, test } from "@playwright/test";

// The signed-out page needs no session, and doesn't start sign-in by
// itself. It links to the project, but never says which version runs:
// that's for signed-in people only.
test("the signed-out page links to the project, without the server version", async ({ page }) => {
  const consoleErrors: string[] = [];
  page.on("console", (msg) => {
    if (msg.type() === "error") consoleErrors.push(msg.text());
  });

  await page.goto("/sign-in?signedOut=true");
  await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  await expect(page.getByRole("link", { name: "Source code (opens in a new tab)" })).toBeVisible();
  await expect(page.getByText(/version/i)).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);

  // Catches Content-Security-Policy violations and failed requests too.
  expect(consoleErrors).toEqual([]);
});

test("the API tells nobody who isn't signed in which version runs", async ({ request }) => {
  const res = await request.get("/api/v1/meta");
  expect(res.ok()).toBe(true);
  const meta = (await res.json()) as Record<string, unknown>;
  expect(meta).not.toHaveProperty("version");
  expect(meta).toHaveProperty("projectLinks", true);
});
