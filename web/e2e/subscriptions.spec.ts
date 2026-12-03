import { randomUUID } from "node:crypto";

import { expect, test, type APIRequestContext } from "@playwright/test";

import {
  allowUnregisteredVaults,
  createOrganization,
  inviteDana,
  orgTab,
  signIn,
  unique,
} from "./helpers";

// The fake Graph's Contoso connection, which works with any tenant ID as a
// copy of the fake Contoso tenant (Tenant-wide), so each run registers an
// Entra tenant of its own.
const fakeContoso = {
  clientId: "5b0c1d2e-3f40-4a51-8b62-c7d8e9f0a1b2",
  clientSecret: "fake-contoso-connection-secret",
};

const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

interface MailpitSummary {
  ID: string;
  Subject: string;
}

/**
 * Waits for an email to address, whose subject starts with subject and
 * which mentions text, to reach Mailpit, and returns its subject.
 */
async function emailTo(request: APIRequestContext, address: string, subject: string, text: string) {
  let found: MailpitSummary | undefined;
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `to:"${address}" subject:"${subject}" "${text}"` },
        });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: MailpitSummary[] };
        found = body.messages[0];
        return body.messages.length;
      },
      { message: `an email to ${address} about ${text} in Mailpit`, timeout: 90_000 },
    )
    .toBeGreaterThan(0);
  if (!found) throw new Error(`no email to ${address}`);
  return found.Subject;
}

test("subscribe to a master list filter, and get emailed when a matching event happens", async ({
  page,
  browser,
  request,
}) => {
  test.setTimeout(180_000);
  const org = unique("E2E Subs");
  const team = `Payroll ${org.suffix.slice(-6)}`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  // A Mail connection, so the Organization's email goes out (to Mailpit).
  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(randomUUID());
  await page.getByLabel("Client ID").fill(randomUUID());
  await page.getByLabel("Sender mailbox").fill(`lookout-${org.suffix}@contoso.example`);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();

  await orgTab(page, "Entra tenants").click();
  await page.getByRole("button", { name: "Register an Entra tenant" }).click();
  const register = page.getByRole("form", { name: "Register an Entra tenant" });
  await register.getByLabel("Tenant ID").fill(randomUUID());
  await register.getByLabel("Display name").fill(`Contoso ${org.slug}`);
  await register.getByLabel("Client ID").fill(fakeContoso.clientId);
  await register.getByLabel("Client secret").fill(fakeContoso.clientSecret);
  await register.getByRole("button", { name: "Register" }).click();

  await orgTab(page, "Teams").click();
  await page.getByRole("button", { name: "Create a Team" }).click();
  await page.getByRole("textbox", { name: "Team name" }).fill(team);
  await page.getByRole("button", { name: "Create Team" }).click();
  await expect(page.getByRole("heading", { name: team })).toBeVisible();

  // Dana, a plain member on no Team, subscribes to the master list
  // filtered to HR Portal, before anything has happened to it.
  await inviteDana(page, browser, org);
  const danaContext = await browser.newContext();
  const dana = await danaContext.newPage();
  await signIn(dana, /Dana Invitee/);
  await dana.goto(`/o/${org.slug}/app-registrations`);
  const status = dana.getByRole("status");
  await expect(async () => {
    await dana.reload();
    await expect(status).toHaveText("6 app registrations", { timeout: 2_000 });
  }).toPass({ timeout: 45_000 });
  await dana.getByRole("searchbox", { name: "Search app registrations" }).fill("HR Portal");
  await expect(status).toHaveText("1 of 6 app registrations · “HR Portal”");
  await dana.getByRole("button", { name: "More filters" }).click();
  await dana.getByRole("combobox", { name: "Expired client secrets" }).selectOption("no");
  // Of the 5 that have no expired client secret: Payroll API has.
  await expect(status).toHaveText(
    "1 of 5 app registrations · matching these filters · “HR Portal”",
  );
  await dana.getByRole("link", { name: "Subscribe to this filter" }).click();

  // It opens her Notifications page with the Subscription pre-filled.
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}/notifications\\?`));
  const form = dana.getByRole("form", { name: "New Subscription" });
  await expect(form.getByRole("textbox", { name: "App registration name pattern" })).toHaveValue(
    "*HR Portal*",
  );
  // The filter a rule can't express is explained, not silently dropped.
  await expect(
    dana.getByText(/“Expired client secrets” describes an app registration/),
  ).toBeVisible();
  await expect(form.getByRole("status")).toHaveText("Matches 1 app registration now.");
  await form.getByRole("button", { name: "Subscribe" }).click();
  const saved = dana.getByRole("listitem", { name: "Subscription 1" });
  await expect(saved).toContainText("App registration name matches “*HR Portal*”");
  await expect(saved).toContainText("Matches 1 app registration now.");
  // The draft leaves the URL once it's saved.
  await expect(dana).toHaveURL(new RegExp(`/o/${org.slug}/notifications$`));
  await danaContext.close();

  // Avery claims HR Portal for the Team and binds its client secret, and
  // the worker rotates it at once: Rotated.
  await orgTab(page, "App registrations").click();
  await page.getByRole("link", { name: "Contoso HR Portal", exact: true }).click();
  await page.getByRole("button", { name: "Claim Contoso HR Portal" }).click();
  await page.getByRole("button", { name: "Claim for this Team" }).click();
  await expect(page.getByRole("link", { name: team, exact: true })).toBeVisible();
  await allowUnregisteredVaults(page, org.slug);
  await page.getByRole("button", { name: "Create a Rotation binding" }).click();
  const binding = page.getByRole("form", { name: "Create a Rotation binding" });
  await binding
    .getByLabel("Vault URI")
    .fill(`https://e2e-${org.suffix.slice(-8)}.vault.azure.net/`);
  await binding.getByRole("button", { name: "Create and rotate" }).click();
  await expect(
    page.getByRole("status").filter({
      hasText: `Created e2e-${org.suffix.slice(-8)}.vault.azure.net / contoso-hr-portal-client-secret.`,
    }),
  ).toBeVisible();

  // Dana, who isn't on the Team, is emailed through her Subscription.
  expect(await emailTo(request, "dana@fabrikam.example", "Rotated", org.name)).toBe(
    `Rotated: Contoso HR Portal → e2e-${org.suffix.slice(-8)}.vault.azure.net / contoso-hr-portal-client-secret`,
  );
});
