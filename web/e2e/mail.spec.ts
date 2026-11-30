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
  const headers = await request.get(`${mailpit}/api/v1/message/${found.ID}/headers`);
  expect(headers.ok()).toBe(true);
  return {
    ...((await res.json()) as {
      Subject: string;
      Text: string;
      HTML: string;
      From: { Name: string; Address: string };
      Inline: { ContentID: string; ContentType: string }[];
    }),
    Headers: (await headers.json()) as Record<string, string[]>,
  };
}

/** Checks an email carries the brand mark inline, From's display name and
 * the headers that stop automatic replies. */
function expectBranded(email: Awaited<ReturnType<typeof emailTo>>) {
  expect(email.From.Name).toBe("Lookout");
  expect(email.Inline).toEqual([
    expect.objectContaining({ ContentID: "lookout-mark", ContentType: "image/png" }),
  ]);
  expect(email.HTML).toContain('src="cid:lookout-mark"');
  expect(email.Headers["Auto-Submitted"]).toEqual(["auto-generated"]);
  expect(email.Headers["X-Auto-Response-Suppress"]).toEqual(["OOF, AutoReply"]);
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

  await orgTab(page, "Email").click();
  await page.getByLabel("Tenant ID").fill(crypto.randomUUID());
  await page.getByLabel("Client ID").fill(crypto.randomUUID());
  await page.getByLabel("Sender mailbox").fill(sender);
  await page.getByLabel("Client secret").fill("fake-mode-ignores-this-value");
  await page
    .getByRole("form", { name: "Mail connection" })
    .getByRole("button", { name: "Save" })
    .click();
  await expect(
    page.getByRole("form", { name: "Mail connection" }).getByText("Set up", { exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("Client secret")).toHaveValue("");

  const admin = `admin-${org.suffix}@contoso.example`;
  await page.getByLabel("Send to").fill(admin);
  await page.getByRole("button", { name: "Send test email" }).click();
  await expect(page.getByRole("status").filter({ hasText: "Sent to" })).toContainText(admin);
  const testEmail = await emailTo(request, admin);
  expect(testEmail.Subject).toBe(`Lookout test email for ${org.name}`);
  expect(testEmail.From.Address).toBe(sender);
  expectBranded(testEmail);
  // Its recipient may not be a member, so its footer's "Manage your
  // notifications" opens the Account page, not the Organization's.
  expect(testEmail.HTML).toContain(`href="${baseURL ?? ""}/account#notifications"`);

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
  // The invitee isn't a member yet, so the footer links to their Account.
  expect(invitation.HTML).toContain(`href="${baseURL ?? ""}/account#notifications"`);
  expectBranded(invitation);

  await orgTab(page, "Email").click();
  await page
    .getByRole("navigation", { name: "Email" })
    .getByRole("link", { name: "Deliveries" })
    .click();
  await expect(page).toHaveURL(new RegExp(`/o/${org.slug}/email/deliveries$`));
  await expect(page.getByRole("row", { name: new RegExp(invitee) })).toContainText("Sent");
  await expect(page.getByRole("row", { name: new RegExp(admin) })).toContainText("Test email");
});
