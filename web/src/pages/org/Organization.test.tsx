import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER, type Invitation } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

/** Avery's Invitation number n, to email. */
function invitation(n: number, email: string, status: Invitation["status"]): Invitation {
  return {
    id: `e0e0e0e0-0000-4000-8000-${String(n).padStart(12, "0")}`,
    email,
    status,
    invitedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
    createdAt: "2026-11-15T12:00:00Z",
    sentAt: "2026-11-15T12:00:00Z",
    expiresAt: "2026-11-29T12:00:00Z",
    respondedAt: status === "pending" ? null : "2026-11-16T12:00:00Z",
  };
}

const members = {
  members: [
    {
      account: {
        id: testMeWithOrgs.account.id,
        displayName: "Avery Operator",
        email: "avery@contoso.example",
        username: "avery@contoso.example",
      },
      role: "admin" as const,
      joinedAt: "2026-11-01T09:00:00Z",
      lastSignInAt: "2026-11-15T12:00:00Z",
    },
    {
      account: {
        id: "d0d0d0d0-0000-4000-8000-000000000001",
        displayName: "Dana Invitee",
        email: "dana@fabrikam.example",
        username: null,
      },
      role: "member" as const,
      joinedAt: "2026-11-02T09:00:00Z",
      lastSignInAt: "2026-11-14T08:30:00Z",
    },
  ],
};

