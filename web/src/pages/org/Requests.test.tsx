import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { ClaimRequest, MembershipRequest, Team } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const alex = { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" };
const payments = { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" };
const billing = { id: "7e7e7e7e-0000-4000-8000-000000000002", name: "Billing" };

const claimRequest: ClaimRequest = {
  id: "5e5e5e5e-0000-4000-8000-000000000001",
  appRegistration: {
    id: "c1c1c1c1-0000-4000-8000-000000000001",
    displayName: "Data Export",
    appId: "e1e1e1e1-0000-4000-8000-000000000001",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  },
  team: payments,
  requestedBy: avery,
  justification: "Payments runs the nightly export.",
  status: "pending",
  createdAt: "2026-11-15T12:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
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

/**
 * Serves the four lists from what it's given, which a test can change to
 * see them reloaded, and counts each list's loads.
 */
function serveRequests(lists: {
  claimPending?: ClaimRequest[];
  claimDecided?: ClaimRequest[];
  membershipPending?: MembershipRequest[];
  membershipDecided?: MembershipRequest[];
}) {
  const loads = { claim: 0, membership: 0, teams: 0 };
  server.use(
    http.get("*/api/v1/orgs/:orgSlug/claim-requests", ({ request }) => {
      const pending = new URL(request.url).searchParams.get("status") === "pending";
      if (pending) loads.claim++;
      return HttpResponse.json({
        claimRequests: (pending ? lists.claimPending : lists.claimDecided) ?? [],
      });
    }),
    http.get("*/api/v1/orgs/:orgSlug/membership-requests", ({ request }) => {
      const pending = new URL(request.url).searchParams.get("status") === "pending";
      if (pending) loads.membership++;
      return HttpResponse.json({
        membershipRequests: (pending ? lists.membershipPending : lists.membershipDecided) ?? [],
      });
    }),
  );
  return loads;
}

function useOrg(org = contoso) {
  server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(org));
}

/** The toasts, once one says something. */
async function notifications() {
  const region = await screen.findByRole("region", { name: "Notifications" });
  await waitFor(() => {
    expect(region).not.toBeEmptyDOMElement();
  });
  return region;
}

/** The body of each POST to path, as it's sent. */
function recordPosts(path: string, response: unknown) {
  const sent: unknown[] = [];
  server.use(
    http.post(`*${path}`, async ({ request }) => {
      sent.push(await request.json().catch(() => null));
      return HttpResponse.json(response as Record<string, unknown>);
    }),
  );
  return sent;
}

describe("the Requests view", () => {
  it("shows an Organization admin both kinds to decide, and filters them by kind", async () => {
    useOrg();
    serveRequests({ claimPending: [claimRequest], membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests");

    expect(await screen.findByRole("heading", { name: "Requests" })).toBeInTheDocument();
    expect(await screen.findByRole("link", { name: "Requests, 2 to decide" })).toBeInTheDocument();
    expect(screen.getByText("2 to decide")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /^To decide, ?2$/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByRole("tab", { name: /^Yours, ?0$/ })).toBeInTheDocument();

    const table = screen.getByRole("table", { name: "Requests to decide" });
    const rows = within(table).getAllByRole("row");
    // The oldest first: the claim request, then the Membership request.
    expect(rows[1]).toHaveTextContent(/Data Export.*Claim request.*Payments.*Avery Operator/);
    expect(rows[2]).toHaveTextContent(/Alex Chen.*Membership request.*Payments.*Alex Chen/);
    expect(
      within(table).getByRole("button", {
        name: "Approve the Payments Team’s request for Data Export",
      }),
    ).toBeInTheDocument();
    expect(
      within(table).getByRole("button", {
        name: "Deny Alex Chen’s request to join the Payments Team",
      }),
    ).toBeInTheDocument();

    // Expanding a row shows what the requester wrote.
    await userEvent.click(
      within(table).getByRole("button", {
        name: "Show the message of Alex Chen’s request to join the Payments Team",
      }),
    );
    expect(within(table).getByText("I run the payments batch.")).toBeVisible();

    // The kind filter, which the URL keeps.
    const kind = screen.getByRole("group", { name: "Kind" });
    expect(within(kind).getByRole("button", { name: "All" })).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await userEvent.click(within(kind).getByRole("button", { name: "Membership requests" }));
    await waitFor(() => {
      expect(window.location.search).toBe("?kind=membership");
    });
    expect(screen.getByRole("tab", { name: /^To decide, ?1$/ })).toBeInTheDocument();
    const panel = screen.getByRole("tabpanel", { name: /To decide/ });
    expect(within(panel).getByRole("status")).toHaveTextContent(
      /^1 request · Membership requests$/,
    );
    expect(within(panel).queryByText("Data Export")).toBeNull();
  });

  it("approves a Membership request in a dialog with a reason, then reloads", async () => {
    useOrg();
    const lists = { membershipPending: [membershipRequest] };
    const loads = serveRequests(lists);
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams", () => {
        loads.teams++;
        return HttpResponse.json({ teams: [] });
      }),
    );
    const sent = recordPosts(`/membership-requests/${membershipRequest.id}/approve`, {
      ...membershipRequest,
      status: "approved",
    });
    renderApp("/o/contoso/requests");

    await userEvent.click(
      await screen.findByRole("button", {
        name: "Approve Alex Chen’s request to join the Payments Team",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Approve Alex Chen’s request to join the Payments Team?",
    });
    expect(dialog).toHaveTextContent("Alex Chen becomes a Team member of the Payments Team:");
    expect(dialog).toHaveTextContent("I run the payments batch.");
    const before = { ...loads };
    // The Organization's lists are reloaded once it's approved.
    lists.membershipPending = [];
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Reason (optional)" }),
      "Welcome",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Approve" }));

    expect(await notifications()).toHaveTextContent(
      "Approved: Alex Chen joined the Payments Team.",
    );
    expect(sent).toEqual([{ reason: "Welcome" }]);
    await waitFor(() => {
      expect(dialog).not.toBeInTheDocument();
    });
    expect(await screen.findByText("Nothing to decide")).toBeInTheDocument();
    expect(loads.claim).toBeGreaterThan(before.claim);
    expect(loads.membership).toBeGreaterThan(before.membership);
    expect(screen.getByRole("link", { name: "Requests" })).not.toHaveAttribute("aria-label");
  });

  it("denies a claim request with danger-solid confirmation and no reason", async () => {
    useOrg();
    serveRequests({ claimPending: [claimRequest] });
    const sent = recordPosts(`/claim-requests/${claimRequest.id}/deny`, {
      ...claimRequest,
      status: "denied",
    });
    renderApp("/o/contoso/requests");

    await userEvent.click(
      await screen.findByRole("button", {
        name: "Deny the Payments Team’s request for Data Export",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Deny the Payments Team’s request for Data Export?",
    });
    expect(dialog).toHaveTextContent("Payments runs the nightly export.");
    await userEvent.click(within(dialog).getByRole("button", { name: "Deny" }));
    expect(await notifications()).toHaveTextContent(
      "Denied the Payments Team’s request for Data Export.",
    );
    expect(sent).toEqual([{}]);
  });

  it("keeps the dialog open with the reason when deciding fails", async () => {
    useOrg();
    serveRequests({ membershipPending: [membershipRequest] });
    server.use(
      handlers.approveMembershipRequestFails(
        409,
        "request_decided",
        "This Membership request was already decided. Reload to see the outcome.",
      ),
    );
    renderApp("/o/contoso/requests");
    await userEvent.click(
      await screen.findByRole("button", {
        name: "Approve Alex Chen’s request to join the Payments Team",
      }),
    );
    const dialog = screen.getByRole("dialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Approve" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "This Membership request was already decided.",
    );
  });

  it("shows a member nothing to decide, and their own requests under Yours with Cancel", async () => {
    useOrg(fabrikam);
    const own: MembershipRequest = {
      ...membershipRequest,
      requestedBy: avery,
      team: billing,
      canDecide: false,
      canCancel: true,
    };
    // Their Team's claim request, which someone else submitted.
    const teams: ClaimRequest = {
      ...claimRequest,
      requestedBy: alex,
      canDecide: false,
      canCancel: false,
    };
    serveRequests({ claimPending: [teams], membershipPending: [own] });
    const sent = recordPosts(`/membership-requests/${own.id}/cancel`, {
      ...own,
      status: "cancelled",
    });
    renderApp("/o/fabrikam/requests");

    expect(await screen.findByText("Nothing to decide")).toBeVisible();
    expect(screen.getByRole("tab", { name: /^To decide, ?0$/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Approve|^Deny/ })).toBeNull();
    expect(screen.getByRole("link", { name: "Requests" })).not.toHaveAttribute("aria-label");

    // Yours counts and lists only what they submitted.
    await userEvent.click(screen.getByRole("tab", { name: /^Yours, ?1$/ }));
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=yours");
    });
    const table = screen.getByRole("table", { name: "Your requests" });
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    expect(within(table).getByRole("row", { name: /Avery Operator/ })).toHaveTextContent(
      /Billing.*Request pending/,
    );
    expect(within(table).queryByText("Data Export")).toBeNull();

    // Their Team's request, apart, with who asked and no Cancel.
    const panel = screen.getByRole("tabpanel", { name: /Yours/ });
    expect(
      within(panel).getByRole("heading", { name: "Your Teams’ pending requests" }),
    ).toBeInTheDocument();
    const teamsTable = within(panel).getByRole("table", { name: "Your Teams’ pending requests" });
    expect(within(teamsTable).getAllByRole("row")[1]).toHaveTextContent(
      /Data Export.*Claim request.*Payments.*Alex Chen/,
    );
    expect(within(teamsTable).queryByRole("button", { name: /Cancel/ })).toBeNull();
    await userEvent.click(
      within(table).getByRole("button", {
        name: "Cancel Avery Operator’s request to join the Billing Team",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Cancel Avery Operator’s request to join the Billing Team?",
    });
    // Cancel is the verb here, so the way out isn't called that too.
    expect(
      within(dialog)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["Keep request", "Cancel request"]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel request" }));
    expect(await notifications()).toHaveTextContent(
      "Cancelled Avery Operator’s request to join the Billing Team.",
    );
    expect(sent).toEqual([null]);
  });

  it("says a member hasn't asked for anything, above their Teams' requests", async () => {
    useOrg(fabrikam);
    serveRequests({
      claimPending: [{ ...claimRequest, requestedBy: alex, canDecide: false, canCancel: false }],
    });
    renderApp("/o/fabrikam/requests?tab=yours");
    const panel = await screen.findByRole("tabpanel", { name: /Yours/ });
    expect(await within(panel).findByText("You haven’t asked for anything")).toBeVisible();
    expect(screen.getByRole("tab", { name: /^Yours, ?0$/ })).toBeInTheDocument();
    expect(
      within(panel).getByRole("table", { name: "Your Teams’ pending requests" }),
    ).toHaveTextContent(/Data Export.*Alex Chen/);
  });

  it("leaves out the Teams' section when there's nothing in it", async () => {
    useOrg(fabrikam);
    serveRequests({
      membershipPending: [{ ...membershipRequest, canDecide: false, canCancel: true }],
    });
    renderApp("/o/fabrikam/requests?tab=yours");
    const panel = await screen.findByRole("tabpanel", { name: /Yours/ });
    expect(await within(panel).findByRole("table", { name: "Your requests" })).toBeVisible();
    expect(
      within(panel).queryByRole("heading", { name: "Your Teams’ pending requests" }),
    ).toBeNull();
  });

  it("lists both kinds once decided, newest first, with the outcome", async () => {
    useOrg();
    serveRequests({
      claimDecided: [
        {
          ...claimRequest,
          status: "approved",
          decidedAt: "2026-11-15T14:00:00Z",
          decidedBy: avery,
          reason: "Payments owns it.",
          canDecide: false,
        },
      ],
      membershipDecided: [
        {
          ...membershipRequest,
          status: "cancelled",
          decidedAt: "2026-11-15T15:00:00Z",
          reason: "No longer a member of the Organization",
          automatic: true,
          canDecide: false,
        },
      ],
    });
    renderApp("/o/contoso/requests?tab=decided");
    const table = await screen.findByRole("table", { name: "Decided requests" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent(
      /Alex Chen.*Membership request.*Cancelled.*Automatic.*No longer a member/,
    );
    expect(rows[2]).toHaveTextContent(
      /Data Export.*Claim request.*Approved.*by Avery Operator.*Payments owns it\./,
    );
  });

  it("opens one Team's Membership requests from a link, and clears the Team filter", async () => {
    useOrg();
    serveRequests({
      claimPending: [claimRequest],
      membershipPending: [
        membershipRequest,
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000002", team: billing },
      ],
    });
    renderApp(`/o/contoso/requests?tab=decide&kind=membership&teamId=${payments.id}`);
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    await waitFor(() => {
      expect(within(panel).getByRole("status")).toHaveTextContent(
        /^1 request · Membership requests · Payments$/,
      );
    });
    expect(within(panel).getAllByRole("row")).toHaveLength(2);

    await userEvent.click(screen.getByRole("button", { name: "Remove filter: Team: Payments" }));
    expect(within(panel).getByRole("status")).toHaveTextContent(
      /^2 requests · Membership requests$/,
    );
  });

  it("offers to clear filters when nothing matches them", async () => {
    useOrg();
    serveRequests({ membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests?kind=claim");
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    expect(await within(panel).findByText("No requests match these filters")).toBeVisible();
    await userEvent.click(within(panel).getByRole("button", { name: "Clear filters" }));
    expect(await within(panel).findByRole("table", { name: "Requests to decide" })).toBeVisible();
    expect(window.location.search).toBe("");
  });
});

describe("the Team page", () => {
  const team: Team = {
    ...payments,
    createdAt: "2026-11-01T00:00:00Z",
    memberCount: 1,
    owners: [avery],
    myRole: "owner",
    canManage: true,
    myMembershipRequest: null,
  };

  it("tells those who may decide them how many people ask to join", async () => {
    useOrg();
    serveRequests({
      membershipPending: [
        membershipRequest,
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000002" },
        // Another Team's, which doesn't count here.
        { ...membershipRequest, id: "6f6f6f6f-0000-4000-8000-000000000003", team: billing },
      ],
    });
    server.use(
      handlers.team(team),
      handlers.teamMembers({ members: [] }),
      handlers.members({ members: [] }),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      // What the Team page counts of them: nothing.
      handlers.emptySummary(),
      handlers.teamDigest({
        cadence: "weekly",
        time: "08:00",
        weekday: "monday",
        timeZone: "Europe/London",
        nextDigestAt: "2026-11-23T08:00:00Z",
        canManage: true,
        canSendToSelf: true,
        recipients: 3,
        members: 3,
        membersReceiving: 3,
        extraAddresses: 0,
        sendsToRecipientsLeft: 3,
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    expect(await screen.findByText(/2 people are asking to join\./)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Review them in Requests" })).toHaveAttribute(
      "href",
      `/o/contoso/requests?kind=membership&teamId=${payments.id}`,
    );
  });
});
