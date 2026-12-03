import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { ClaimRequest, MembershipRequest, Team, TransferRequest } from "../../api/client";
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

const transferRequest: TransferRequest = {
  id: "8a8a8a8a-0000-4000-8000-000000000001",
  appRegistration: claimRequest.appRegistration,
  fromTeam: billing,
  toTeam: payments,
  requestedBy: alex,
  note: "Payments runs the export now.",
  status: "pending",
  createdAt: "2026-11-15T14:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
};

/**
 * Serves the Requests view from the four lists it's given, which a test
 * can change to see them reloaded, and counts the loads of its lists.
 */
function serveRequests(lists: {
  claimPending?: ClaimRequest[];
  claimDecided?: ClaimRequest[];
  membershipPending?: MembershipRequest[];
  membershipDecided?: MembershipRequest[];
  transfers?: TransferRequest[];
}) {
  const loads = { lists: 0, teams: 0 };
  server.use(
    ...handlers.requests(
      () => ({
        claims: lists.claimPending,
        claimsDecided: lists.claimDecided,
        memberships: lists.membershipPending,
        membershipsDecided: lists.membershipDecided,
        transfers: lists.transfers,
      }),
      () => {
        loads.lists++;
      },
    ),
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
    expect(loads.lists).toBeGreaterThan(before.lists);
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

  it("offers a Transfer request's receiving Team Accept… and Decline…, and declines it with a reason", async () => {
    useOrg();
    const lists = { transfers: [transferRequest] };
    serveRequests(lists);
    const sent = recordPosts(`/transfer-requests/${transferRequest.id}/decline`, {
      ...transferRequest,
      status: "declined",
    });
    renderApp("/o/contoso/requests");

    // Once loaded: the table that shows while it loads is another.
    await screen.findByRole("link", { name: "Data Export" });
    const table = screen.getByRole("table", { name: "Requests to decide" });
    const row = within(table).getByRole("row", { name: /Data Export/ });
    expect(row).toHaveTextContent("Transfer");
    expect(row).toHaveTextContent("from Billing→to Payments");
    expect(
      within(row).getByRole("button", {
        name: "Accept the transfer of Data Export to the Payments Team",
      }),
    ).toHaveAttribute("aria-haspopup", "dialog");
    expect(screen.getByRole("button", { name: "Transfer requests" })).toBeInTheDocument();
    await userEvent.click(
      within(row).getByRole("button", {
        name: "Decline the transfer of Data Export to the Payments Team",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Decline the transfer of Data Export to the Payments Team?",
    });
    expect(dialog).toHaveTextContent("Note from Alex Chen");
    expect(dialog).toHaveTextContent("Payments runs the export now.");
    expect(dialog).toHaveTextContent("Nothing changes: the Billing Team keeps Data Export.");
    lists.transfers = [];
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Reason (optional)" }),
      "Not ours",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Decline" }));
    expect(await notifications()).toHaveTextContent(
      "Declined the transfer of Data Export to the Payments Team.",
    );
    expect(sent).toEqual([{ reason: "Not ours" }]);
  });

  it("offers a Team owner of the giving Team Cancel on a Transfer request another of its owners sent", async () => {
    useOrg(fabrikam);
    const lists = {
      transfers: [{ ...transferRequest, canDecide: false, canCancel: true }],
      claimPending: [{ ...claimRequest, requestedBy: alex, canDecide: false, canCancel: false }],
    };
    serveRequests(lists);
    const sent = recordPosts(`/transfer-requests/${transferRequest.id}/cancel`, {
      ...transferRequest,
      status: "cancelled",
    });
    renderApp("/o/fabrikam/requests?tab=yours");
    const panel = await screen.findByRole("tabpanel", { name: /Yours/ });
    await within(panel).findByRole("heading", { name: "Your Teams’ pending requests" });
    const table = within(panel).getByRole("table", { name: "Your Teams’ pending requests" });
    expect(within(table).getByRole("columnheader", { name: "Actions" })).toBeInTheDocument();
    // The claim request, which only Alex may cancel, has none.
    const claimRow = within(table).getByRole("row", {
      name: /Payments runs the nightly|Data Export.*Claim/,
    });
    expect(within(claimRow).queryByRole("button", { name: /Cancel/ })).toBeNull();
    await userEvent.click(
      within(table).getByRole("button", {
        name: "Cancel the transfer of Data Export to the Payments Team",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: "Cancel the transfer of Data Export to the Payments Team?",
    });
    expect(dialog).toHaveTextContent("the Billing Team keeps the app registration");
    lists.transfers = [];
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel request" }));
    expect(await notifications()).toHaveTextContent(
      "Cancelled the transfer of Data Export to the Payments Team.",
    );
    expect(sent).toEqual([null]);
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
    expect(
      await within(panel).findByRole("table", { name: "Your requests", busy: false }),
    ).toBeVisible();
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
    const table = await screen.findByRole("table", { name: "Decided requests", busy: false });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent(
      /Alex Chen.*Membership request.*Cancelled.*Automatic.*No longer a member/,
    );
    expect(rows[2]).toHaveTextContent(
      /Data Export.*Claim request.*Approved.*by Avery Operator.*Payments owns it\./,
    );
    // Who asked for a claim is under its Request, as on a pending row, so a
    // search that matched their name shows it (#470).
    expect(within(rows[2] as HTMLElement).getAllByRole("cell")[0]).toHaveTextContent(
      `by ${claimRequest.requestedBy?.displayName ?? ""}`,
    );
    // A Membership request's Request names who asked already.
    expect(within(rows[1] as HTMLElement).getAllByRole("cell")[0]).not.toHaveTextContent(/\bby /);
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
    // The filter's chip names the Team as it's called now.
    server.use(
      handlers.team({
        ...payments,
        createdAt: "2026-11-01T00:00:00Z",
        memberCount: 1,
        owners: [avery],
        myRole: "owner",
        canManage: true,
        myMembershipRequest: null,
      }),
    );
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

  // The Request column takes the spare width, its name two lines at most
  // with the Pill and the Team under it; Requested by is 170px, two lines
  // (ui-review-at-scale.md §5.6; direction.md, Names). jsdom has no layout,
  // so e2e (scale.spec.ts) checks the widths and lines; this checks the
  // markup that makes them.
  it("gives the Request column the spare width, with the name over its Pill and Team", async () => {
    useOrg();
    serveRequests({ claimPending: [claimRequest], membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests");
    const table = await screen.findByRole("table", { name: "Requests to decide", busy: false });
    expect(within(table).getByRole("columnheader", { name: "Request" })).toHaveClass("w-full");
    const [, claim, membership] = within(table).getAllByRole("row");
    for (const [row, name, pillText] of [
      [claim, "Data Export", "Claim request"],
      [membership, "Alex Chen", "Membership request"],
    ] as const) {
      if (!row) throw new Error(`no row for ${name}`);
      const cell = within(row).getAllByRole("cell")[2];
      if (!cell) throw new Error(`no Request cell for ${name}`);
      const [title, team] = [...cell.querySelectorAll("[data-name]")];
      expect(title).toHaveAttribute("data-lines", "2");
      expect(title).toHaveTextContent(new RegExp(`^${name}$`));
      // The Pill isn't on the name's line, and the Team is one line, cut.
      const pill = within(cell).getByText(pillText, { exact: true });
      expect(pill.closest("[data-name]")).toBeNull();
      expect(title?.compareDocumentPosition(pill)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
      expect(team).toHaveAttribute("data-lines", "1");
      expect(team).toHaveTextContent(/^Payments$/);
      // Requested by: two lines, at least 150px, breaking anywhere.
      const by = within(row).getAllByRole("cell")[3]?.querySelector("[data-name]");
      expect(by).toHaveAttribute("data-lines", "2");
      expect(by).toHaveClass("min-w-37.5", "[overflow-wrap:anywhere]");
    }
    // The words for the arrow, which only a screen reader hears, are still there.
    expect(claim).toHaveTextContent(/Claim request→for Payments/);
    expect(membership).toHaveTextContent(/Membership request→to join Payments/);
  });

  // Requested by is cut at two lines, and a Claim request names its
  // requester nowhere else, so the expanded row has the name whole
  // (direction.md, Names: a cut name is one click from whole).
  it("names who asked, whole, above what they wrote, in the expanded row", async () => {
    useOrg();
    const longName =
      "Amara Meyer-Thompson (Contractor, Enterprise Identity and Access Management Platform Engineering, EMEA)";
    serveRequests({
      claimPending: [{ ...claimRequest, requestedBy: { ...avery, displayName: longName } }],
    });
    renderApp("/o/contoso/requests");
    const table = await screen.findByRole("table", { name: "Requests to decide", busy: false });
    await userEvent.click(
      within(table).getByRole("button", {
        name: "Show the justification of the Payments Team’s request for Data Export",
      }),
    );
    const details = within(table).getAllByRole("definition")[0]?.closest("dl");
    if (!details) throw new Error("the expanded row has no list of details");
    expect([...details.querySelectorAll("dt, dd")].map((el) => el.textContent)).toEqual([
      "Requested by",
      longName,
      "Justification",
      "Payments runs the nightly export.",
    ]);
  });

  // On Yours, who asked is always you, so the expanded row leaves it out;
  // your Teams' requests beside it still name who asked.
  it("leaves out who asked in Yours' expanded row, and keeps it in your Teams'", async () => {
    useOrg(fabrikam);
    const own: MembershipRequest = {
      ...membershipRequest,
      requestedBy: avery,
      team: billing,
      canDecide: false,
      canCancel: true,
    };
    const teams: ClaimRequest = { ...claimRequest, requestedBy: alex, canDecide: false };
    serveRequests({ claimPending: [teams], membershipPending: [own] });
    renderApp("/o/fabrikam/requests?tab=yours");
    const panel = await screen.findByRole("tabpanel", { name: /Yours/ });
    /** The terms and descriptions of the expanded row under the button named name. */
    const details = async (table: HTMLElement, name: string) => {
      await userEvent.click(within(table).getByRole("button", { name }));
      const dl = within(table).getAllByRole("definition")[0]?.closest("dl");
      if (!dl) throw new Error(`no details under ${name}`);
      return [...dl.querySelectorAll("dt, dd")].map((el) => el.textContent);
    };
    expect(
      await details(
        await within(panel).findByRole("table", { name: "Your requests", busy: false }),
        "Show the message of Avery Operator’s request to join the Billing Team",
      ),
    ).toEqual(["Message", "I run the payments batch."]);
    expect(
      await details(
        within(panel).getByRole("table", { name: "Your Teams’ pending requests" }),
        "Show the justification of the Payments Team’s request for Data Export",
      ),
    ).toEqual(["Requested by", "Alex Chen", "Justification", "Payments runs the nightly export."]);
  });

  it("offers to clear filters when nothing matches them", async () => {
    useOrg();
    serveRequests({ membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests?kind=claim");
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    expect(await within(panel).findByText("No requests match these filters")).toBeVisible();
    await userEvent.click(within(panel).getByRole("button", { name: "Clear filters" }));
    expect(
      await within(panel).findByRole("table", { name: "Requests to decide", busy: false }),
    ).toBeVisible();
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
        monthDay: 1,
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

describe("the Requests view at scale", () => {
  /** n Membership requests to decide, a minute apart, from Person 000. */
  const joiners = (n: number): MembershipRequest[] =>
    Array.from({ length: n }, (_, i) => ({
      ...membershipRequest,
      id: `6f6f6f6f-0000-4000-8000-000000000${String(i).padStart(3, "0")}`,
      requestedBy: {
        id: `a1a1a1a1-0000-4000-8000-000000000${String(i).padStart(3, "0")}`,
        displayName: `Person ${String(i).padStart(3, "0")}`,
      },
      createdAt: new Date(Date.UTC(2026, 10, 1, 0, i)).toISOString(),
    }));

  it("counts every tab, the header and the sidebar truly, and shows 25 at a time", async () => {
    useOrg();
    const decided = Array.from({ length: 130 }, (_, i) => ({
      ...claimRequest,
      id: `5e5e5e5e-0000-4000-8000-000000000${String(i).padStart(3, "0")}`,
      status: "approved" as const,
      decidedAt: new Date(Date.UTC(2026, 10, 2, 0, i)).toISOString(),
      canDecide: false,
    }));
    serveRequests({ membershipPending: joiners(120), claimDecided: decided });
    renderApp("/o/contoso/requests");

    expect(await screen.findByRole("tab", { name: /^To decide, ?120$/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /^Decided, ?130$/ })).toBeInTheDocument();
    expect(screen.getByText("120 to decide")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Requests, 120 to decide" })).toBeInTheDocument();
    const panel = screen.getByRole("tabpanel", { name: /To decide/ });
    await waitFor(() => {
      expect(within(panel).getAllByRole("status")[0]).toHaveTextContent(/^120 requests$/);
    });
    const table = within(panel).getByRole("table", { name: "Requests to decide" });
    // The header row, and 25, oldest first.
    expect(within(table).getAllByRole("row")).toHaveLength(26);
    expect(within(table).getAllByRole("row")[1]).toHaveTextContent("Person 000");
    expect(within(panel).getByText(/Showing/)).toHaveTextContent("Showing 25 of 120");

    await userEvent.click(within(panel).getByRole("button", { name: "Show 25 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("row")).toHaveLength(51);
    });

    // Decided, newest first, pages too.
    await userEvent.click(screen.getByRole("tab", { name: /^Decided/ }));
    const decidedPanel = await screen.findByRole("tabpanel", { name: /Decided/ });
    const decidedTable = await within(decidedPanel).findByRole("table", {
      name: "Decided requests",
      busy: false,
    });
    expect(within(decidedTable).getAllByRole("row")).toHaveLength(26);
    expect(within(decidedPanel).getAllByRole("status")[0]).toHaveTextContent(/^130 requests$/);
  });

  it("searches who asked, the Team and the app registration, from the URL, on every tab", async () => {
    useOrg();
    serveRequests({ claimPending: [claimRequest], membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests");
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    await within(panel).findByRole("table", { name: "Requests to decide", busy: false });

    await userEvent.type(screen.getByRole("searchbox", { name: "Search requests" }), "export");
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("q")).toBe("export");
    });
    await waitFor(() => {
      expect(within(panel).getAllByRole("status")[0]).toHaveTextContent(
        /^1 of 2 requests · “export”$/,
      );
    });
    const table = within(panel).getByRole("table", { name: "Requests to decide" });
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    // The match is marked where it was found.
    expect(within(table).getByText("Export", { selector: "mark" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /^To decide, ?1$/ })).toBeInTheDocument();

    // The search stays as another tab opens.
    await userEvent.click(screen.getByRole("tab", { name: /^Decided/ }));
    await waitFor(() => {
      expect(new URLSearchParams(window.location.search).get("tab")).toBe("decided");
    });
    expect(new URLSearchParams(window.location.search).get("q")).toBe("export");
  });

  it("says when nothing matches, and Clear search brings every request back", async () => {
    useOrg();
    serveRequests({ claimPending: [claimRequest], membershipPending: [membershipRequest] });
    renderApp("/o/contoso/requests?q=qzx");
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    expect(await within(panel).findByText("No request matches “qzx”")).toBeInTheDocument();
    expect(panel).toHaveTextContent(
      "The search looks at who asked, the Team and the app registration.",
    );
    await userEvent.click(within(panel).getByRole("button", { name: "Clear search" }));
    expect(
      await within(panel).findByRole("table", { name: "Requests to decide", busy: false }),
    ).toBeVisible();
    expect(screen.getByRole("searchbox", { name: "Search requests" })).toHaveFocus();
    expect(new URLSearchParams(window.location.search).has("q")).toBe(false);
  });

  it("shows the closest when nothing matches a typo, and counts none", async () => {
    useOrg();
    server.use(
      ...handlers.requests({
        memberships: [membershipRequest],
        close: () => [{ kind: "membership", membershipRequest }],
      }),
    );
    renderApp("/o/contoso/requests?q=alxe%20chne");
    const panel = await screen.findByRole("tabpanel", { name: /To decide/ });
    expect(
      await within(panel).findByText("Nothing matches “alxe chne” exactly. These are close."),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(within(panel).getAllByRole("status")[0]).toHaveTextContent(
        /^0 of 1 request · “alxe chne” · showing the closest$/,
      );
    });
    expect(within(panel).queryByRole("mark")).toBeNull();
  });
});