describe("Organizations", () => {
  it("sends the home page to the Default Organization", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      // The Overview it opens, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/");
    expect(await screen.findByRole("heading", { name: "Contoso" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso");
  });

  it("switches Organization from the shell", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      // The Overview it switches to, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/o/contoso/members");
    const switcher = await screen.findByRole("button", {
      name: "Contoso, Organization admin. Switch Organization",
    });
    await userEvent.click(switcher);
    const menu = await screen.findByRole("menu", { name: "Organizations" });
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((o) => o.textContent),
    ).toEqual(["Contoso Default", "Fabrikam"]);
    expect(within(menu).getByRole("menuitem", { name: "Contoso Default" })).toHaveAttribute(
      "aria-current",
      "true",
    );

    server.use(handlers.getOrganization(fabrikam));
    await userEvent.click(within(menu).getByRole("menuitem", { name: "Fabrikam" }));
    expect(await screen.findByRole("heading", { name: "Fabrikam" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/fabrikam");
    expect(
      screen.getByRole("button", { name: "Fabrikam, Member. Switch Organization" }),
    ).toHaveFocus();
    // Fabrikam's members don't get the admin pages.
    expect(screen.queryByRole("link", { name: "Members" })).not.toBeInTheDocument();
  });

  // The member directory and the Invitations are for Organization admins
  // (ADR-0012). Avery is a plain member of Fabrikam: the pages explain
  // instead of asking for them.
  it.each([
    ["/o/fabrikam/members", "Members"],
    ["/o/fabrikam/members?tab=invitations", "Members"],
    ["/o/fabrikam/invitations", "Members"],
    ["/o/fabrikam/members/d0d0d0d0-0000-4000-8000-000000000001", "Member"],
  ])(
    "tells a member who isn't an Organization admin that %s is for admins",
    async (path, title) => {
      const asked: string[] = [];
      server.use(
        handlers.getMe(testMeWithOrgs),
        handlers.getOrganization(fabrikam),
        // Each would answer 403; the pages mustn't ask.
        ...[
          "*/api/v1/orgs/fabrikam/members",
          "*/api/v1/orgs/fabrikam/members/:accountId",
          "*/api/v1/orgs/fabrikam/invitations",
        ].map((path) =>
          http.get(path, ({ request }) => {
            asked.push(new URL(request.url).pathname);
            return HttpResponse.json(
              { code: "forbidden", message: "Your role doesn’t allow this." },
              { status: 403 },
            );
          }),
        ),
      );
      renderApp(path);
      expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
      expect(
        screen.getByText(
          /^Only Organization admins can see the Organization’s members and Invitations\. Ask an Organization admin to invite someone\./,
        ),
      ).toBeInTheDocument();
      expect(screen.queryByRole("tab")).not.toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Invite" })).not.toBeInTheDocument();
      expect(
        screen
          .getByRole("navigation", { name: "Organization" })
          .querySelector('a[href$="/members"]'),
      ).toBeNull();
      expect(asked).toEqual([]);
    },
  );

  it("says when an Organization isn't one of yours", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganizationNotFound());
    renderApp("/o/someone-elses");
    expect(
      await screen.findByRole("heading", { name: "Organization not found" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("that you're a member of");
  });

  it("shows members with their last sign-in, and explains a refused change", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      handlers.setMemberRoleConflict(
        "An Organization must keep at least one Organization admin. Promote another member to Organization admin first.",
      ),
    );
    renderApp("/o/contoso/members");
    const dana = await screen.findByRole("row", { name: /Dana Invitee/ });
    expect(within(dana).getByText("Member")).toBeInTheDocument();
    expect(within(dana).getByRole("time")).toHaveAttribute("datetime", "2026-11-14T08:30:00Z");

    await userEvent.click(screen.getByRole("button", { name: "Make member: Avery Operator" }));
    // It asks first, and says why it was refused in the dialog.
    const dialog = screen.getByRole("dialog", { name: "Make yourself a member?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Make yourself a member" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "must keep at least one Organization admin",
    );
  });

  it("sends an Invitation with the CSRF token", async () => {
    const sent: { csrf: string | null; body: unknown; slug: string | undefined }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
      handlers.createInvitation(
        invitation(1, "dana@fabrikam.example", "pending"),
        (request, params) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => {
              sent.push({ csrf: request.headers.get(CSRF_HEADER), body, slug: params.orgSlug });
            });
        },
      ),
    );
    // The Invitations page is now the Members page's Invitations tab.
    renderApp("/o/contoso/invitations");
    expect(await screen.findByRole("tab", { name: /^Invitations/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(window.location.pathname).toBe("/o/contoso/members");
    expect(window.location.search).toBe("?tab=invitations");
    await userEvent.click(await screen.findByRole("button", { name: "Invite" }));
    expect(
      screen.getByText(/emails them an Invitation to this Organization, which they accept/),
    ).toBeInTheDocument();
    await userEvent.type(
      await screen.findByRole("textbox", { name: "Email address" }),
      "dana@fabrikam.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          csrf: testMeWithOrgs.csrfToken,
          body: { email: "dana@fabrikam.example" },
          slug: "contoso",
        },
      ]);
    });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });
});

