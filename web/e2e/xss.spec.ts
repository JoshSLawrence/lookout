import { randomUUID } from "node:crypto";

import { expect, test, type APIRequestContext, type Page } from "@playwright/test";

import { orgTab, signIn, unique } from "./helpers";

// Stored XSS: everything people type that Lookout shows again, the
// Organization name, Team name, Entra tenant display name, Notes,
// justifications and reasons, carries markup that would run script. Every
// page, dialog, toast and email that shows it must show it as text.

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

/**
 * Checks nothing on the page came from a payload: no element, event handler
 * or script link it could add, and no script it ran. The app's CSP would
 * stop an injected handler running, so the markup itself is what's checked.
 */
async function expectInert(page: Page, where: string) {
  const found = await page.evaluate(() => {
    const all = [...document.querySelectorAll("*")];
    return {
      ran: (window as unknown as { __xss?: unknown }).__xss ?? null,
      elements: all
        .filter(
          (e) =>
            (e.tagName === "IMG" && e.getAttribute("src") === "x") ||
            (e.tagName === "SCRIPT" && e.textContent.includes("__xss")) ||
            ["IFRAME", "OBJECT", "EMBED"].includes(e.tagName),
        )
        .map((e) => e.outerHTML),
      handlers: all
        .filter((e) => [...e.attributes].some((a) => a.name.toLowerCase().startsWith("on")))
        .map((e) => e.outerHTML.slice(0, 200)),
      scriptLinks: all
        .filter((e) =>
          ["href", "src", "action", "formaction", "xlink:href"].some((a) =>
            /^\s*(javascript|data|vbscript):/i.test(e.getAttribute(a) ?? ""),
          ),
        )
        .map((e) => e.outerHTML.slice(0, 200)),
    };
  });
  expect(found, `${where}: what the payloads injected`).toEqual({
    ran: null,
    elements: [],
    handlers: [],
    scriptLinks: [],
  });
}

interface MailpitMessage {
  ID: string;
  Subject: string;
  To: { Address: string }[];
}

/** Waits for at least n emails that mention text, and returns them. */
async function emailsMentioning(request: APIRequestContext, text: string, n: number) {
  let messages: MailpitMessage[] = [];
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `"${text}"` },
        });
        expect(res.ok()).toBe(true);
        messages = ((await res.json()) as { messages: MailpitMessage[] }).messages;
        return messages.length;
      },
      { message: `${String(n)} emails mentioning ${text} in Mailpit`, timeout: 60_000 },
    )
    .toBeGreaterThanOrEqual(n);
  return Promise.all(
    messages.map(async (m) => {
      const res = await request.get(`${mailpit}/api/v1/message/${m.ID}`);
      expect(res.ok()).toBe(true);
      return (await res.json()) as { Subject: string; HTML: string; Text: string };
    }),
  );
}

