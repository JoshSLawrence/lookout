import { expect, test, type APIResponse } from "@playwright/test";

import { startAttackerSite } from "./attacker";
import { actAsNewClient } from "./helpers";

// The response headers that keep the browser from sniffing, framing,
// leaking or running what Lookout serves. They're set by the web
// container's nginx (web/nginx/security-headers.conf) and the API, so this
// checks what the browser actually gets.

/** A Content-Security-Policy, by directive. */
function parseCSP(header: string | undefined) {
  const directives: Record<string, string[]> = {};
  for (const part of (header ?? "").split(";")) {
    const [name, ...values] = part.trim().split(/\s+/);
    if (name) directives[name.toLowerCase()] = values;
  }
  return directives;
}

/** Referrer policies that never send a path to another origin. */
const strictReferrerPolicies = [
  "no-referrer",
  "same-origin",
  "strict-origin",
  "strict-origin-when-cross-origin",
];

/**
 * Checks res has the headers every response of Lookout's needs: a CSP that
 * forbids framing, plugins and inline or remote script, nosniff, a strict
 * Referrer-Policy and, served over HTTPS, HSTS.
 */
function expectSecurityHeaders(res: APIResponse, what: string, https: boolean) {
  const headers = res.headers();
  const csp = parseCSP(headers["content-security-policy"]);
  expect(headers["content-security-policy"], `${what}: Content-Security-Policy`).toBeTruthy();
  expect(csp["frame-ancestors"], `${what}: CSP frame-ancestors`).toEqual(["'none'"]);
  expect(csp["object-src"], `${what}: CSP object-src`).toEqual(["'none'"]);
  expect(csp["default-src"], `${what}: CSP default-src`).toEqual(["'self'"]);
  const scripts = csp["script-src"] ?? csp["default-src"];
  for (const unsafe of ["'unsafe-inline'", "'unsafe-eval'", "*", "data:", "http:", "https:"]) {
    expect(scripts, `${what}: CSP script-src allows ${unsafe}`).not.toContain(unsafe);
  }
  expect(["'self'", "'none'"], `${what}: CSP base-uri`).toContain(csp["base-uri"]?.join(" "));
  expect(["'self'", "'none'"], `${what}: CSP form-action`).toContain(csp["form-action"]?.join(" "));
  expect(headers["x-content-type-options"], `${what}: X-Content-Type-Options`).toBe("nosniff");
  expect(strictReferrerPolicies, `${what}: Referrer-Policy`).toContain(headers["referrer-policy"]);
  if (https) {
    const hsts = /max-age=(\d+)/.exec(headers["strict-transport-security"] ?? "");
    expect(
      Number(hsts?.[1] ?? 0),
      `${what}: Strict-Transport-Security max-age`,
    ).toBeGreaterThanOrEqual(180 * 24 * 60 * 60);
  }
}

/**
 * Checks an API response has the headers the API sets on every response
 * (httpapi.apiSecurityHeaders): it serves JSON, never a page, so its CSP
 * lets a response load nothing at all, which covers plugins and script
 * too, and be framed nowhere; with nosniff, a strict Referrer-Policy, a
 * same-origin Cross-Origin-Resource-Policy and, over HTTPS, HSTS.
 */
function expectAPISecurityHeaders(res: APIResponse, what: string, https: boolean) {
  const headers = res.headers();
  const csp = parseCSP(headers["content-security-policy"]);
  expect(headers["content-security-policy"], `${what}: Content-Security-Policy`).toBeTruthy();
  expect(csp["default-src"], `${what}: CSP default-src`).toEqual(["'none'"]);
  expect(csp["frame-ancestors"], `${what}: CSP frame-ancestors`).toEqual(["'none'"]);
  for (const directive of ["object-src", "script-src"]) {
    // Each falls back to default-src unless it loosens it.
    expect(csp[directive] ?? ["'none'"], `${what}: CSP ${directive}`).toEqual(["'none'"]);
  }
  expect(headers["x-content-type-options"], `${what}: X-Content-Type-Options`).toBe("nosniff");
  expect(strictReferrerPolicies, `${what}: Referrer-Policy`).toContain(headers["referrer-policy"]);
  expect(headers["cross-origin-resource-policy"], `${what}: Cross-Origin-Resource-Policy`).toBe(
    "same-origin",
  );
  if (https) {
    const hsts = /max-age=(\d+)/.exec(headers["strict-transport-security"] ?? "");
    expect(
      Number(hsts?.[1] ?? 0),
      `${what}: Strict-Transport-Security max-age`,
    ).toBeGreaterThanOrEqual(180 * 24 * 60 * 60);
  }
}