describe("the Members page", () => {
  it("says in the Remove dialog how to replace a last Team owner", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations({ invitations: [] }),
    );
    renderApp("/o/contoso/members");
    const name = members.members[1]?.account.displayName ?? "";
    await userEvent.click(await screen.findByRole("button", { name: `More actions for ${name}` }));
    await userEvent.click(await screen.findByRole("menuitem", { name: "Remove" }));
    expect(
      await screen.findByRole("dialog", { name: `Remove ${name}?` }),
    ).toHaveAccessibleDescription(
      /If they’re the last Team owner of one, open them from the list instead, to choose who replaces them\.$/,
    );
  });

  const invitations = {
    invitations: [
      invitation(1, "blake@contoso.example", "pending"),
      invitation(2, "casey@contoso.example", "pending"),
      invitation(3, "dana@fabrikam.example", "accepted"),
    ],
  };

  it("has Members and Invitations tabs, with counts, and Invite on both", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members");
    const membersTab = await screen.findByRole("tab", { name: "Members, 2" });
    expect(membersTab).toHaveAttribute("aria-selected", "true");
    // The Invitations tab counts the pending ones.
    const invitationsTab = await screen.findByRole("tab", { name: "Invitations, 2 pending" });
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Members" })).toBeInTheDocument();

    await userEvent.click(invitationsTab);
    expect(invitationsTab).toHaveAttribute("aria-selected", "true");
    expect(window.location.search).toBe("?tab=invitations");
    expect(screen.getByRole("table", { name: "Invitations" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();

    // Members, the default, leaves the URL without a tab.
    await userEvent.keyboard("{ArrowLeft}");
    expect(membersTab).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    expect(membersTab).toHaveAttribute("aria-selected", "true");
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("narrows the members to those whose name, email or username matches the search", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members");
    const table = await screen.findByRole("table", { name: "Members" });
    expect(await screen.findByRole("status")).toHaveTextContent(/^2 members$/);
    const search = screen.getByRole("searchbox", { name: "Search members" });

    // By email, ignoring case.
    await userEvent.type(search, "FABRIKAM");
    expect(
      within(table)
        .getAllByRole("row")
        .slice(1)
        .map((r) => r.textContent),
    ).toEqual([expect.stringContaining("Dana Invitee")]);
    expect(screen.getByRole("status")).toHaveTextContent(/^1 of 2 members · “FABRIKAM”$/);

    // By name.
    await userEvent.clear(search);
    await userEvent.type(search, "avery op");
    expect(within(table).getByRole("row", { name: /Avery Operator/ })).toBeInTheDocument();
    expect(within(table).queryByRole("row", { name: /Dana Invitee/ })).not.toBeInTheDocument();

    await userEvent.clear(search);
    await userEvent.type(search, "nobody");
    expect(screen.getByRole("status")).toHaveTextContent(/^0 of 2 members · “nobody”$/);
    expect(screen.getByText("No members match")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(search).toHaveValue("");
    // Its button goes with the message, so focus goes back to the box.
    expect(search).toHaveFocus();
    expect(within(screen.getByRole("table", { name: "Members" })).getAllByRole("row")).toHaveLength(
      3,
    );
  });

  it("resends and revokes open Invitations from the Invitations tab", async () => {
    const resent: (string | undefined)[] = [];
    const revoked: (string | undefined)[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      handlers.invitations(invitations),
      handlers.resendInvitation(invitation(1, "blake@contoso.example", "pending"), (_, p) => {
        resent.push(p.invitationId);
      }),
      handlers.revokeInvitation(invitation(2, "casey@contoso.example", "revoked"), (_, p) => {
        revoked.push(p.invitationId);
      }),
    );
    renderApp("/o/contoso/members?tab=invitations");
    const blake = await screen.findByRole("row", { name: /blake@contoso\.example/ });
    const table = screen.getByRole("table", { name: "Invitations" });
    expect(blake).toHaveTextContent("Pending");
    // An accepted Invitation has nothing left to do.
    const dana = within(table).getByRole("row", { name: /dana@fabrikam\.example/ });
    expect(dana).toHaveTextContent("Accepted");
    expect(within(dana).queryByRole("button")).not.toBeInTheDocument();

    await userEvent.click(
      within(blake).getByRole("button", { name: "Resend the Invitation to blake@contoso.example" }),
    );
    await waitFor(() => {
      expect(resent).toEqual([invitations.invitations[0]?.id]);
    });

    const casey = within(table).getByRole("row", { name: /casey@contoso\.example/ });
    await userEvent.click(within(casey).getByRole("button", { name: "Revoke" }));
    const dialog = await screen.findByRole("dialog");
    expect(revoked).toEqual([]);
    await userEvent.click(
      within(dialog).getByRole("button", {
        name: "Revoke the Invitation to casey@contoso.example",
      }),
    );
    await waitFor(() => {
      expect(revoked).toEqual([invitations.invitations[1]?.id]);
    });
  });

  it("reloads a tab's list when the tab is opened again", async () => {
    let accepted = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/contoso/members", () =>
        HttpResponse.json({
          members: accepted ? members.members : members.members.slice(0, 1),
        }),
      ),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members?tab=invitations");
    expect(await screen.findByRole("tab", { name: "Members, 1" })).toBeInTheDocument();

    // Dana accepts her Invitation while the page is open.
    accepted = true;
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    expect(await screen.findByRole("row", { name: /Dana Invitee/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "Members, 2" })).toBeInTheDocument();
  });

  it("opens the Invitations tab once an Invitation is sent from the Members tab", async () => {
    let sent = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
      http.get("*/api/v1/orgs/contoso/invitations", () =>
        HttpResponse.json({
          invitations: sent ? [invitation(4, "erin@contoso.example", "pending")] : [],
        }),
      ),
      handlers.createInvitation(invitation(4, "erin@contoso.example", "pending"), () => {
        sent = true;
      }),
    );
    renderApp("/o/contoso/members");
    expect(await screen.findByRole("tab", { name: "Members, 2" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    const entries = window.history.length;
    await userEvent.click(screen.getByRole("button", { name: "Invite" }));
    await userEvent.type(
      await screen.findByRole("textbox", { name: "Email address" }),
      "erin@contoso.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    expect(await screen.findByRole("tab", { name: "Invitations, 1 pending" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // The page opened the tab by itself, so it changed the entry it's on.
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=invitations");
    });
    expect(window.history.length).toBe(entries);
    expect(await screen.findByRole("row", { name: /erin@contoso\.example/ })).toHaveTextContent(
      "Pending",
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});

// Changing someone's Organization role is an action, not a setting: it asks
// first in a dialog, sends nothing until its verb is pressed, and says it's
// done in a toast (#388, D11).
describe("An Organization role change", () => {
  const dana = {
    account: {
      id: "d0d0d0d0-0000-4000-8000-000000000001",
      displayName: "Dana Invitee",
      email: "dana@fabrikam.example",
      username: null,
    },
    role: "member" as const,
    joinedAt: "2026-11-02T09:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
  const withDana = (role: "admin" | "member") => ({
    members: [
      ...members.members.filter((m) => m.account.id !== dana.account.id),
      { ...dana, role },
    ],
  });

  /**
   * Opens the Members page with Dana in role, recording each role PUT's
   * body. The PUT answers with what fail says, or else 200, after a short
   * wait, so a second press of the verb would land while the first is out.
   */
  function openMembers(role: "admin" | "member", fail?: string) {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(withDana(role)),
      handlers.invitations({ invitations: [] }),
      http.put("*/api/v1/orgs/:orgSlug/members/:accountId/role", async ({ request }) => {
        const body = (await request.json()) as { role: "admin" | "member" };
        sent.push(body);
        await new Promise((resolve) => setTimeout(resolve, 50));
        if (fail !== undefined) {
          return HttpResponse.json({ code: "conflict", message: fail }, { status: 409 });
        }
        return HttpResponse.json({ ...dana, role: body.role });
      }),
    );
    renderApp("/o/contoso/members");
    return sent;
  }

  /** The toasts, once one says something. */
  async function toasts() {
    const region = await screen.findByRole("region", { name: "Notifications" });
    await waitFor(() => {
      expect(region).not.toBeEmptyDOMElement();
    });
    return region;
  }

  /** Long enough for a request that was sent to have arrived. */
  const settle = () => new Promise((resolve) => setTimeout(resolve, 200));

  it("asks before making someone an Organization admin, and Cancel or Escape sends nothing", async () => {
    const sent = openMembers("member");
    const button = await screen.findByRole("button", {
      name: "Make Organization admin: Dana Invitee",
    });

    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", {
      name: "Make Dana Invitee an Organization admin?",
    });
    expect(dialog).toHaveAccessibleDescription(
      "As an Organization admin, Dana Invitee can manage this Organization’s members, Entra tenants, Key Vaults, defaults and mail configuration, and act as a Team owner of any of its Teams.",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(button).toHaveFocus();

    await userEvent.click(button);
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(button).toHaveFocus();

    await settle();
    expect(sent).toEqual([]);
    expect(screen.getByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it.each([
    {
      change: "makes someone an Organization admin",
      from: "member",
      to: "admin",
      trigger: "Make Organization admin: Dana Invitee",
      verb: "Make Dana Invitee an Organization admin",
      description: null,
      then: "Make member: Dana Invitee",
      toast: ["Made Dana Invitee an Organization admin."],
    },
    {
      change: "makes an Organization admin a member",
      from: "admin",
      to: "member",
      trigger: "Make member: Dana Invitee",
      verb: "Make Dana Invitee a member",
      description:
        "Dana Invitee stays a member of this Organization and keeps their Team roles, but is no longer an Organization admin: they can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams they don’t own.",
      then: "Make Organization admin: Dana Invitee",
      toast: ["Dana Invitee is no longer an Organization admin."],
    },
  ] as const)(
    "$change with one request once it's confirmed, and says so",
    async ({ from, to, trigger, verb, description, then, toast }) => {
      const sent = openMembers(from);
      await userEvent.click(await screen.findByRole("button", { name: trigger }));
      const dialog = screen.getByRole("dialog", { name: `${verb}?` });
      if (description !== null) expect(dialog).toHaveAccessibleDescription(description);
      expect(sent).toEqual([]);
      // What the page reloads once it's done.
      server.use(handlers.members(withDana(to)));
      // A second press, while the first is out, sends nothing more.
      await userEvent.dblClick(within(dialog).getByRole("button", { name: verb }));
      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      const region = await toasts();
      for (const line of toast) expect(region).toHaveTextContent(line);
      // Focus goes back to the row's button, which now does the opposite.
      expect(await screen.findByRole("button", { name: then })).toHaveFocus();
      await settle();
      expect(sent).toEqual([{ role: to }]);
    },
  );

  it("shows a failure in the dialog, which stays open, with no toast", async () => {
    const sent = openMembers("member", "Dana Invitee left the Organization. Reload the page.");
    await userEvent.click(
      await screen.findByRole("button", { name: "Make Organization admin: Dana Invitee" }),
    );
    const dialog = screen.getByRole("dialog");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Make Dana Invitee an Organization admin" }),
    );
    // Escape while it's being sent leaves the dialog, to say how it ends.
    await userEvent.keyboard("{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Dana Invitee left the Organization. Reload the page.",
    );
    expect(dialog).toBeInTheDocument();
    await settle();
    expect(sent).toEqual([{ role: "admin" }]);
    expect(screen.getByRole("region", { name: "Notifications" })).toBeEmptyDOMElement();
  });

  it("asks before making yourself a member, says you can't undo it, then goes to the page's title", async () => {
    const sent = openMembers("member");
    const button = await screen.findByRole("button", { name: "Make member: Avery Operator" });
    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", { name: "Make yourself a member?" });
    expect(dialog).toHaveAccessibleDescription(
      "You’ll stay a member of this Organization and keep your Team roles, but you’ll no longer be an Organization admin: you can’t manage its members, Entra tenants, Key Vaults, defaults or mail configuration, or act as a Team owner of Teams you don’t own, and you’ll no longer see this page. Another Organization admin can make you one again.",
    );
    expect(sent).toEqual([]);
    // Once you're a member, the page is for Organization admins only.
    server.use(handlers.getOrganization({ ...contoso, role: "member" }));
    await userEvent.click(within(dialog).getByRole("button", { name: "Make yourself a member" }));
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(await toasts()).toHaveTextContent("You’re no longer an Organization admin.");
    await waitFor(() => {
      expect(screen.getByRole("heading", { level: 1, name: "Members" })).toHaveFocus();
    });
    await settle();
    expect(sent).toEqual([{ role: "member" }]);
  });
});