test("names, Notes and reasons with script in them render as text everywhere", async ({
  page,
  context,
  request,
}) => {
  test.setTimeout(180_000);
  const { suffix } = unique("E2E XSS");
  const tag = suffix.slice(-6);
  // Each payload tries another way in: an element with a handler, breaking
  // out of an attribute, and a script element.
  const orgName = `XSS ${tag} <img src=x onerror=window.__xss='org'>`;
  const slug = `e2e-xss-${suffix}`;
  const teamName = `Team ${tag} "><img src=x onerror=window.__xss='team'>`;
  const tenantName = `Tenant ${tag} <script>window.__xss='tenant'</script>`;
  const justification = `Why ${tag} <img src=x onerror=window.__xss='justification'>`;
  const reason = `No ${tag} <img src=x onerror=window.__xss='reason'>`;
  // Markdown, which the app renders: raw HTML in it, and links to script.
  const note = [
    `## Runbook ${tag}`,
    "",
    `<img src=x onerror="window.__xss='note-html'">`,
    "",
    `<script>window.__xss='note-script'</script>`,
    "",
    `[a script link](javascript:window.__xss='note-link')`,
    "",
    `<a href="javascript:window.__xss='note-anchor'">an HTML link</a>`,
    "",
    `![an image](x" onerror="window.__xss='note-image')`,
    "",
    `[a data link](data:text/html,<script>window.__xss='note-data'</script>)`,
  ].join("\n");

  await signIn(page, /Avery Operator/);
  const { csrfToken } = (await (await page.request.get("/api/v1/me")).json()) as {
    csrfToken: string;
  };
  const api = async (method: string, path: string, data?: unknown) => {
    const res = await page.request.fetch(`/api/v1${path}`, {
      method,
      data,
      headers: { "X-Lookout-CSRF": csrfToken },
    });
    expect(res.ok(), `${method} ${path}: ${String(res.status())} ${await res.text()}`).toBe(true);
    return res.status() === 204 ? undefined : ((await res.json()) as Record<string, unknown>);
  };
  const org = `/orgs/${slug}`;

  // Avery creates the Organization, with a Mail connection, an Entra
  // tenant and a Team.
  await api("POST", "/platform/organizations", { name: orgName, slug });
  await api("PUT", `${org}/mail-connection`, {
    tenantId: randomUUID(),
    clientId: randomUUID(),
    senderMailbox: `lookout-${suffix}@contoso.example`,
    clientSecret: "fake-mode-ignores-this-value",
  });
  await api("POST", `${org}/entra-tenants`, {
    tenantId: randomUUID(),
    displayName: tenantName,
    clientId: fakeContoso.clientId,
    clientSecret: fakeContoso.clientSecret,
  });
  const team = (await api("POST", `${org}/teams`, { name: teamName })) as { id: string };

  // The worker syncs the Entra tenant.
  type App = { id: string; displayName: string; clientSecrets: { id: string }[] };
  let apps: App[] = [];
  await expect
    .poll(
      async () => {
        const page = (await api("GET", `${org}/app-registrations`)) as { appRegistrations: App[] };
        apps = page.appRegistrations;
        return apps.length;
      },
      { timeout: 45_000 },
    )
    .toBe(6);
  const app = (name: string) => {
    const found = apps.find((a) => a.displayName === name);
    if (!found) throw new Error(`no app registration ${name}`);
    return found;
  };
  const hrPortal = app("Contoso HR Portal");

  // The Team claims HR Portal, with Notes on it and its client secret, and
  // requests two more: one is denied, and one waits.
  await api("POST", `${org}/app-registrations/${hrPortal.id}/claim`, { teamId: team.id });
  await api("PUT", `${org}/app-registrations/${hrPortal.id}/note`, { body: note, version: 0 });
  const hrSecret = hrPortal.clientSecrets[0];
  if (!hrSecret) throw new Error("Contoso HR Portal has no client secret");
  await api("PUT", `${org}/app-registrations/${hrPortal.id}/client-secrets/${hrSecret.id}/note`, {
    body: note,
    version: 0,
  });
  const denied = (await api(
    "POST",
    `${org}/app-registrations/${app("Contoso Data Export").id}/claim-requests`,
    { teamId: team.id, justification },
  )) as { id: string };
  await api("POST", `${org}/claim-requests/${denied.id}/deny`, { reason });
  await api("POST", `${org}/app-registrations/${app("Contoso Legacy CRM").id}/claim-requests`, {
    teamId: team.id,
    justification,
  });
  await api("POST", `${org}/invitations`, { email: `xss-${suffix}@fabrikam.example` });

  // Every page that shows them.
  const pages: [string, string[]][] = [
    ["/platform", [orgName]],
    ["/account", [orgName]],
    [`/o/${slug}`, [orgName]],
    [`/o/${slug}/teams`, [teamName]],
    [`/o/${slug}/teams/${team.id}`, [teamName]],
    [`/o/${slug}/app-registrations`, [teamName]],
    [`/o/${slug}/app-registrations/${hrPortal.id}`, [teamName]],
    [`/o/${slug}/app-registrations/${hrPortal.id}?tab=details`, [teamName, `Runbook ${tag}`]],
    [`/o/${slug}/app-registrations/${hrPortal.id}?tab=client-secrets`, [`Runbook ${tag}`]],
    [`/o/${slug}/entra-tenants`, [tenantName]],
    [`/o/${slug}/requests`, [teamName, justification]],
    [`/o/${slug}/audit`, [teamName, tenantName]],
    [`/o/${slug}/members`, []],
    [`/o/${slug}/invitations`, []],
    ["/platform/audit", [orgName]],
  ];
  for (const [path, texts] of pages) {
    await page.goto(path);
    await expect(page.getByRole("main")).toBeVisible();
    if (path.endsWith("/requests")) {
      // Requests shows a justification once its row is expanded (#132).
      const show = page.getByRole("button", { name: /^Show the justification of / });
      await expect(show.first()).toBeVisible();
      // Each turns into Hide once clicked, so the first left is the next.
      while ((await show.count()) > 0) await show.first().click();
    }
    for (const text of texts) {
      const shown = page.getByText(text).filter({ visible: true }).first();
      await expect(shown, `${path} shows ${text}`).toBeVisible();
    }
    await expectInert(page, path);
  }

  // The Note's links lead nowhere but where Markdown allows.
  for (const tab of ["details", "client-secrets"]) {
    await page.goto(`/o/${slug}/app-registrations/${hrPortal.id}?tab=${tab}`);
    await expect(page.getByText(`Runbook ${tag}`).filter({ visible: true }).first()).toBeVisible();
    await expectInert(page, `the Notes on ${tab}`);
  }

  // A dialog and a toast that name the Team: Avery claims Build Pipeline.
  await page.goto(`/o/${slug}/app-registrations`);
  await page.getByRole("button", { name: "Claim Contoso Build Pipeline" }).click();
  const claim = page.getByRole("dialog", {
    name: "Claim the app registration Contoso Build Pipeline",
  });
  // The Team chosen is in the Team search, and listed once it's opened.
  const teamPicker = claim.getByRole("combobox", { name: "Team" });
  await expect(teamPicker).toHaveValue(teamName);
  await teamPicker.press("ArrowDown");
  await expect(page.getByRole("option", { name: teamName })).toBeVisible();
  await expectInert(page, "the Claim dialog");
  await teamPicker.press("Escape");
  await claim.getByRole("button", { name: "Claim for this Team" }).click();
  const toasts = page.getByRole("region", { name: "Notifications" });
  await expect(toasts).toContainText(teamName);
  await expectInert(page, "the toast");

  // A dialog that names the Entra tenant.
  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: `Actions for ${tenantName}` }).click();
  await page.getByRole("menuitem", { name: "Remove…" }).click();
  await expect(page.getByRole("dialog")).toContainText(tenantName);
  await expectInert(page, "the Remove dialog");
  await page.keyboard.press("Escape");

  // Its page, whose title and crumb name it.
  await page.getByRole("link", { name: tenantName, exact: true }).click();
  await expect(page.getByRole("heading", { name: tenantName, level: 1 })).toBeVisible();
  await expectInert(page, "the Entra tenant's page");

  // The emails: the Invitation, and the claim request's to Organization
  // admins and back to the Team. Their HTML holds the payloads as text, so
  // a page that renders it, with no CSP to stop a handler, runs nothing.
  const emails = await emailsMentioning(request, tag, 4);
  const reader = await context.newPage();
  for (const email of emails) {
    expect(email.HTML, email.Subject).not.toMatch(/<\s*(img|script)\b[^>]*(src=x|__xss)/i);
    await reader.setContent(email.HTML, { waitUntil: "load" });
    expect(await reader.locator("body").innerText(), email.Subject).toContain(tag);
    await expectInert(reader, `the email "${email.Subject}"`);
  }
  const all = emails.map((e) => e.HTML).join("\n");
  for (const text of [orgName, teamName, justification, reason]) {
    expect(all, `an email shows ${text} as text`).toContain(
      text
        .replaceAll("&", "&amp;")
        .replaceAll("<", "&lt;")
        .replaceAll(">", "&gt;")
        .replaceAll('"', "&#34;")
        .replaceAll("'", "&#39;"),
    );
  }
  await reader.close();
});
