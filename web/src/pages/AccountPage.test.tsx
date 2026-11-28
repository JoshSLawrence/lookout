import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../api/client";
import { contoso, handlers, testMe, testMeWithOrgs } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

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
        );
      }),
    );
    renderApp("/account");
    expect(
      await screen.findByText("Dana Admin invited avery@contoso.example.", { exact: false }),
    ).toBeInTheDocument();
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

  it("changes the Default Organization", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.organizationDigest({
        cadence: "off",
        time: "08:00",
        weekday: "monday",
        timeZone: "UTC",
        nextDigestAt: null,
        recipients: null,
        extraAddresses: null,
        sendsToRecipientsLeft: null,
      }),
      handlers.setDefaultOrganization((request) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => sent.push(body));
      }),
    );
    renderApp("/account");
    const select = await screen.findByRole("combobox", { name: "Default Organization" });
    expect(select).toHaveValue("contoso");
    await userEvent.selectOptions(select, "fabrikam");
    await waitFor(() => {
      expect(sent).toEqual([{ slug: "fabrikam" }]);
    });
  });

  it("lists every role: Platform operator, each Organization's, and each Team's", async () => {
    let asked = 0;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.organizationDigest({
        cadence: "off",
        time: "08:00",
        weekday: "monday",
        timeZone: "UTC",
        nextDigestAt: null,
        recipients: null,
        extraAddresses: null,
        sendsToRecipientsLeft: null,
      }),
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
    const roles = await screen.findByRole("list", { name: "Your roles" });
    expect(within(roles).getByText("Platform operator")).toBeInTheDocument();
    expect(roles).toHaveTextContent("Organization admin of Contoso");
    expect(roles).toHaveTextContent("Organization member of Fabrikam");
    expect(await within(roles).findByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      "/o/contoso/teams/7e7e7e7e-0000-4000-8000-000000000001",
    );
    expect(roles).toHaveTextContent("Team owner of Payments");
    expect(roles).toHaveTextContent("Team member of Operations");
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
    expect(await screen.findByRole("list", { name: "Your roles" })).toHaveTextContent(
      "Organization admin of Contoso",
    );
    expect(await screen.findByText(/couldn't list your Teams/)).toBeInTheDocument();
  });

  it("links to each Organization's Notifications page, saying whether its Organization digest is on", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.myInvitations(),
      handlers.myTeams(),
      // Contoso's is off, and Fabrikam's weekly.
      http.get("*/api/v1/orgs/:orgSlug/organization-digest", ({ params }) =>
        HttpResponse.json({
          cadence: params.orgSlug === "fabrikam" ? "weekly" : "off",
          time: "08:00",
          weekday: "monday",
          timeZone: "UTC",
          nextDigestAt: null,
          recipients: null,
          extraAddresses: null,
        }),
      ),
    );
    renderApp("/account");
    const contosoLink = await screen.findByRole("link", { name: "Notifications in Contoso" });
    expect(contosoLink).toHaveAttribute("href", "/o/contoso/notifications");
    expect(screen.getByRole("link", { name: "Notifications in Fabrikam" })).toHaveAttribute(
      "href",
      "/o/fabrikam/notifications",
    );
    const lines = within(contosoLink.closest("ul") ?? document.body).getAllByRole("listitem");
    expect(lines).toHaveLength(2);
    const [first, second] = lines;
    if (!first || !second) throw new Error("no line for each Organization");
    expect(await within(first).findByText("Your Organization digest is off.")).toBeInTheDocument();
    expect(
      await within(second).findByText("Your Organization digest is weekly."),
    ).toBeInTheDocument();
    // The digest itself is set on the Organization's own page, not here.
    expect(screen.queryByRole("form", { name: "Organization digest" })).toBeNull();
    expect(screen.queryByRole("combobox", { name: "Digest of" })).toBeNull();
    // An Invitation's footer links to #notifications, and emails sent
    // before to #subscriptions: both lead here.
    expect(contosoLink.closest("#notifications")).not.toBeNull();
    expect(contosoLink.closest("#subscriptions")).not.toBeNull();
  });
});
