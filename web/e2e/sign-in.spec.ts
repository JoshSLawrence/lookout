import { expect, test } from "@playwright/test";

// These run against the Compose stack in fake mode, whose fake sign-in page
// stands in for Entra. Everything after it is the real code path.

test("a Platform operator signs in, sees their Account and signs out", async ({
  page,
  context,
}) => {
  await page.goto("/account");
  await expect(page).toHaveURL(/\/sign-in$/);

  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
  await page.getByRole("link", { name: /Avery Operator/ }).click();

  // Sign-in lands on the home page, or in the Default Organization once the
  // operator has one (other tests create them).
  await expect(page).toHaveURL(/\/($|o\/[a-z0-9-]+$)/);
  await page
    .getByRole("navigation", { name: "Main" })
    .getByRole("link", { name: "Account" })
    .click();
  await expect(page.getByRole("heading", { name: "Account" })).toBeVisible();
  const account = page.getByRole("main");
  await expect(account).toContainText("Avery Operator");
  await expect(account).toContainText("avery@contoso.example");
  await expect(account.getByText("Platform operator", { exact: true })).toBeVisible();

  // The session is an HttpOnly cookie, and nothing else reaches the browser:
  // no script-readable cookies and nothing in browser storage.
  const cookies = await context.cookies();
  expect(cookies.map((c) => c.name)).toEqual(["__Host-lookout_session"]);
  expect(cookies[0]).toMatchObject({ httpOnly: true, secure: true, sameSite: "Lax", path: "/" });
  expect(
    await page.evaluate(() => ({
      cookie: document.cookie,
      local: localStorage.length,
      session: sessionStorage.length,
    })),
  ).toEqual({ cookie: "", local: 0, session: 0 });

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/sign-in$/);
  expect(await context.cookies()).toEqual([]);

  await page.goto("/account");
  await expect(page).toHaveURL(/\/sign-in$/);
});

test("someone whose Entra tenant isn't registered is told what to do", async ({ page }) => {
  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await page.getByRole("link", { name: /Blake Member/ }).click();

  await expect(page).toHaveURL(/\/sign-in\?error=tenant_not_registered$/);
  await expect(page.getByRole("alert")).toContainText("Ask an Organization admin to invite you");
});

test("a personal Microsoft account is turned away", async ({ page }) => {
  await page.goto("/sign-in");
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await page.getByRole("link", { name: /Casey Personal/ }).click();

  await expect(page).toHaveURL(/\/sign-in\?error=personal_account$/);
  await expect(page.getByRole("alert")).toContainText("Sign in with your work or school account");
});
