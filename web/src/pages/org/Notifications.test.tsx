import { screen, within } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { OrganizationDigest, TeamDigest } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

/** A moment as Time shows it in a time zone, less the zone's name. */
function inZone(at: string, timeZone: string) {
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    timeZone,
  }).format(new Date(at));
}

const payments = "7e7e7e7e-0000-4000-8000-000000000001";
const identity = "7e7e7e7e-0000-4000-8000-000000000002";
const operations = "7e7e7e7e-0000-4000-8000-000000000003";

const weekly: OrganizationDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  timeZone: "Europe/London",
  nextDigestAt: "2026-11-23T08:00:00Z",
  recipients: 4,
};

const teamDigests: Record<string, TeamDigest> = {
  [payments]: {
    cadence: "weekly",
    time: "08:00",
    weekday: "monday",
    timeZone: "America/New_York",
    // 08:00 in New York.
    nextDigestAt: "2026-11-23T13:00:00Z",
    canManage: true,
    recipients: 3,
  },
  [identity]: {
    cadence: "off",
    time: "08:00",
    weekday: "monday",
    timeZone: "UTC",
    nextDigestAt: null,
    canManage: false,
    recipients: 2,
  },
};

/** The Notifications page's requests: the Account on two Teams in Contoso and one in Fabrikam. */
function usePage(org = contoso) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.organizationDigest(weekly),
    handlers.myTeams({
      teams: [
        { organizationSlug: "contoso", team: { id: payments, name: "Payments" }, role: "owner" },
        { organizationSlug: "contoso", team: { id: identity, name: "Identity" }, role: "member" },
        {
          organizationSlug: "fabrikam",
          team: { id: operations, name: "Operations" },
          role: "member",
        },
      ],
    }),
    http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/digest", ({ params }) =>
      HttpResponse.json(teamDigests[String(params.teamId)]),
    ),
    handlers.mySubscriptions({ subscriptions: [] }),
  );
}

describe("the Notifications page", () => {
  it("is in the sidebar for every member, in place of Subscriptions", async () => {
    usePage(fabrikam);
    renderApp("/o/fabrikam/notifications");
    const nav = await screen.findByRole("navigation", { name: "Organization" });
    const link = within(nav).getByRole("link", { name: "Notifications" });
    expect(link).toHaveAttribute("href", "/o/fabrikam/notifications");
    expect(link).toHaveAttribute("aria-current", "page");
    expect(within(nav).queryByRole("link", { name: "Subscriptions" })).toBeNull();
    expect(
      await screen.findByRole("heading", { name: "Notifications", level: 1 }),
    ).toBeInTheDocument();
  });

  it("shows your Organization digest, your Teams’ digests and your Subscriptions", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    expect(
      await screen.findByText(
        /^The email Lookout sends you about Contoso, at avery@contoso.example: your Organization digest/,
      ),
    ).toBeInTheDocument();

    // Your own Organization digest, which you change here, with Send now.
    const digest = await screen.findByRole("region", { name: "Organization digest" });
    expect(await within(digest).findByRole("form", { name: "Organization digest" })).toBeVisible();
    expect(within(digest).getByText("Weekly", { selector: "span" })).toBeInTheDocument();
    expect(within(digest).getByRole("button", { name: "Send now" })).toBeInTheDocument();
    // Its next one, in your own time zone for it.
    expect(digest).toHaveTextContent(
      `The next one is due ${inZone("2026-11-23T08:00:00Z", "Europe/London")} GMT`,
    );

    // The Team digests of this Organization's Teams only, read-only, each
    // linking to its Team's Notifications tab.
    const teams = screen.getByRole("region", { name: "From your Teams" });
    const list = await within(teams).findByRole("list", { name: "Your Teams’ digests" });
    const lines = within(list).getAllByRole("listitem");
    expect(lines.map((l) => l.getAttribute("aria-label"))).toEqual(["Payments", "Identity"]);
    const [paymentsLine, identityLine] = lines;
    if (!paymentsLine || !identityLine) throw new Error("no line for each Team");
    expect(within(paymentsLine).getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${payments}?tab=notifications`,
    );
    expect(paymentsLine).toHaveTextContent("Team owner");
    expect(
      await within(paymentsLine).findByText(/Team digest: Mondays at 08:00, America\/New_York\./),
    ).toBeInTheDocument();
    // Next is in the digest's time zone too, beside its schedule, whatever
    // the browser's.
    expect(paymentsLine).toHaveTextContent(
      `Next: ${inZone("2026-11-23T13:00:00Z", "America/New_York")} EST`,
    );
    expect(await within(identityLine).findByText(/Team digest: It’s off\./)).toBeInTheDocument();
    expect(identityLine).toHaveTextContent("Team member");
    expect(within(teams).queryByRole("button")).toBeNull();
    expect(within(teams).queryByRole("combobox")).toBeNull();
    expect(teams).not.toHaveTextContent("Operations");

    // Your Subscriptions.
    expect(screen.getByRole("heading", { name: "Your Subscriptions", level: 2 })).toBeVisible();
    expect(await screen.findByText("No Subscriptions yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New Subscription" })).toBeInTheDocument();
  });

  it("says when you're on no Team, and where to find one", async () => {
    usePage();
    server.use(handlers.myTeams());
    renderApp("/o/contoso/notifications");
    const teams = await screen.findByRole("region", { name: "From your Teams" });
    expect(await within(teams).findByText(/aren’t on any Team here/)).toBeInTheDocument();
    expect(within(teams).getByRole("link", { name: "Find a Team" })).toHaveAttribute(
      "href",
      "/o/contoso/teams?mine=false",
    );
  });

  it("points Organization admins to Notification timing and the Email page", async () => {
    usePage();
    renderApp("/o/contoso/notifications");
    expect(
      await screen.findByRole("link", { name: "Defaults’ Notification timing" }),
    ).toHaveAttribute("href", "/o/contoso/defaults#notification-timing");
    expect(within(screen.getByRole("main")).getByRole("link", { name: "Email" })).toHaveAttribute(
      "href",
      "/o/contoso/email",
    );
  });

  it("doesn't point members to Organization admins’ settings", async () => {
    usePage(fabrikam);
    renderApp("/o/fabrikam/notifications");
    await screen.findByRole("region", { name: "Organization digest" });
    expect(screen.queryByRole("link", { name: "Defaults’ Notification timing" })).toBeNull();
  });
});
