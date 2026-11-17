import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import type { ClaimRequest, MembershipRequest, MyOrganization, Team } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const alex = { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" };

const payments: Team = {
  id: "7e7e7e7e-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 3,
  owners: [avery],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};
const billing: Team = {
  ...payments,
  id: "7e7e7e7e-0000-4000-8000-000000000002",
  name: "Billing",
  owners: [alex],
  myRole: "member",
  canManage: false,
};
const payroll: Team = {
  ...billing,
  id: "7e7e7e7e-0000-4000-8000-000000000003",
  name: "Payroll",
  myRole: null,
};

const claimRequest: ClaimRequest = {
  id: "5e5e5e5e-0000-4000-8000-000000000001",
  appRegistration: {
    id: "c1c1c1c1-0000-4000-8000-000000000001",
    displayName: "Data Export",
    appId: "e1e1e1e1-0000-4000-8000-000000000001",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  },
  team: billing,
  requestedBy: avery,
  justification: "Billing runs the nightly export.",
  status: "pending",
  createdAt: "2026-11-15T12:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: false,
  canCancel: true,
};

const membershipRequest: MembershipRequest = {
  id: "6f6f6f6f-0000-4000-8000-000000000001",
  team: payments,
  requestedBy: alex,
  message: "I run the payments batch.",
  status: "pending",
  createdAt: "2026-11-15T13:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
};

/** What each Team's counts are, by Team ID; anything else counts the whole Organization. */
const teamCounts: Record<string, { claimed: number; expiring: number; unmanaged: number }> = {
  [payments.id]: { claimed: 12, expiring: 2, unmanaged: 1 },
  [billing.id]: { claimed: 4, expiring: 0, unmanaged: 0 },
};

/**
 * Serves the master list's counts: per Team from teamCounts, and the
 * Organization's otherwise. It records each request's search, and fails
 * those that fail says to.
 */
function serveCounts(asked: URLSearchParams[] = [], fail?: (q: URLSearchParams) => boolean) {
  server.use(
    http.get("*/api/v1/orgs/:orgSlug/app-registrations", ({ request }) => {
      const q = new URL(request.url).searchParams;
      asked.push(q);
      if (fail?.(q)) {
        return HttpResponse.json(
          { code: "bad_request", message: "That filter isn't valid." },
          { status: 400 },
        );
      }
      const team = teamCounts[q.get("teamId") ?? ""];
      const total = team
        ? q.has("expiringWithinDays")
          ? team.expiring
          : q.has("hasUnmanagedClientSecrets")
            ? team.unmanaged
            : team.claimed
        : q.has("managed")
          ? 3
          : q.has("expiringWithinDays")
            ? 2
            : 1250;
      return HttpResponse.json({ appRegistrations: [], nextCursor: null, total });
    }),
  );
}

function serve({
  org,
  teams,
  claims = [],
  memberships = [],
  teamsAsked = [],
  countsAsked = [],
  fail,
}: {
  org: MyOrganization;
  teams: Team[];
  claims?: ClaimRequest[];
  memberships?: MembershipRequest[];
  teamsAsked?: URLSearchParams[];
  countsAsked?: URLSearchParams[];
  fail?: (q: URLSearchParams) => boolean;
}) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.teams({ teams }, (r) => teamsAsked.push(new URL(r.url).searchParams)),
    handlers.claimRequests(claims),
    handlers.membershipRequests(memberships),
    // The top bar's sync status.
    handlers.entraTenants({ entraTenants: [] }),
  );
  serveCounts(countsAsked, fail);
}

/** The page's section headings, in order. */
function sections() {
  return within(screen.getByRole("main"))
    .getAllByRole("heading", { level: 2 })
    .map((h) => h.textContent);
}

/** Your Teams' table, once its rows have loaded in place of its skeleton. */
async function yourTeamsTable() {
  return waitFor(() => {
    const table = screen.getByRole("table");
    // The skeleton's rows are hidden.
    expect(within(table).getAllByRole("row").length).toBeGreaterThan(1);
    return table;
  });
}

