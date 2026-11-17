import { expect, test, type APIRequestContext } from "@playwright/test";

import { createOrganization, openInvitations, orgTab, signIn, unique } from "./helpers";

// In fake mode, Lookout delivers email to the Compose stack's Mailpit
// instead of Graph. These tests read it back through Mailpit's API.
const mailpit = process.env.LOOKOUT_E2E_MAILPIT_URL ?? "http://localhost:8025";

interface MailpitSummary {
  ID: string;
  Subject: string;
}

/** Waits for one email to the address to reach Mailpit, and returns it. */
async function emailTo(request: APIRequestContext, address: string) {
  let found: MailpitSummary | undefined;
  await expect
    .poll(
      async () => {
        const res = await request.get(`${mailpit}/api/v1/search`, {
          params: { query: `to:"${address}"` },
        });
        expect(res.ok()).toBe(true);
        const body = (await res.json()) as { messages: MailpitSummary[] };
        found = body.messages[0];
        return body.messages.length;
      },
      { message: `an email to ${address} in Mailpit`, timeout: 30_000 },
    )
    .toBe(1);
  if (!found) throw new Error(`no email to ${address}`);
  const res = await request.get(`${mailpit}/api/v1/message/${found.ID}`);
  expect(res.ok()).toBe(true);
  return (await res.json()) as {
    Subject: string;
    Text: string;
    HTML: string;
    From: { Address: string };
  };
}

test("an Organization admin sets up the Mail connection, and Invitations are emailed", async ({
  page,
  request,
  baseURL,
}) => {
  const org = unique("E2E Mail");
  const sender = `lookout-${org.suffix}@contoso.example`;
  await signIn(page, /Avery Operator/);
  await createOrganization(page, org);

  await orgTab(page, "Mail connection").click();
  await page.getByLabel("Tenant ID").fill(crypto.randomUUID());
  await page.getByLabel("Client ID").fill(crypto.randomUUID());
  await page.getByLabel("Sender mailbox").fill(sender);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page.getByRole("button", { name: "Set up Mail connection" }).click();
  await expect(page.getByRole("button", { name: "Save changes" })).toBeVisible();
  await expect(page.getByLabel("Client secret")).toHaveValue("");

  const admin = `admin-${org.suffix}@contoso.example`;
  await page.getByLabel("Send to").fill(admin);
  await page.getByRole("button", { name: "Send test email" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Sent to" })).toContainText(admin);
  const testEmail = await emailTo(request, admin);
  expect(testEmail.Subject).toBe(`Lookout test email for ${org.name}`);
  expect(testEmail.From.Address).toBe(sender);

  // The worker delivers the Invitation email through the pipeline.
  const invitee = `invitee-${org.suffix}@fabrikam.example`;
  await openInvitations(page);
  await page.getByRole("button", { name: "Invite", exact: true }).click();
  await page.getByRole("textbox", { name: "Email address" }).fill(invitee);
  await page.getByRole("button", { name: "Send Invitation" }).click();
  await expect(page.getByRole("row", { name: new RegExp(invitee) })).toContainText("Pending");
  const invitation = await emailTo(request, invitee);
  expect(invitation.Subject).toBe(`You're invited to join ${org.name} on Lookout`);
  expect(invitation.Text).toContain(`${baseURL ?? ""}/account`);
  expect(invitation.HTML).toContain(`href="${baseURL ?? ""}/account"`);

  await orgTab(page, "Email deliveries").click();
  await expect(page.getByRole("row", { name: new RegExp(invitee) })).toContainText("Sent");
  await expect(page.getByRole("row", { name: new RegExp(admin) })).toContainText("Test email");
});
