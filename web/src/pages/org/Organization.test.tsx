import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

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
    expect(screen.queryByRole("link", { name: "Invitations" })).not.toBeInTheDocument();
  });

  // The member directory is for Organization admins (ADR-0012). Avery is a
  // plain member of Fabrikam: the pages explain instead of asking for it,
  // and any request without a handler fails the test.
  it.each([
    ["/o/fabrikam/members", "Members"],
    ["/o/fabrikam/members/d0d0d0d0-0000-4000-8000-000000000001", "Member"],
  ])(
    "tells a member who isn't an Organization admin that %s is for admins",
    async (path, title) => {
      server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
      renderApp(path);
      expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
      expect(
        screen.getByText(/^Only Organization admins can see the Organization’s members\./),
      ).toBeInTheDocument();
      expect(
        screen
          .getByRole("navigation", { name: "Organization" })
          .querySelector('a[href$="/members"]'),
      ).toBeNull();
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
      handlers.invitations({ invitations: [] }),
      handlers.createInvitation(
        {
          id: "e0e0e0e0-0000-4000-8000-000000000001",
          email: "dana@fabrikam.example",
          status: "pending",
          invitedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
          createdAt: "2026-11-15T12:00:00Z",
          sentAt: "2026-11-15T12:00:00Z",
          expiresAt: "2026-11-29T12:00:00Z",
          respondedAt: null,
        },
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
    renderApp("/o/contoso/invitations");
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
