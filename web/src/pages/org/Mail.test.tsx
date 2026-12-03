import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { mailConnectionQuery } from "../../api/queries";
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

/** The Mail connection's form, once it has loaded. */
function theForm() {
  return screen.getByRole("form", { name: "Mail connection" });
}

/** The save bar, which is there only while something isn't saved. */
function bar() {
  return screen.queryByRole("region", { name: "Unsaved changes" });
}

/** The save bar's Save. */
function saveButton() {
  const region = bar();
  if (!region) throw new Error("The save bar isn't showing: change a setting first.");
  return within(region).getByRole("button", { name: "Save" });
}

/** Records every request but a GET, as "PUT /api/v1/…". */
function recordWrites() {
  const sent: string[] = [];
  server.events.on("request:start", ({ request }) => {
    if (request.method !== "GET") sent.push(`${request.method} ${new URL(request.url).pathname}`);
  });
  return sent;
}

/** Answers a save of the Mail connection with status and the API's error. */
function setMailConnectionFails(status: number, code: string, message: string) {
  return http.put("*/api/v1/orgs/:orgSlug/mail-connection", () =>
    HttpResponse.json({ code, message }, { status }),
  );
}

/** Opens the Mail connection, as saved, with every request but a GET recorded. */
async function openSaved() {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.mailConnection(saved),
  );
  const writes = recordWrites();
  const { queryClient } = renderApp("/o/contoso/email");
  const sender = await screen.findByLabelText(/^Sender mailbox/);
  return { writes, sender, queryClient };
}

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

    // An empty form, which says nothing is wrong, and has no Save, until
    // something is typed.
    const tenant = await screen.findByLabelText(/^Tenant ID/);
    expect(theForm()).toHaveTextContent("Not set up");
    expect(bar()).toBeNull();
    expect(tenant).not.toHaveAttribute("aria-invalid");
    await userEvent.type(tenant, saved.tenantId);
    // Then each setting it still needs says so, and Save goes to the first.
    const secret = screen.getByLabelText(/^Client secret/);
    expect(secret).toHaveAccessibleDescription(
      /Enter a client secret of the app registration: a new Mail connection needs one\./,
    );
    await userEvent.click(saveButton());
    const alert = within(bar() ?? theForm()).getByRole("alert");
    expect(alert).toHaveTextContent("3 settings need fixing before this can save.");
    expect(
      within(alert)
        .getAllByRole("link")
        .map((a) => a.textContent),
    ).toEqual(["Client ID", "Sender mailbox", "Client secret"]);
    expect(screen.getByLabelText(/^Client ID/)).toHaveFocus();
    expect(bodies).toEqual([]);

    await userEvent.type(screen.getByLabelText(/^Client ID/), saved.clientId);
    await userEvent.type(screen.getByLabelText(/^Sender mailbox/), saved.senderMailbox);
    expect(secret).toHaveAttribute("type", "password");
    expect(secret).toBeRequired();
    await userEvent.type(secret, "the-client-secret");
    expect(bar()).toHaveTextContent("4 unsaved changes");
    await userEvent.click(saveButton());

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
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 4 changes.");
    });
    expect(theForm()).toHaveTextContent("Set up");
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
    const secret = screen.getByLabelText(/^Client secret/);
    expect(secret).toHaveValue("");
    // A client secret of only spaces is none: no change, and not sent.
    await userEvent.type(secret, "   ");
    expect(secret).toHaveValue("   ");
    expect(bar()).toBeNull();
    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    expect(sender).toHaveAccessibleName("Sender mailbox not saved");
    expect(bar()).toHaveTextContent("1 unsaved change");
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(bodies).toEqual([
        {
          tenantId: saved.tenantId,
          clientId: saved.clientId,
          senderMailbox: "alerts@contoso.example",
        },
      ]);
    });
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 1 change.");
    });
    expect(sender).toHaveValue("alerts@contoso.example");
    expect(sender).toHaveAccessibleName("Sender mailbox");
  });

  it("saves several settings with one Save, as one request, and Discard puts them back, sending nothing", async () => {
    const bodies: unknown[] = [];
    const { writes, sender } = await openSaved();
    server.use(
      handlers.setMailConnection(
        {
          ...saved,
          senderMailbox: "alerts@contoso.example",
          clientId: "33333333-3333-4333-8333-333333333333",
        },
        (request) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => bodies.push(body));
        },
      ),
    );
    const clientId = screen.getByLabelText(/^Client ID/);
    const secret = screen.getByLabelText(/^Client secret/);
    const change = async () => {
      await userEvent.clear(sender);
      await userEvent.type(sender, "alerts@contoso.example");
      await userEvent.clear(clientId);
      await userEvent.type(clientId, "33333333-3333-4333-8333-333333333333");
      await userEvent.type(secret, "a-new-client-secret");
    };

    await change();
    expect(bar()).toHaveTextContent("3 unsaved changes");
    await userEvent.click(within(bar() ?? theForm()).getByRole("button", { name: "Discard" }));
    expect(bar()).toBeNull();
    expect(sender).toHaveValue(saved.senderMailbox);
    expect(clientId).toHaveValue(saved.clientId);
    expect(secret).toHaveValue("");
    expect(within(theForm()).getByRole("status")).toHaveTextContent("Discarded 3 changes.");
    expect(writes).toEqual([]);

    // A space around an ID is no change, as it's trimmed.
    const tenant = screen.getByLabelText(/^Tenant ID/);
    await userEvent.type(tenant, " ");
    expect(tenant).toHaveValue(`${saved.tenantId} `);
    expect(bar()).toBeNull();
    await userEvent.clear(tenant);
    await userEvent.type(tenant, saved.tenantId);

    await change();
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 3 changes.");
    });
    expect(writes).toEqual(["PUT /api/v1/orgs/contoso/mail-connection"]);
    expect(bodies).toEqual([
      {
        tenantId: saved.tenantId,
        clientId: "33333333-3333-4333-8333-333333333333",
        senderMailbox: "alerts@contoso.example",
        clientSecret: "a-new-client-secret",
      },
    ]);
    expect(secret).toHaveValue("");
  });

  it("says a test email goes through what's saved, while the connection has unsaved changes", async () => {
    const { sender } = await openSaved();
    server.use(handlers.setMailConnection({ ...saved, senderMailbox: "alerts@contoso.example" }));
    const testCard = () => screen.getByRole("form", { name: "Send a test email" }).parentElement;
    const line = "Sends through the saved Mail connection, not your unsaved changes.";
    expect(testCard()).not.toHaveTextContent(line);
    const send = screen.getByRole("button", { name: "Send test email" });
    expect(send).not.toHaveAccessibleDescription(line);

    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    expect(testCard()).toHaveTextContent(line);
    expect(send).toHaveAccessibleDescription(line);
    await userEvent.click(within(bar() ?? theForm()).getByRole("button", { name: "Discard" }));
    expect(testCard()).not.toHaveTextContent(line);
    expect(send).not.toHaveAccessibleDescription(line);

    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    expect(testCard()).toHaveTextContent(line);
    await userEvent.click(saveButton());
    await waitFor(() => {
      expect(bar()).toHaveTextContent("Saved 1 change.");
    });
    expect(testCard()).not.toHaveTextContent(line);
  });

  it("keeps the form, its changes and the cards after it when a reload fails", async () => {
    const { sender, queryClient } = await openSaved();
    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    const sendTo = screen.getByLabelText("Send to");
    await userEvent.clear(sendTo);
    await userEvent.type(sendTo, "dana@contoso.example");
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/mail-connection", () =>
        HttpResponse.json(
          { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
          { status: 503 },
        ),
      ),
    );
    await queryClient
      .refetchQueries({ queryKey: mailConnectionQuery("contoso").queryKey })
      .catch(() => undefined);
    expect(await screen.findByText(/couldn’t reach its database/)).toBeInTheDocument();
    expect(sender).toBeInTheDocument();
    expect(sender).toHaveValue("alerts@contoso.example");
    expect(bar()).toHaveTextContent("1 unsaved change");
    expect(screen.getByLabelText("Send to")).toBe(sendTo);
    expect(sendTo).toHaveValue("dana@contoso.example");
    expect(screen.getByText("Client secret rotation")).toBeInTheDocument();
    await userEvent.click(
      within(screen.getByRole("navigation", { name: "Email" })).getByRole("link", {
        name: "Deliveries",
      }),
    );
    expect(screen.getByRole("dialog", { name: "Leave without saving?" })).toBeInTheDocument();
  });

  it("says nothing was saved when the save fails, and keeps every change", async () => {
    const { sender } = await openSaved();
    server.use(
      setMailConnectionFails(503, "internal", "Lookout couldn’t reach its database. Try again."),
    );
    await userEvent.clear(sender);
    await userEvent.type(sender, "alerts@contoso.example");
    await userEvent.click(saveButton());
    expect(await within(theForm()).findByRole("alert")).toHaveTextContent(
      "Nothing was saved.The Mail connection didn’t save: Lookout couldn’t reach its database. Try again.Your changes are still here.",
    );
    expect(sender).toHaveValue("alerts@contoso.example");
    expect(bar()).toHaveTextContent("1 unsaved change");
  });

  it.each([
    [
      400,
      "invalid_sender_mailbox",
      "Enter the shared mailbox's address, such as lookout@contoso.example.",
      "Sender mailbox",
    ],
    [
      409,
      "app_registration_claimed",
      "The Mail connection can't use billing-api, which the Payments Team claims. Release it first.",
      "Client ID",
    ],
    [
      400,
      "invalid_client_secret",
      "Paste the client secret's value, on one line, as Entra showed it when you created it.",
      "Client secret",
    ],
  ])(
    "shows a refusal (%i %s) under its setting, which the bar links to",
    async (status, code, message, label) => {
      const { sender } = await openSaved();
      server.use(setMailConnectionFails(status, code, message));
      await userEvent.clear(sender);
      await userEvent.type(sender, "alerts@contoso.example");
      await userEvent.type(screen.getByLabelText(/^Client secret/), "a-new-client-secret");
      await userEvent.click(saveButton());
      const setting = screen.getByLabelText(new RegExp(`^${label}`));
      await waitFor(() => {
        expect(setting).toHaveAttribute("aria-invalid", "true");
      });
      expect(setting).toHaveAccessibleDescription(new RegExp(message.replace(/[.()]/g, "\\$&")));
      const alert = within(bar() ?? theForm()).getByRole("alert");
      // Said once, under the setting, not again in the bar.
      expect(alert).toHaveTextContent(`1 setting needs fixing before this can save.${label}`);
      expect(within(alert).getByRole("link", { name: label })).toBeVisible();
      expect(setting).toHaveFocus();
      expect(bar()).toHaveTextContent("2 unsaved changes");
    },
  );

  describe("on leaving with changes unsaved", () => {
    const dialog = () => screen.getByRole("dialog", { name: "Leave without saving?" });
    const button = (name: string) => within(dialog()).getByRole("button", { name });

    it("asks on the Email page's other tab: Keep editing stays, Discard changes goes", async () => {
      server.use(handlers.deliveries({ deliveries: [] }));
      const { sender, writes } = await openSaved();
      await userEvent.clear(sender);
      await userEvent.type(sender, "alerts@contoso.example");
      const deliveries = within(screen.getByRole("navigation", { name: "Email" })).getByRole(
        "link",
        { name: "Deliveries" },
      );
      await userEvent.click(deliveries);
      expect(dialog()).toHaveAccessibleDescription(
        "You have 1 unsaved change on the Mail connection. If you leave, they’re discarded.",
      );
      await userEvent.click(button("Keep editing"));
      expect(window.location.pathname).toBe("/o/contoso/email");
      expect(sender).toHaveValue("alerts@contoso.example");

      await userEvent.click(deliveries);
      await userEvent.click(button("Discard changes"));
      expect(await screen.findByText("No emails yet")).toBeInTheDocument();
      expect(window.location.pathname).toBe("/o/contoso/email/deliveries");
      expect(writes).toEqual([]);
    });

    it("asks on Back, and Save and leave saves, then goes", async () => {
      const bodies: unknown[] = [];
      server.use(
        handlers.getMe(testMeWithOrgs),
        handlers.getOrganization(contoso),
        handlers.mailConnection(saved),
        handlers.deliveries({ deliveries: [] }),
        handlers.setMailConnection({ ...saved, senderMailbox: "alerts@contoso.example" }, (r) => {
          void r
            .clone()
            .json()
            .then((body: unknown) => bodies.push(body));
        }),
      );
      renderApp("/o/contoso/email/deliveries");
      await userEvent.click(
        within(await screen.findByRole("navigation", { name: "Email" })).getByRole("link", {
          name: "Mail connection",
        }),
      );
      const sender = await screen.findByLabelText(/^Sender mailbox/);
      await userEvent.clear(sender);
      await userEvent.type(sender, "alerts@contoso.example");
      act(() => {
        window.history.back();
      });
      await waitFor(() => {
        expect(dialog()).toBeInTheDocument();
      });
      await userEvent.click(button("Save and leave"));
      expect(await screen.findByText("No emails yet")).toBeInTheDocument();
      expect(window.location.pathname).toBe("/o/contoso/email/deliveries");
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
    const sentTo = await screen.findByText(/^Sent to avery@contoso\.example/);
    expect(sentTo.closest('[role="status"]')).not.toBeNull();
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
          {
            ...sentDelivery,
            id: "d1d1d1d1-0000-4000-8000-000000000004",
            eventKind: "check_failing",
            recipient: "lookout-admins@contoso.example",
            reason: "organization_admin_address",
            subject: "Failing: Contoso Mail",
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
    // One of Organization admin email's extra addresses.
    const list = (await screen.findByText("lookout-admins@contoso.example")).closest("tr");
    if (!list) throw new Error("no row for the extra address");
    expect(within(list).getByText("Organization admin extra address")).toBeInTheDocument();
    // An email recorded before Lookout kept reasons has none.
    const old = within(screen.getByRole("main")).getByText("erin@contoso.example").closest("td");
    if (!old) throw new Error("no cell for Erin");
    expect(old.textContent).toBe("erin@contoso.example");
  });

  it("pages the emails, 25 at a time, newest first, counting them all", async () => {
    const asked: URLSearchParams[] = [];
    const many = Array.from({ length: 30 }, (_, i) => ({
      ...sentDelivery,
      id: `d1d1d1d1-0000-4000-8000-${String(i + 10).padStart(12, "0")}`,
      recipient: `person${String(i + 1).padStart(2, "0")}@contoso.example`,
    }));
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.deliveries({ deliveries: many }, (r) => asked.push(new URL(r.url).searchParams)),
    );
    renderApp("/o/contoso/email/deliveries");
    expect(await screen.findByText("person01@contoso.example")).toBeInTheDocument();
    const main = within(screen.getByRole("main"));
    await waitFor(() => {
      expect(main.getAllByRole("status")[0]).toHaveTextContent(/^30 emails$/);
    });
    const table = main.getByRole("table", { name: "Email deliveries" });
    expect(within(table).getAllByRole("row").slice(1)).toHaveLength(25);
    expect(main.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 30");
    expect(asked[0]?.toString()).toBe("limit=25");

    await userEvent.click(main.getByRole("button", { name: "Show 5 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("row").slice(1)).toHaveLength(30);
    });
    expect(main.getByText(/^Showing/)).toHaveTextContent("Showing all 30");
    expect(asked.some((p) => p.get("cursor") === "at25")).toBe(true);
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
    expect(await screen.findByRole("form", { name: "Mail connection" })).toHaveTextContent(
      "Not set up",
    );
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
