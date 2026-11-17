import { expect, test } from "@playwright/test";

import { startAttackerSite } from "./attacker";
import { signIn, unique } from "./helpers";

// Cross-site request forgery: a page on another site, open in the same
// browser as a signed-in Lookout session, tries to change something with
// that session, and to read what Lookout knows. The session cookie is
// SameSite=Lax, and every state-changing request needs the session's CSRF
// token in a custom header, which another site can neither read nor send.

interface Me {
  csrfToken: string;
  account: { id: string };
}

test("a page on another site can't act with the session or read the API", async ({
  page,
  context,
  baseURL,
}) => {
  const lookout = new URL(baseURL ?? "http://unset.invalid");
  test.skip(lookout.hostname === "127.0.0.1", "needs the stack's public base URL off 127.0.0.1");
  await signIn(page, /Avery Operator/);
  // signIn's X-Forwarded-For would make every request a non-simple one,
  // which the browser preflights; an attacker's page sends no such header.
  await context.setExtraHTTPHeaders({});
  const me = (await (await page.request.get("/api/v1/me")).json()) as Me;
  const org = unique("E2E Cross site");
  const created = await page.request.post("/api/v1/platform/organizations", {
    data: { name: org.name, slug: org.slug },
    headers: { "X-Lookout-CSRF": me.csrfToken },
  });
  expect(created.status()).toBe(201);
  const teams = `${lookout.origin}/api/v1/orgs/${org.slug}/teams`;
  const logout = `${lookout.origin}/api/v1/auth/logout`;

  // A form posts JSON as text/plain: its one field's name and value
  // together read as {"name":"Forged by a form","x":"="}.
  const site = await startAttackerSite({
    "/logout": `<!doctype html><body onload="document.forms[0].submit()">
      <form method="post" action="${logout}"></form>`,
    "/team": `<!doctype html><body onload="document.forms[0].submit()">
      <form method="post" action="${teams}" enctype="text/plain">
        <input name='{"name":"Forged by a form","x":"' value='"}'>
      </form>`,
    "/fetch": `<!doctype html><title>Attacker</title>`,
  });
  try {
    const attacker = await context.newPage();
    const forms: [string, string][] = [
      ["/logout", logout],
      ["/team", teams],
    ];
    for (const [path, target] of forms) {
      const res = attacker.waitForResponse(target);
      await attacker.goto(`${site.origin}${path}`);
      const refused = await res;
      expect(refused.status(), `the form on ${path}`).toBe(403);
      expect(((await refused.json()) as { code: string }).code).toBe("csrf_token_invalid");
    }

    await attacker.goto(`${site.origin}/fetch`);
    const outcomes = await attacker.evaluate(
      async ({ teams, logout, origin }) => {
        // What the attacker's script gets: a readable response, an opaque
        // one, or an error, when the browser won't send or show it.
        async function attempt(input: string, init: RequestInit) {
          try {
            const res = await fetch(input, init);
            return res.type === "opaque" ? "opaque" : `read ${String(res.status)}`;
          } catch {
            return "blocked";
          }
        }
        const post = (headers: Record<string, string>, mode: RequestMode = "cors") => ({
          method: "POST",
          mode,
          credentials: "include" as const,
          headers,
          body: JSON.stringify({ name: "Forged by a script" }),
        });
        return {
          "read /me and its CSRF token": await attempt(`${origin}/api/v1/me`, {
            credentials: "include",
          }),
          "POST as text/plain": await attempt(teams, post({ "Content-Type": "text/plain" })),
          "POST as JSON": await attempt(teams, post({ "Content-Type": "application/json" })),
          "POST with a CSRF header": await attempt(
            teams,
            post({ "Content-Type": "application/json", "X-Lookout-CSRF": "guessed" }),
          ),
          "POST in no-cors mode": await attempt(
            teams,
            post({ "Content-Type": "text/plain" }, "no-cors"),
          ),
          "sign out in no-cors mode": await attempt(logout, {
            method: "POST",
            mode: "no-cors",
            credentials: "include",
          }),
        };
      },
      { teams, logout, origin: lookout.origin },
    );
    // The no-cors requests are sent, and refused for want of the CSRF
    // token; their answers' Cross-Origin-Resource-Policy, same-origin on
    // every API response, keeps even an opaque response from the page. The
    // checks after this show they changed nothing.
    expect(outcomes).toEqual({
      "read /me and its CSRF token": "blocked",
      "POST as text/plain": "blocked",
      "POST as JSON": "blocked",
      "POST with a CSRF header": "blocked",
      "POST in no-cors mode": "blocked",
      "sign out in no-cors mode": "blocked",
    });
    await attacker.close();
  } finally {
    await site.close();
  }

  // The session still works, and nothing changed.
  const after = await page.request.get("/api/v1/me");
  expect(after.status()).toBe(200);
  expect(((await after.json()) as Me).account.id).toBe(me.account.id);
  const list = await page.request.get(`/api/v1/orgs/${org.slug}/teams`);
  expect(list.status()).toBe(200);
  expect(JSON.stringify(await list.json())).not.toContain("Forged");
});
