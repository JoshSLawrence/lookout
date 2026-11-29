import { expect, test } from "@playwright/test";

import {
  actAsNewClient,
  createOrganization,
  openAccountMenu,
  openAccountPage,
  signIn,
  unique,
} from "./helpers";

// These run against the Compose stack in fake mode, whose fake sign-in page
// stands in for Entra. Everything after it is the real code path.

test("a Platform operator signs in, sees their Account and signs out", async ({
  page,
  context,
}) => {
  await actAsNewClient(page);
  // With no session, the app starts sign-in by itself.
  await page.goto("/account");
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
  await page.getByRole("link", { name: /Avery Operator/ }).click();

  // Sign-in returns to the page it started from.
  await expect(page).toHaveURL(/\/account$/);
  await expect(page.getByRole("heading", { level: 1, name: "Avery Operator" })).toBeVisible();
  await openAccountPage(page);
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

  // Signing out lands on the signed-out page, which doesn't sign straight
  // back in, even when reloaded.
  await (await openAccountMenu(page)).getByRole("menuitem", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/sign-in\?signedOut=true$/);
  await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  expect(await context.cookies()).toEqual([]);
  await page.reload();
  await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  await expect(page).toHaveURL(/\/sign-in\?signedOut=true$/);

  // The session is gone, and this tab signed out: opening a page shows the
  // signed-out page rather than signing straight back in, until the person
  // signs in themselves, which returns to the page.
  await page.goto("/account");
  await expect(page).toHaveURL(/\/sign-in\?signedOut=true&returnTo=%2Faccount$/);
  await expect(page.getByRole("heading", { name: "You’re signed out" })).toBeVisible();
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await page.getByRole("link", { name: /Avery Operator/ }).click();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  await expect(page).toHaveURL(/\/account$/);
  expect(await page.evaluate(() => sessionStorage.length)).toBe(0);
});