/** Whether the stack is served over HTTPS; browsers ignore HSTS over HTTP. */
function servedOverHTTPS(baseURL: string | undefined) {
  return new URL(baseURL ?? "http://unset.invalid").protocol === "https:";
}

test("the app's pages and assets carry the security headers", async ({ request, baseURL }) => {
  const https = servedOverHTTPS(baseURL);
  test.info().annotations.push({
    type: "HSTS",
    description: https
      ? "checked: the stack is served over HTTPS"
      : "not checked: the stack is plain HTTP, where browsers ignore HSTS; TLS ends in front of Lookout",
  });
  const index = await request.get("/");
  const script = /<script[^>]+src="(\/assets\/[^"]+\.js)"/.exec(await index.text())?.[1];
  const style = /<link[^>]+href="(\/assets\/[^"]+\.css)"/.exec(await index.text())?.[1];
  expect(script, "index.html loads a script from /assets/").toBeTruthy();
  expect(style, "index.html loads a stylesheet from /assets/").toBeTruthy();

  for (const path of [
    "/",
    // Client-side routes, which nginx answers with index.html.
    "/sign-in",
    "/o/contoso/app-registrations",
    "/platform",
    "/does-not-exist",
    script ?? "",
    style ?? "",
    "/assets/missing.js",
  ]) {
    const res = await request.get(path, { maxRedirects: 0 });
    expectSecurityHeaders(res, `GET ${path} (${String(res.status())})`, https);
  }
});

test("the API's responses carry the security headers", async ({ request, baseURL }) => {
  // Known gap api-security-headers: nginx's security headers are in the
  // locations that serve the app, and the API sets none of its own, so
  // /api/ responses have no CSP, nosniff or Referrer-Policy. The test
  // fails while the gap reproduces, so Playwright reports it as expected;
  // once fixed, it passes and Playwright fails it: remove this marker.
  test.fail(true, "known gap api-security-headers: /api/ responses have no security headers");
  const https = servedOverHTTPS(baseURL);
  for (const path of ["/api/v1/meta", "/api/v1/me", "/api/v1/does-not-exist"]) {
    const res = await request.get(path, { maxRedirects: 0 });
    expectAPISecurityHeaders(res, `GET ${path} (${String(res.status())})`, https);
  }
});

test("the API's responses are never cached", async ({ page, request }) => {
  await actAsNewClient(page);
  for (const res of [
    await request.get("/api/v1/meta"),
    await request.get("/api/v1/me"),
    await page.request.get("/api/v1/auth/login", { maxRedirects: 0 }),
    await request.post("/api/v1/auth/logout"),
  ]) {
    expect(res.headers()["cache-control"], `${res.url()} (${String(res.status())})`).toBe(
      "no-store",
    );
  }
});

test("another site can't frame Lookout", async ({ page, baseURL }) => {
  // The attacker's site is on 127.0.0.1, so needs Lookout on another host.
  const lookout = new URL(baseURL ?? "http://unset.invalid");
  test.skip(lookout.hostname === "127.0.0.1", "needs the stack's public base URL off 127.0.0.1");
  const site = await startAttackerSite({
    "/frame": `<!doctype html><title>Attacker</title>
      <iframe name="lookout" src="${lookout.origin}/o/contoso" width="800" height="600"></iframe>`,
  });
  try {
    // Lookout answers, and Chromium then refuses to show the answer.
    const blocked = page.waitForEvent(
      "requestfailed",
      (req) => req.url() === `${lookout.origin}/o/contoso`,
    );
    await page.goto(`${site.origin}/frame`);
    expect((await blocked).failure()?.errorText).toBe("net::ERR_BLOCKED_BY_RESPONSE");
    // It shows an error page in its place, so the app never loads there.
    const frame = page.frame({ name: "lookout" });
    expect(frame?.url()).toMatch(/^chrome-error:/);
    await expect(page.frameLocator("iframe[name=lookout]").locator("#root")).toHaveCount(0);
  } finally {
    await site.close();
  }
});