/** The table's row for the named Team. */
function row(table: HTMLElement, team: string): HTMLElement {
  const tr = within(table).getByRole("link", { name: team }).closest("tr");
  if (!tr) throw new Error(`${team} has no row`);
  return tr;
}

/** The Requests card, once it knows which count it shows. */
async function requestsCard(name: RegExp) {
  return within(screen.getByRole("main")).findByRole("link", { name });
}

describe("the Overview", () => {
  it("shows a member their Teams first, each in numbers, then the Organization", async () => {
    const teamsAsked: URLSearchParams[] = [];
    const countsAsked: URLSearchParams[] = [];
    serve({
      org: fabrikam,
      teams: [billing, payroll],
      claims: [claimRequest],
      teamsAsked,
      countsAsked,
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(sections()).toEqual(["Your Teams", "Organization"]);
    expect(teamsAsked.map(String)).toContain("mine=true&limit=10");

    // Only the Teams it's on, with no To decide: it's a Team owner of none.
    expect(
      within(table)
        .getAllByRole("columnheader")
        .map((c) => c.textContent),
    ).toEqual([
      "Team",
      "Your role",
      "App registrations",
      "Expiring within 30 days",
      "Unmanaged client secrets",
    ]);
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    await waitFor(() => {
      expect(row(table, "Billing")).toHaveTextContent(/^BillingTeam member400$/);
    });
    expect(within(table).getByRole("link", { name: "Billing" })).toHaveAttribute(
      "href",
      `/o/fabrikam/teams/${billing.id}`,
    );

    // Three counts for the one Team, and the Organization's three.
    const perTeam = countsAsked.filter((q) => q.has("teamId"));
    expect(perTeam.map((q) => q.get("teamId"))).toEqual([billing.id, billing.id, billing.id]);
    expect(countsAsked).toHaveLength(6);
    expect(countsAsked.every((q) => q.get("limit") === "1")).toBe(true);

    // A member who decides nothing sees its own pending requests.
    const requests = await requestsCard(/^Your pending requests/);
    expect(requests).toHaveTextContent(/^Your pending requests1Waiting for a decision$/);
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests?tab=yours");
  });

  it("shows an Organization admin the Organization first, and Requests to decide", async () => {
    serve({
      org: contoso,
      teams: [billing],
      claims: [{ ...claimRequest, canDecide: true, canCancel: false }],
      memberships: [membershipRequest],
    });
    renderApp("/o/contoso");

    expect(await yourTeamsTable()).toBeInTheDocument();
    expect(sections()).toEqual(["Organization", "Your Teams"]);
    const main = screen.getByRole("main");
    const all = within(main).getByRole("link", { name: /^App registrations/ });
    await waitFor(() => {
      expect(all).toHaveTextContent((1250).toLocaleString());
    });
    expect(all).toHaveAttribute("href", "/o/contoso/app-registrations");
    expect(within(main).getByRole("link", { name: /^Unmanaged/ })).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?managed=false",
    );
    expect(within(main).getByRole("link", { name: /^Expiring within 30 days/ })).toHaveAttribute(
      "href",
      "/o/contoso/app-registrations?expiringWithinDays=30&sort=nextExpiry",
    );

    const requests = await requestsCard(/^Requests to decide/);
    await waitFor(() => {
      expect(requests).toHaveTextContent(/^Requests to decide2Waiting for your decision$/);
    });
    expect(requests).toHaveAttribute("href", "/o/contoso/requests");
  });

  it("shows a Team owner how many people are asking to join each Team they own", async () => {
    serve({
      org: fabrikam,
      teams: [billing, payments],
      memberships: [
        membershipRequest,
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000002" },
      ],
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(within(table).getByRole("columnheader", { name: "To decide" })).toBeInTheDocument();
    const billingRow = row(table, "Billing");
    const paymentsRow = row(table, "Payments");
    // Payments' numbers, as its At a glance counts them, then the two asking to join.
    await waitFor(() => {
      expect(paymentsRow).toHaveTextContent(/^PaymentsTeam owner12212$/);
    });
    const toDecide = within(paymentsRow).getByRole("link", { name: "2 to decide for Payments" });
    expect(toDecide).toHaveAttribute(
      "href",
      `/o/fabrikam/requests?tab=decide&kind=membership&teamId=${payments.id}`,
    );
    // Billing's are for its own Team owners to decide.
    expect(billingRow).toHaveTextContent(/—$/);

    const requests = await requestsCard(/^Requests to decide/);
    expect(requests).toHaveTextContent(/^Requests to decide2Waiting for your decision$/);
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests");
  });

  it("tells a member on no Team how to find one, and still links Requests", async () => {
    const countsAsked: URLSearchParams[] = [];
    serve({ org: fabrikam, teams: [payroll], countsAsked });
    renderApp("/o/fabrikam");

    expect(await screen.findByText("You’re not on a Team yet")).toBeInTheDocument();
    expect(sections()).toEqual(["Your Teams", "Organization"]);
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Browse Teams" })).toHaveAttribute(
      "href",
      "/o/fabrikam/teams?mine=false",
    );

    const requests = await requestsCard(/^Your pending requests/);
    await waitFor(() => {
      expect(requests).toHaveTextContent(/^Your pending requests0None waiting for a decision$/);
    });
    expect(requests).toHaveAttribute("href", "/o/fabrikam/requests?tab=yours");
    expect(countsAsked.some((q) => q.has("teamId"))).toBe(false);
  });

  it("says a count it couldn't get in its own cell, and shows the rest", async () => {
    serve({
      org: fabrikam,
      teams: [billing, payments],
      fail: (q) => q.get("teamId") === payments.id && q.has("hasUnmanagedClientSecrets"),
    });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    const billingRow = row(table, "Billing");
    const cells = within(row(table, "Payments")).getAllByRole("cell");
    await waitFor(() => {
      expect(cells[4]).toHaveTextContent("Couldn’t count them");
    });
    expect(cells[2]).toHaveTextContent("12");
    expect(billingRow).toHaveTextContent(/^BillingTeam member400/);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says there may be more to decide once the pending list is full", async () => {
    // A full page of 100: Payments' and, after them, Billing's own Team owners'.
    const memberships = Array.from({ length: 100 }, (_, i) => ({
      ...membershipRequest,
      id: `6f6f6f6f-0000-4000-8000-000000000${String(i).padStart(3, "0")}`,
      ...(i < 40 ? {} : { team: billing, canDecide: false }),
    }));
    serve({ org: fabrikam, teams: [billing, payments], memberships });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(
      await within(row(table, "Payments")).findByRole("link", {
        name: "40+ to decide for Payments",
      }),
    ).toHaveTextContent(/^40\+$/);
  });

  it("keeps a long Team name on one line, cut short, with the whole name to read", async () => {
    const name = "Payments Platform Reliability and Settlement Engineering";
    serve({ org: fabrikam, teams: [{ ...billing, name }] });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    const link = within(table).getByRole("link", { name });
    expect(link).toHaveClass("truncate");
    expect(link.closest("td")).toHaveClass("whitespace-nowrap");
    link.focus();
    expect(await screen.findByRole("tooltip")).toHaveTextContent(name);
  });

  it("lists ten Teams, and links the rest", async () => {
    const many = Array.from({ length: 12 }, (_, i) => ({
      ...billing,
      id: `7e7e7e7e-0000-4000-8000-0000000001${String(i).padStart(2, "0")}`,
      name: `Team ${String(i + 10)}`,
    }));
    serve({ org: fabrikam, teams: many });
    renderApp("/o/fabrikam");

    const table = await yourTeamsTable();
    expect(within(table).getAllByRole("row")).toHaveLength(11);
    expect(screen.getByRole("link", { name: "See all your Teams" })).toHaveAttribute(
      "href",
      "/o/fabrikam/teams?mine=true",
    );
  });
});
