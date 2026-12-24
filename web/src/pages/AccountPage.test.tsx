import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../api/client";
import { contoso, fabrikam, handlers, testMe, testMeWithOrgs } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

// A third Organization, so one Make default can wait while another works.
const northwind = {
  id: "c0c0c0c0-0000-4000-8000-000000000003",
  slug: "northwind",
  name: "Northwind",
  role: "member" as const,
};

describe("AccountPage", () => {
  it("lists pending Invitations, and accepting one opens the Organization", async () => {
    const accepted: { id: string | undefined; csrf: string | null }[] = [];
    server.use(
      handlers.getMe(),
      handlers.myInvitations({
        invitations: [
          {
            id: "e0e0e0e0-0000-4000-8000-000000000001",
            email: "avery@contoso.example",
            organization: { slug: "contoso", name: "Contoso" },
            role: "admin",
            invitedBy: { id: "d0d0d0d0-0000-4000-8000-000000000001", displayName: "Dana Admin" },
            createdAt: "2026-11-15T12:00:00Z",
            expiresAt: "2026-11-29T12:00:00Z",
          },
        ],
      }),
      handlers.acceptInvitation(contoso, (request, params) => {
        accepted.push({ id: params.invitationId, csrf: request.headers.get(CSRF_HEADER) });
        // After accepting, the Account is a member.
        server.use(
          handlers.getMe(testMeWithOrgs),
          handlers.myInvitations(),
          handlers.getOrganization(contoso),
          // The Overview it opens, with nothing in it.
          handlers.teams({ teams: [] }),
          handlers.emptySummary(),
        );
      }),
    );
    renderApp("/account");
    const invitations = await screen.findByRole("table", { name: "Pending Invitations" });
    expect(screen.getByText("1 Invitation is waiting for you.")).toBeInTheDocument();
    expect(screen.getByText(/^Contoso invited avery@contoso\.example on/)).toBeInTheDocument();
    const row = within(invitations).getByRole("row", { name: /^Contoso/ });
    expect(row).toHaveTextContent("Dana Admin");
    // They know what accepting makes them before they do.
    expect(within(row).getByText("Organization admin")).toBeInTheDocument();
    // It waits on a decision, so it comes before everything else.
    expect(
      invitations.compareDocumentPosition(screen.getByRole("region", { name: "Appearance" })) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(screen.getByText(/aren’t a member of any Organization yet/)).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Accept the Invitation to Contoso" }));
    expect(await screen.findByRole("heading", { name: "Contoso" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso");
    expect(accepted).toEqual([
      { id: "e0e0e0e0-0000-4000-8000-000000000001", csrf: testMe.csrfToken },
    ]);
  });

  it("has an Appearance card first, with the theme and the colour scheme", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    renderApp("/account");
    const card = await screen.findByRole("region", { name: "Appearance" });
    expect(screen.getAllByRole("region")[0]).toBe(card);
    expect(within(card).getByRole("group", { name: "Theme" })).toBeInTheDocument();
    const schemes = within(card).getByRole("radiogroup", { name: "Colour scheme" });

    await userEvent.click(within(schemes).getByRole("radio", { name: "Evergreen" }));
    expect(document.documentElement.dataset.palette).toBe("evergreen");
    // The sidebar's mark follows it.
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(within(nav).getByTestId("brand-mark")).toHaveAttribute("data-palette-mark", "evergreen");

    await userEvent.click(within(schemes).getByRole("radio", { name: "Tidewater Default" }));
    expect(document.documentElement.dataset.palette).toBeUndefined();
  });

  it("makes another Organization the default from the Your Organizations table", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.myTeams(),
      handlers.setDefaultOrganization((request) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => sent.push(body));
        server.use(handlers.getMe({ ...testMeWithOrgs, defaultOrganizationSlug: "fabrikam" }));
      }),
    );
    renderApp("/account");
    const table = await screen.findByRole("table", { name: "Your Organizations" });
    expect(screen.getByRole("status")).toHaveTextContent("2 Organizations");
    // The select it replaces is gone.
    expect(screen.queryByRole("combobox", { name: "Default Organization" })).toBeNull();
    const row = (name: string) => within(table).getByRole("row", { name: new RegExp(`^${name}`) });
    expect(row("Contoso")).toHaveTextContent("Default");
    expect(row("Contoso")).toHaveTextContent("Where you land after signing in");
    expect(within(row("Contoso")).queryByRole("button")).toBeNull();
    expect(row("Fabrikam")).not.toHaveTextContent("Default");

    await userEvent.click(
      within(row("Fabrikam")).getByRole("button", { name: "Make default: Fabrikam" }),
    );
    expect(
      await screen.findByText("Fabrikam is now your Default Organization."),
    ).toBeInTheDocument();
    expect(sent).toEqual([{ slug: "fabrikam" }]);
    expect(row("Fabrikam")).toHaveTextContent("Default");
    expect(within(row("Fabrikam")).queryByRole("button")).toBeNull();
    expect(
      within(row("Contoso")).getByRole("button", { name: "Make default: Contoso" }),
    ).toBeInTheDocument();
    // Its button has gone, so focus is on its name.
    expect(within(row("Fabrikam")).getByRole("link", { name: "Fabrikam" })).toHaveFocus();
  });

  it("says why it couldn't make an Organization the default, with focus left on its button", async () => {
    let release = () => {};
    const released = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      handlers.getMe({ ...testMeWithOrgs, organizations: [contoso, fabrikam, northwind] }),
      handlers.myInvitations(),
      handlers.myTeams(),
      http.put("*/api/v1/me/default-organization", async () => {
        await released;
        return HttpResponse.json(
          { code: "not_found", message: "You aren't a member of that Organization." },
          { status: 404 },
        );
      }),
    );
    renderApp("/account");
    const button = await screen.findByRole("button", { name: "Make default: Fabrikam" });
    await userEvent.click(button);
    // While it works, the pressed button keeps focus, and the others wait.
    await waitFor(() => {
      expect(button).toHaveAttribute("aria-busy", "true");
    });
    expect(button).toHaveAttribute("aria-disabled", "true");
    expect(button).toHaveTextContent("Making default…");
    expect(button).toHaveFocus();
    expect(screen.getByRole("button", { name: "Make default: Northwind" })).toBeDisabled();

    release();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "aren't a member of that Organization",
    );
    expect(button).not.toHaveAttribute("aria-busy");
    expect(button).toHaveFocus();
    expect(screen.getByRole("button", { name: "Make default: Northwind" })).toBeEnabled();
  });

  it("shows a failed Make default even while the Teams can't load", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      http.get("*/api/v1/me/teams", () =>
        HttpResponse.json(
          { code: "bad_request", message: "Lookout couldn't list your Teams." },
          { status: 400 },
        ),
      ),
      http.put("*/api/v1/me/default-organization", () =>
        HttpResponse.json(
          { code: "not_found", message: "You aren't a member of that Organization." },
          { status: 404 },
        ),
      ),
    );
    renderApp("/account");
    expect(await screen.findByText(/couldn't list your Teams/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Make default: Fabrikam" }));
    expect(await screen.findByText(/aren't a member of that Organization/)).toBeInTheDocument();
    expect(screen.getByText(/couldn't list your Teams/)).toBeInTheDocument();
  });

  it("shows each Organization role, Platform operator in the header, and the Teams owned in each", async () => {
    let asked = 0;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.myTeams(
        {
          teams: [
            {
              organizationSlug: "contoso",
              team: { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" },
              role: "owner",
            },
            {
              organizationSlug: "fabrikam",
              team: { id: "7e7e7e7e-0000-4000-8000-000000000002", name: "Operations" },
              role: "member",
            },
          ],
        },
        () => {
          asked++;
        },
      ),
    );
    renderApp("/account");
    const header = (
      await screen.findByRole("heading", { level: 1, name: "Avery Operator" })
    ).closest("header");
    if (!header) throw new Error("no page header");
    expect(header).toHaveTextContent("Platform operator");
    expect(header).toHaveTextContent("avery@contoso.example");

    const table = screen.getByRole("table", { name: "Your Organizations" });
    const contosoRow = within(table).getByRole("row", { name: /^Contoso/ });
    const fabrikamRow = within(table).getByRole("row", { name: /^Fabrikam/ });
    expect(contosoRow).toHaveTextContent("Organization admin");
    expect(fabrikamRow).toHaveTextContent("Member");
    expect(within(contosoRow).getByRole("link", { name: "Contoso" })).toHaveAttribute(
      "href",
      "/o/contoso",
    );
    expect(await within(contosoRow).findByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      "/o/contoso/teams/7e7e7e7e-0000-4000-8000-000000000001",
    );
    expect(contosoRow).toHaveTextContent("Team owner of Payments");
    // Only the Teams they own: the Teams page lists the rest.
    expect(fabrikamRow).not.toHaveTextContent("Operations");
    // One request for every Organization's Teams.
    expect(asked).toBe(1);
  });

  it("says when it can't load the Account's Teams", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      http.get("*/api/v1/me/teams", () =>
        HttpResponse.json(
          { code: "bad_request", message: "Lookout couldn't list your Teams." },
          { status: 400 },
        ),
      ),
    );
    renderApp("/account");
    expect(await screen.findByRole("table", { name: "Your Organizations" })).toHaveTextContent(
      "Organization admin",
    );
    expect(await screen.findByText(/couldn't list your Teams/)).toBeInTheDocument();
  });

  it("links to each Organization's Notifications page", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.myInvitations(), handlers.myTeams());
    renderApp("/account");
    const contosoLink = await screen.findByRole("link", { name: "Notifications in Contoso" });
    expect(contosoLink).toHaveTextContent(/^Notifications$/);
    expect(contosoLink).toHaveAttribute("href", "/o/contoso/notifications");
    expect(screen.getByRole("link", { name: "Notifications in Fabrikam" })).toHaveAttribute(
      "href",
      "/o/fabrikam/notifications",
    );
    // The digest itself is set on the Organization's own page, not here.
    expect(screen.queryByRole("form", { name: "Organization digest" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Digest of" })).toBeNull();
    // An Invitation's footer links to #notifications, and emails sent
    // before to #subscriptions: both lead here.
    expect(contosoLink.closest("#notifications")).not.toBeNull();
    expect(contosoLink.closest("#subscriptions")).not.toBeNull();
  });

  it("lays out the header, then Appearance and Your Organizations, with Profile in the rail", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.myInvitations(), handlers.myTeams());
    renderApp("/account");
    const appearance = await screen.findByRole("region", { name: "Appearance" });
    const organizations = screen.getByRole("table", { name: "Your Organizations" });
    const profile = screen.getByRole("region", { name: "Profile" });
    const follows = (a: Element, b: Element) =>
      Boolean(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING);
    expect(follows(appearance, organizations)).toBe(true);
    expect(follows(organizations, profile)).toBe(true);
    expect(appearance.closest("#appearance")).not.toBeNull();
    expect(within(profile).getByText(testMe.account.entraObjectId)).toBeInTheDocument();
    expect(within(profile).getByText("Last sign-in")).toBeInTheDocument();
    // With no pending Invitations, nothing says so.
    expect(screen.queryByRole("table", { name: "Pending Invitations" })).toBeNull();
    expect(screen.queryByText(/Invitation/)).toBeNull();
  });

  it("signs out from its header", async () => {
    const sent: (string | null)[] = [];
    server.use(
      handlers.getMe(),
      handlers.getMeta(),
      handlers.myInvitations(),
      handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))),
    );
    renderApp("/account");
    const header = (
      await screen.findByRole("heading", { level: 1, name: "Avery Operator" })
    ).closest("header");
    if (!header) throw new Error("no page header");
    await userEvent.click(within(header).getByRole("button", { name: "Sign out" }));
    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(sent).toEqual([testMe.csrfToken]);
  });
});
