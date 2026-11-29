import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const saved = {
  tenantId: "11111111-1111-4111-8111-111111111111",
  clientId: "22222222-2222-4222-8222-222222222222",
  senderMailbox: "lookout@contoso.example",
  clientSecretSetAt: "2026-11-15T12:00:00Z",
  clientSecretUnreadable: null,
  updatedAt: "2026-11-15T12:00:00Z",
  updatedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
  selfRotation: selfRotation(),
};

const sentDelivery = {
  id: "d1d1d1d1-0000-4000-8000-000000000001",
  eventKind: "mail_connection_test" as const,
  recipient: "avery@contoso.example",
  reason: "test" as const,
  subject: "Lookout test email for Contoso",
  status: "sent" as const,
  attempts: 1,
  lastError: null,
  createdAt: "2026-11-15T12:01:00Z",
  updatedAt: "2026-11-15T12:01:00Z",
  sentAt: "2026-11-15T12:01:00Z",
};

describe("Mail connection", () => {
  it("sets up a Mail connection, sending the client secret once", async () => {
    const bodies: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnectionNotConfigured(),
      handlers.setMailConnection(saved, (request) => {
        expect(request.headers.get(CSRF_HEADER)).toBe(testMeWithOrgs.csrfToken);
        void request
          .clone()
          .json()
          .then((body: unknown) => bodies.push(body));
      }),
    );
    renderApp("/o/contoso/email");

    await userEvent.type(await screen.findByLabelText(/^Tenant ID/), saved.tenantId);
    await userEvent.type(screen.getByLabelText(/^Client ID/), saved.clientId);
    await userEvent.type(screen.getByLabelText(/^Sender mailbox/), saved.senderMailbox);
    const secret = screen.getByLabelText(/^Client secret/);
    expect(secret).toHaveAttribute("type", "password");
    expect(secret).toBeRequired();
    await userEvent.type(secret, "the-client-secret");
    await userEvent.click(screen.getByRole("button", { name: "Set up Mail connection" }));

    await waitFor(() => {
      expect(bodies).toEqual([
        {
          tenantId: saved.tenantId,
          clientId: saved.clientId,
          senderMailbox: saved.senderMailbox,
          clientSecret: "the-client-secret",
        },
      ]);
    });
    // Once saved, the secret field is empty and optional, and the test
    // email appears.
    expect(await screen.findByRole("button", { name: "Save changes" })).toBeInTheDocument();
    expect(screen.getByLabelText(/^Client secret/)).toHaveValue("");
    expect(screen.getByLabelText(/^Client secret/)).not.toBeRequired();
    expect(screen.getByRole("button", { name: "Send test email" })).toBeInTheDocument();
  });

  it("says when Lookout can't decrypt the client secret", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnection({
        ...saved,
        clientSecretUnreadable: {
          since: "2026-11-16T08:00:00Z",
          keyVersion: 7,
          message:
            "Enter the Mail connection's client secret again, or check that LOOKOUT_MASTER_KEY lists master key version 7.",
        },
      }),
    );
    renderApp("/o/contoso/email");

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Lookout can’t decrypt the client secret of the Mail connection",
    );
    expect(alert).toHaveTextContent("lists master key version 7");
  });

  it("keeps the client secret when it's left empty", async () => {
    const bodies: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnection(saved),
      handlers.setMailConnection(
        { ...saved, senderMailbox: "alerts@contoso.example" },
        (request) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => bodies.push(body));
        },
      ),
    );
    renderApp("/o/contoso/email");
    const sender = await screen.findByLabelText(/^Sender mailbox/);
    expect(sender).toHaveValue("lookout@contoso.example");
    expect(screen.getByLabelText(/^Client secret/)).toHaveValue("");
    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => {
      expect(bodies).toEqual([
        {
          tenantId: saved.tenantId,
          clientId: saved.clientId,
          senderMailbox: "alerts@contoso.example",
        },
      ]);
    });
  });

  it("sends a test email to your UPN and shows why one failed", async () => {
    const to: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnection(saved),
      handlers.sendTestEmail(sentDelivery, (request) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => to.push(body));
      }),
    );
    renderApp("/o/contoso/email");
    expect(await screen.findByLabelText("Send to")).toHaveValue("avery@contoso.example");
    await userEvent.click(screen.getByRole("button", { name: "Send test email" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Sent to avery@contoso.example");
    expect(to).toEqual([{ to: "avery@contoso.example" }]);

    server.use(
      handlers.sendTestEmail({
        ...sentDelivery,
        status: "failed",
        sentAt: null,
        lastError: "sendMail answered HTTP 403: check Mail.Send",
      }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Send test email" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("HTTP 403: check Mail.Send");
  });
});

describe("Email deliveries", () => {
  it("lists sent and failed emails with why they failed, and why each went to its recipient", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.deliveries({
        deliveries: [
          {
            ...sentDelivery,
            id: "d1d1d1d1-0000-4000-8000-000000000002",
            eventKind: "invitation",
            recipient: "dana@fabrikam.example",
            reason: "invitee",
            subject: "You're invited to join Contoso on Lookout",
            status: "failed",
            sentAt: null,
            lastError: "This Organization has no Mail connection.",
          },
          sentDelivery,
          {
            ...sentDelivery,
            id: "d1d1d1d1-0000-4000-8000-000000000003",
            eventKind: "rotated",
            recipient: "erin@contoso.example",
            reason: null,
            subject: "Rotated: Payroll API → payroll-client-secret",
          },
        ],
      }),
    );
    renderApp("/o/contoso/email/deliveries");
    const failed = (await screen.findByText("dana@fabrikam.example")).closest("tr");
    if (!failed) throw new Error("no row for Dana");
    expect(within(failed).getByText("Invitation")).toBeInTheDocument();
    expect(within(failed).getByText("Failed")).toBeInTheDocument();
    expect(
      within(failed).getByText("This Organization has no Mail connection."),
    ).toBeInTheDocument();
    // The page's, not the sidebar's, which shows the signed-in Account's.
    const sent = within(screen.getByRole("main")).getByText("avery@contoso.example").closest("tr");
    if (!sent) throw new Error("no row for Avery");
    expect(within(sent).getByText("Sent")).toBeInTheDocument();
    // The kind, and the reason in a neutral pill.
    expect(within(sent).getByText("Test email")).toBeInTheDocument();
    expect(within(sent).getByText("Test recipient")).toBeInTheDocument();
    expect(within(failed).getByText("Invitee")).toBeInTheDocument();
    // An email recorded before Lookout kept reasons has none.
    const old = within(screen.getByRole("main")).getByText("erin@contoso.example").closest("td");
    if (!old) throw new Error("no cell for Erin");
    expect(old.textContent).toBe("erin@contoso.example");
  });

  it("is one Administration entry, Email, whose tabs are the Mail connection and Deliveries", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnectionNotConfigured(),
      handlers.deliveries({ deliveries: [] }),
      // The Overview it opens, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/o/contoso");
    const nav = await screen.findByRole("navigation", { name: "Organization" });
    const email = within(nav).getByRole("link", { name: "Email" });
    expect(email).toHaveAttribute("href", "/o/contoso/email");
    expect(within(nav).queryByRole("link", { name: /Mail connection|deliveries/ })).toBeNull();

    await userEvent.click(email);
    expect(await screen.findByRole("heading", { name: "Email", level: 1 })).toBeInTheDocument();
    const tabs = screen.getByRole("navigation", { name: "Email" });
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    const connection = within(tabs).getByRole("link", { name: "Mail connection" });
    const deliveries = within(tabs).getByRole("link", { name: "Deliveries" });
    expect(connection).toHaveAttribute("aria-current", "page");
    expect(deliveries).toHaveAttribute("href", "/o/contoso/email/deliveries");
    expect(
      await screen.findByRole("button", { name: "Set up Mail connection" }),
    ).toBeInTheDocument();
    // The sidebar's Email stays the open page on either tab.
    expect(email).toHaveAttribute("aria-current", "page");

    await userEvent.click(deliveries);
    expect(await screen.findByText("No emails yet")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso/email/deliveries");
    expect(deliveries).toHaveAttribute("aria-current", "page");
    // The tab's own action is in the page's header.
    const header = screen.getByRole("heading", { name: "Email", level: 1 }).closest("header");
    expect(header).toContainElement(screen.getByRole("button", { name: "Refresh" }));
    expect(connection).not.toHaveAttribute("aria-current");
    expect(email).toHaveAttribute("aria-current", "page");
  });

  it.each([
    ["/o/contoso/mail", "/o/contoso/email"],
    ["/o/contoso/deliveries", "/o/contoso/email/deliveries"],
  ])("opens %s, from emails sent before the Email page, as its tab", async (from, to) => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.mailConnectionNotConfigured(),
      handlers.deliveries({ deliveries: [] }),
    );
    renderApp(from);
    expect(await screen.findByRole("heading", { name: "Email", level: 1 })).toBeInTheDocument();
    await waitFor(() => {
      expect(window.location.pathname).toBe(to);
    });
  });

  it("tells someone who isn't an Organization admin so, and asks the API for nothing", async () => {
    const asked: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      http.get("*/api/v1/orgs/:orgSlug/mail-connection", ({ request }) => {
        asked.push(request.url);
        return new HttpResponse(null, { status: 403 });
      }),
      http.get("*/api/v1/orgs/:orgSlug/notification-deliveries", ({ request }) => {
        asked.push(request.url);
        return new HttpResponse(null, { status: 403 });
      }),
    );
    renderApp("/o/fabrikam/email/deliveries");
    expect(await screen.findByRole("heading", { name: "Email", level: 1 })).toBeInTheDocument();
    expect(
      await screen.findByText(
        /Only Organization admins can see how Fabrikam sends.*Ask an Organization admin to change it\./,
      ),
    ).toBeInTheDocument();
    expect(
      within(screen.getByRole("main")).getByRole("link", { name: "Notifications" }),
    ).toHaveAttribute("href", "/o/fabrikam/notifications");
    expect(screen.queryByRole("navigation", { name: "Email" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Refresh" })).toBeNull();
    expect(asked).toEqual([]);
  });
});