test("a deep link opened signed out returns there once signed in", async ({ page, browser }) => {
  const org = unique("E2E Return");
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // In a browser with no session, the link starts sign-in by itself, and
  // returns to the page, query and all, rather than the Default
  // Organization.
  const context = await browser.newContext();
  const fresh = await context.newPage();
  await actAsNewClient(fresh);
  const deepLink = `/o/${org.slug}/app-registrations?name=payments`;
  await fresh.goto(deepLink);
  await expect(fresh.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
  await fresh.getByRole("link", { name: /Avery Operator/ }).click();
  await expect(fresh.getByRole("heading", { name: "App registrations" })).toBeVisible();
  const landed = new URL(fresh.url());
  expect(landed.pathname + landed.search).toBe(deepLink);
  await context.close();
});

test("a deep link to an Organization someone can't see is not found once signed in", async ({
  browser,
}) => {
  const context = await browser.newContext();
  const page = await context.newPage();
  await actAsNewClient(page);
  const deepLink = `/o/${unique("E2E Hidden").slug}/teams`;
  await page.goto(deepLink);
  await page.getByRole("link", { name: /Avery Operator/ }).click();
  await expect(page.getByRole("heading", { name: "Organization not found" })).toBeVisible();
  expect(new URL(page.url()).pathname).toBe(deepLink);
  await context.close();
});

// Whether the web app or the API gets it, a return-to page that isn't a
// page of the app is dropped, and sign-in stays on Lookout's own origin.
test("sign-in never returns to another site", async ({ page, baseURL }) => {
  const origin = new URL(baseURL ?? "http://unset.invalid").origin;
  const unsafe = [
    "//evil.example/",
    "/%2F%2Fevil.example",
    "/\\evil.example",
    "https://evil.example/",
  ];
  for (const start of ["/sign-in", "/api/v1/auth/login"]) {
    for (const returnTo of unsafe) {
      await actAsNewClient(page);
      // Away from the last round's page first: it may still be loading, and
      // a request of its own that's refused without the session would start
      // sign-in by itself, ending this round's navigation.
      await page.goto("about:blank");
      await page.context().clearCookies();
      await page.goto(`${start}?returnTo=${encodeURIComponent(returnTo)}`);
      await page.getByRole("link", { name: /Avery Operator/ }).click();
      await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
      const landed = new URL(page.url());
      expect(landed.origin).toBe(origin);
      // The home page, or the Default Organization once the operator has
      // one (other tests create them).
      expect(landed.pathname).toMatch(/^\/($|o\/[a-z0-9-]+$)/);
      // Let the next round start sign-in by itself again.
      await page.evaluate(() => {
        sessionStorage.clear();
      });
    }
  }
});

test("opening Lookout at another address signs in at the public URL", async ({ page, baseURL }) => {
  // The stack's public base URL is http://localhost:<port>, which is also
  // reachable as http://127.0.0.1:<port>: another origin.
  const publicURL = new URL(baseURL ?? "http://unset.invalid");
  test.skip(publicURL.hostname !== "localhost", "needs the stack's public base URL on localhost");
  const other = new URL(publicURL.href);
  other.hostname = "127.0.0.1";

  await actAsNewClient(page);
  await page.goto(new URL("/account", other).href);
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
  expect(new URL(page.url()).origin).toBe(publicURL.origin);
  await page.getByRole("link", { name: /Avery Operator/ }).click();

  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  expect(page.url()).toBe(new URL("/account", publicURL).href);
  await expect(page.getByRole("alert")).toHaveCount(0);

  // With a session at the public URL, the other address goes straight in.
  await page.goto(new URL("/account?tab=1", other).href);
  await expect(page.getByRole("heading", { level: 1, name: "Avery Operator" })).toBeVisible();
  expect(page.url()).toBe(new URL("/account?tab=1", publicURL).href);
});

test("starting sign-in at another address moves it to the public URL", async ({
  page,
  baseURL,
}) => {
  const publicURL = new URL(baseURL ?? "http://unset.invalid");
  test.skip(publicURL.hostname !== "localhost", "needs the stack's public base URL on localhost");
  const other = new URL(publicURL.href);
  other.hostname = "127.0.0.1";

  await actAsNewClient(page);
  await page.goto(new URL("/api/v1/auth/login", other).href);
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
  expect(new URL(page.url()).origin).toBe(publicURL.origin);
  await page.getByRole("link", { name: /Avery Operator/ }).click();
  await expect(page.getByRole("navigation", { name: "Main" })).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("the app doesn't start sign-in by itself twice in a minute", async ({ page }) => {
  await actAsNewClient(page);
  await page.goto("/sign-in");
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();

  // Back without a session, as if sign-in kept failing: no loop.
  await page.goto("/sign-in");
  await expect(page.getByRole("heading", { name: "Sign in to Lookout" })).toBeVisible();
  await expect(page).toHaveURL(/\/sign-in$/);
});

test("someone whose Entra tenant isn't registered is told what to do", async ({ page }) => {
  await actAsNewClient(page);
  await page.goto("/");
  await page.getByRole("link", { name: /Blake Member/ }).click();

  await expect(page).toHaveURL(/\/sign-in\?error=tenant_not_registered$/);
  await expect(page.getByRole("alert")).toContainText("Ask an Organization admin to invite you");
  // The error stays on screen, rather than starting sign-in again.
  await page.reload();
  await expect(page.getByRole("alert")).toContainText("Ask an Organization admin to invite you");
  await expect(page).toHaveURL(/\/sign-in\?error=tenant_not_registered$/);
});

test("a personal Microsoft account is turned away", async ({ page }) => {
  await actAsNewClient(page);
  await page.goto("/");
  await page.getByRole("link", { name: /Casey Personal/ }).click();

  await expect(page).toHaveURL(/\/sign-in\?error=personal_account$/);
  await expect(page.getByRole("alert")).toContainText("Sign in with your work or school account");
});

test("someone who starts signing in too often is told how long to wait", async ({ page }) => {
  const address = await actAsNewClient(page);
  // Spend this address's burst of 20.
  for (let i = 0; i < 20; i++) {
    const res = await page.request.get("/api/v1/auth/login", {
      headers: { "X-Forwarded-For": address },
      maxRedirects: 0,
    });
    expect(res.status()).toBe(302);
  }

  // Opening the app starts sign-in by itself, which is refused.
  await page.goto("/");
  await expect(page).toHaveURL(/\/sign-in\?error=too_many_attempts&retryAfter=\d+$/);
  const tooMany =
    /Too many sign-in attempts from your network in a short time\. Wait \d+ seconds?, then sign in again\./;
  await expect(page.getByRole("alert")).toContainText(tooMany);
  // The error stays on screen, rather than starting sign-in again.
  await page.reload();
  await expect(page).toHaveURL(/\/sign-in\?error=too_many_attempts&retryAfter=\d+$/);
  await expect(page.getByRole("alert")).toContainText(tooMany);

  // Another address isn't held back.
  await actAsNewClient(page);
  await page.getByRole("link", { name: "Sign in with Microsoft" }).click();
  await expect(page.getByRole("heading", { name: "Fake sign-in" })).toBeVisible();
});

test("sign-in starts are rate-limited through nginx without help from the client", async ({
  browser,
  playwright,
  baseURL,
}) => {
  // Unlike every other test, this client sends no X-Forwarded-For of its
  // own, as a browser doesn't: nginx's address for it, the Compose
  // network's gateway, is all the API has. Its budget is that address's.
  const publicURL = new URL(baseURL ?? "http://unset.invalid");
  const client = await playwright.request.newContext({ baseURL: publicURL.origin });
  const tooMany = /\/sign-in\?error=too_many_attempts&retryAfter=\d+$/;
  const start = (url: string, accept: string) =>
    client.get(url, { headers: { Accept: accept }, maxRedirects: 0 });
  const html = "text/html,application/xhtml+xml,*/*;q=0.8";

  // A browser that's refused is redirected, like any sign-in start, but to
  // the sign-in page with an error rather than to the identity provider.
  // The burst is 20, and a token comes back every 6 seconds, so the 22nd
  // start at the latest is refused. A run less than 2 minutes after the
  // last one finds part of the budget already spent.
  let allowed = 0;
  for (; allowed <= 22; allowed++) {
    const res = await start("/api/v1/auth/login", html);
    expect(res.status()).toBe(302);
    if (tooMany.test(res.headers()["location"] ?? "")) break;
  }
  expect(allowed).toBeLessThanOrEqual(21);

  // An API client that asks for JSON gets a 429 instead.
  const refused = await start("/api/v1/auth/login", "application/json");
  expect(refused.status()).toBe(429);
  expect(Number(refused.headers()["retry-after"])).toBeGreaterThan(0);
  expect(await refused.json()).toMatchObject({ code: "too_many_attempts" });

  // The move to the public URL, and its moved=1 loop breaker, count
  // against the same budget.
  if (publicURL.hostname === "localhost") {
    const other = new URL(publicURL.href);
    other.hostname = "127.0.0.1";
    for (const path of ["/api/v1/auth/login", "/api/v1/auth/login?moved=1"]) {
      const res = await start(new URL(path, other).href, html);
      expect(res.status()).toBe(302);
      expect(res.headers()["location"]).toMatch(tooMany);
    }
  }

  // A browser opening the app is told how long to wait.
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto("/");
  await expect(page).toHaveURL(tooMany);
  await expect(page.getByRole("alert")).toContainText("Too many sign-in attempts");
  await context.close();
  await client.dispose();
});
