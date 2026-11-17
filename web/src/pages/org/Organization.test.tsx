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
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    renderApp("/");
    expect(await screen.findByRole("heading", { name: "Contoso" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso");
  });

  it("switches Organization from the shell", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(members),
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
    ).toEqual(["Contoso", "Fabrikam"]);
    expect(within(menu).getByRole("menuitem", { name: "Contoso" })).toHaveAttribute(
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
          /^Only Organization admins can see the Organization’s members and Invitations\./,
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

  it("shows an overview of the Organization's app registrations and Claim requests", async () => {
    const counted: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.claimRequests([]),
      http.get("*/api/v1/orgs/contoso/app-registrations", ({ request }) => {
        const query = new URL(request.url).searchParams;
        counted.push(query.toString());
        const total = query.has("managed") ? 3 : query.has("expiringWithinDays") ? 2 : 1250;
        return HttpResponse.json({ appRegistrations: [], nextCursor: null, total });
      }),
    );
    renderApp("/o/contoso");
    expect(await screen.findByRole("heading", { level: 1, name: "Contoso" })).toBeInTheDocument();
    const main = screen.getByRole("main");

    const all = within(main).getByRole("link", { name: /^App registrations/ });
    await waitFor(() => {
      expect(all).toHaveTextContent((1250).toLocaleString());
    });
    expect(all).toHaveAttribute("href", "/o/contoso/app-registrations");
    const unmanaged = within(main).getByRole("link", { name: /^Unmanaged/ });
    expect(unmanaged).toHaveTextContent("3");
    expect(unmanaged).toHaveAttribute("href", "/o/contoso/app-registrations?managed=false");
    const expiring = within(main).getByRole("link", { name: /^Expiring within 30 days/ });
    expect(expiring).toHaveTextContent("2");
    expect(expiring).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?expiringWithinDays=30&sort=nextExpiry",
    );
    const requests = within(main).getByRole("link", { name: /^Pending Claim requests/ });
    expect(requests).toHaveTextContent("0");
    expect(requests).toHaveAttribute("href", "/o/contoso/requests");
    expect(counted.every((q) => q.includes("limit=1"))).toBe(true);
  });

  it("shows a member the pending Claim requests without a link to Requests", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.claimRequests([]),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    );
    renderApp("/o/fabrikam");
    expect(await screen.findByRole("heading", { level: 1, name: "Fabrikam" })).toBeInTheDocument();
    const main = screen.getByRole("main");
    expect(within(main).getByText("Pending Claim requests")).toBeInTheDocument();
    expect(
      within(main).queryByRole("link", { name: /^Pending Claim requests/ }),
    ).not.toBeInTheDocument();
  });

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
    expect(await screen.findByRole("alert")).toHaveTextContent(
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
    expect(
      screen.getByText(/emails the Invitation through this Organization’s Mail connection/),
    ).toBeInTheDocument();
  });
});

describe("the Members page", () => {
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
    const membersTab = await screen.findByRole("tab", { name: /^Members, ?2$/ });
    expect(membersTab).toHaveAttribute("aria-selected", "true");
    // The Invitations tab counts the pending ones.
    const invitationsTab = await screen.findByRole("tab", { name: /^Invitations, ?2$/ });
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();
    expect(screen.getByRole("table", { name: "Members" })).toBeInTheDocument();

    await userEvent.click(invitationsTab);
    expect(invitationsTab).toHaveAttribute("aria-selected", "true");
    expect(window.location.search).toBe("?tab=invitations");
    expect(screen.getByRole("table", { name: "Invitations" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Invite" })).toBeInTheDocument();

    // Members, the default, leaves the URL without a tab.
    await userEvent.keyboard("{ArrowLeft}");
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
    expect(await screen.findByRole("status")).toHaveTextContent("2 members.");
    const search = screen.getByRole("searchbox", { name: "Search members" });

    // By email, ignoring case.
    await userEvent.type(search, "FABRIKAM");
    expect(
      within(table)
        .getAllByRole("row")
        .slice(1)
        .map((r) => r.textContent),
    ).toEqual([expect.stringContaining("Dana Invitee")]);
    expect(screen.getByRole("status")).toHaveTextContent("1 of 2 members matches “FABRIKAM”.");

    // By name.
    await userEvent.clear(search);
    await userEvent.type(search, "avery op");
    expect(within(table).getByRole("row", { name: /Avery Operator/ })).toBeInTheDocument();
    expect(within(table).queryByRole("row", { name: /Dana Invitee/ })).not.toBeInTheDocument();

    await userEvent.clear(search);
    await userEvent.type(search, "nobody");
    expect(screen.getByRole("status")).toHaveTextContent("0 of 2 members match “nobody”.");
    expect(screen.getByText("No members match")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Clear search" }));
    expect(search).toHaveValue("");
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
    expect(await screen.findByRole("tab", { name: /^Members, ?1$/ })).toBeInTheDocument();

    // Dana accepts her Invitation while the page is open.
    accepted = true;
    await userEvent.click(screen.getByRole("tab", { name: /^Members/ }));
    expect(await screen.findByRole("row", { name: /Dana Invitee/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /^Members, ?2$/ })).toBeInTheDocument();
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
    expect(await screen.findByRole("tab", { name: /^Members, ?2$/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await userEvent.click(screen.getByRole("button", { name: "Invite" }));
    await userEvent.type(
      await screen.findByRole("textbox", { name: "Email address" }),
      "erin@contoso.example",
    );
    await userEvent.click(screen.getByRole("button", { name: "Send Invitation" }));
    expect(await screen.findByRole("tab", { name: /^Invitations, ?1$/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(await screen.findByRole("row", { name: /erin@contoso\.example/ })).toHaveTextContent(
      "Pending",
    );
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
});
