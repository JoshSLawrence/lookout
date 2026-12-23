import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import type { Team } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const blake = { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" };

/** A Team Avery isn't on, owned by Blake. */
const billing: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000021",
  name: "Billing",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 3,
  owners: [blake],
  myRole: null,
  canManage: false,
  myMembershipRequest: null,
};
/** A Team Avery has asked to join. */
const payroll: Team = {
  ...billing,
  id: "a0a0a0a0-0000-4000-8000-000000000022",
  name: "Payroll",
  myMembershipRequest: {
    id: "e0e0e0e0-0000-4000-8000-000000000001",
    createdAt: "2026-11-16T09:00:00Z",
  },
};
/** A Team Avery owns. */
const payments: Team = {
  ...billing,
  id: "a0a0a0a0-0000-4000-8000-000000000023",
  name: "Payments",
  owners: [avery],
  myRole: "owner",
  canManage: true,
};
/** A Team Avery is a Team member of. */
const ledger: Team = {
  ...billing,
  id: "a0a0a0a0-0000-4000-8000-000000000024",
  name: "Ledger",
  myRole: "member",
};

/** A Membership request as the API returns it, for team. */
function membershipRequest(team: Team, status: "pending" | "cancelled") {
  return {
    id: payroll.myMembershipRequest?.id ?? "",
    team: { id: team.id, name: team.name },
    requestedBy: avery,
    message: null,
    status,
    createdAt: "2026-11-16T09:00:00Z",
    decidedAt: status === "pending" ? null : "2026-11-16T10:00:00Z",
    decidedBy: status === "pending" ? null : avery,
    reason: null,
    automatic: false,
    canDecide: false,
    canCancel: status === "pending",
  };
}

/** The Teams list's row for a Team. */
function row(name: string): HTMLElement {
  const link = screen.getByRole("link", { name });
  const tr = link.closest("tr");
  if (!tr) throw new Error(`No row for ${name}`);
  return tr;
}

/** The toasts, once one says something. */
async function notifications() {
  const region = await screen.findByRole("region", { name: "Notifications" });
  await waitFor(() => {
    expect(region).not.toBeEmptyDOMElement();
  });
  return region;
}

/** What the Team page loads besides the Team: what needs someone and tab counts. */
function teamPageExtras() {
  return [
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    // What the Team page counts of them: nothing.
    handlers.emptySummary(),
  ];
}

// Avery is a plain member of Fabrikam and an Organization admin of Contoso.
describe("Request to join on the Teams list", () => {
  function useTeams(teams: Team[], org = fabrikam) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(org),
      handlers.teams({ teams }),
    );
  }

  it("shows Request to join, Request pending, or nothing, by the row's Team", async () => {
    useTeams([billing, ledger, payments, payroll]);
    renderApp("/o/fabrikam/teams?mine=false");
    await screen.findByRole("link", { name: "Billing" });

    // Not on it: Request to join.
    expect(
      within(row("Billing")).getByRole("button", { name: "Request to join the Billing Team" }),
    ).toBeInTheDocument();
    expect(within(row("Billing")).queryByText("Request pending")).toBeNull();

    // Asked already: the pending pill and Cancel request.
    expect(within(row("Payroll")).getByText("Request pending")).toBeInTheDocument();
    expect(
      within(row("Payroll")).getByRole("button", {
        name: "Cancel request to join the Payroll Team",
      }),
    ).toBeInTheDocument();
    expect(within(row("Payroll")).queryByRole("button", { name: /^Request to join/ })).toBeNull();

    // On it, as Team owner or Team member: nothing.
    for (const name of ["Payments", "Ledger"]) {
      expect(within(row(name)).queryByRole("button")).toBeNull();
      expect(within(row(name)).queryByText("Request pending")).toBeNull();
    }
  });

  it("doesn't offer Request to join to Organization admins, who add themselves", async () => {
    useTeams([{ ...billing, canManage: true }]);
    renderApp("/o/contoso/teams?mine=false");
    await screen.findByRole("link", { name: "Billing" });
    expect(within(row("Billing")).queryByRole("button")).toBeNull();
    expect(contoso.role).toBe("admin");
  });

  /**
   * Holds the Teams list's requests for its rows until release is called,
   * once hold is: so a test sees what the row shows from the API's
   * answer alone, before the list could load again.
   */
  function holdTeamList() {
    let holding = false;
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams", async ({ request }) => {
        // The list's pages, not a toggle's count.
        if (holding && new URL(request.url).searchParams.get("countOnly") !== "true") await held;
      }),
    );
    return {
      hold: () => {
        holding = true;
      },
      release,
    };
  }

  it("asks to join with a message, then shows the request pending", async () => {
    const teams = [{ ...billing }];
    const sent: unknown[] = [];
    useTeams(teams);
    const list = holdTeamList();
    server.use(
      handlers.createMembershipRequest(membershipRequest(billing, "pending"), (r, p) => {
        expect(p.teamId).toBe(billing.id);
        void r.json().then((b: unknown) => sent.push(b));
        teams[0] = { ...billing, myMembershipRequest: payroll.myMembershipRequest };
      }),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(
      await screen.findByRole("button", { name: "Request to join the Billing Team" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Request to join the Billing Team" });
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: "Message (optional)" }),
      "I'm on call for billing-api.",
    );
    // The row shows the request from the API's answer, without the list
    // loading again, as it pages (lists-at-scale.md §4.5).
    list.hold();
    await userEvent.click(within(dialog).getByRole("button", { name: "Send request" }));

    expect(await notifications()).toHaveTextContent("Asked to join the Billing Team.");
    expect(sent).toEqual([{ message: "I'm on call for billing-api." }]);
    expect(dialog).not.toBeInTheDocument();
    expect(within(row("Billing")).getByText("Request pending")).toBeInTheDocument();
    // Focus moves to what replaced Request to join.
    expect(
      within(row("Billing")).getByRole("button", {
        name: "Cancel request to join the Billing Team",
      }),
    ).toHaveFocus();
    list.release();
  });

  it("sends no message when none is written", async () => {
    const sent: unknown[] = [];
    useTeams([billing]);
    server.use(
      handlers.createMembershipRequest(membershipRequest(billing, "pending"), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(
      await screen.findByRole("button", { name: "Request to join the Billing Team" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Request to join the Billing Team" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    await waitFor(() => {
      expect(sent).toEqual([{}]);
    });
  });

  it("cancels a pending request", async () => {
    const teams = [{ ...payroll }];
    const cancelled: (string | undefined)[] = [];
    useTeams(teams);
    const list = holdTeamList();
    server.use(
      handlers.cancelMembershipRequest(membershipRequest(payroll, "cancelled"), (_r, p) => {
        cancelled.push(p.membershipRequestId);
        teams[0] = { ...payroll, myMembershipRequest: null };
      }),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    const cancel = await screen.findByRole("button", {
      name: "Cancel request to join the Payroll Team",
    });
    list.hold();
    await userEvent.click(cancel);
    expect(await notifications()).toHaveTextContent(
      "Cancelled your request to join the Payroll Team.",
    );
    expect(cancelled).toEqual([payroll.myMembershipRequest?.id]);
    const ask = within(row("Payroll")).getByRole("button", {
      name: "Request to join the Payroll Team",
    });
    expect(ask).toHaveFocus();
    expect(within(row("Payroll")).queryByText("Request pending")).toBeNull();
    list.release();
  });

  it("narrows a row put in place as it is now, while a search is out", async () => {
    const teams = [{ ...payroll }];
    useTeams(teams);
    const list = holdTeamList();
    server.use(
      handlers.cancelMembershipRequest(membershipRequest(payroll, "cancelled"), () => {
        teams[0] = { ...payroll, myMembershipRequest: null };
      }),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    const cancel = await screen.findByRole("button", {
      name: "Cancel request to join the Payroll Team",
    });
    // Neither the list's check nor the search is answered: the row is put
    // in place from the API's answer alone, and the search narrows the rows
    // on screen.
    list.hold();
    await userEvent.click(cancel);
    expect(await notifications()).toHaveTextContent(
      "Cancelled your request to join the Payroll Team.",
    );
    await userEvent.type(screen.getByRole("searchbox", { name: "Search Teams" }), "pay");
    await screen.findByRole("img", { name: "Searching" });
    expect(within(row("Payroll")).queryByText("Request pending")).toBeNull();
    expect(
      within(row("Payroll")).getByRole("button", { name: "Request to join the Payroll Team" }),
    ).toBeInTheDocument();
    list.release();
  });

  /** 25 Teams Avery is on, so the Team after them is on the second page. */
  const firstPage: Team[] = Array.from({ length: 25 }, (_, i) => ({
    ...ledger,
    id: `a0a0a0a0-0000-4000-8000-1000000000${String(i).padStart(2, "0")}`,
    name: `Team ${String(i + 1).padStart(2, "0")}`,
  }));

  it("shows a request made elsewhere once asking again is refused (409), with two pages shown", async () => {
    const teams = [...firstPage, billing];
    const asked: string[] = [];
    useTeams(teams);
    server.use(
      // Asked meanwhile, from another tab.
      http.post("*/api/v1/orgs/:orgSlug/teams/:teamId/membership-requests", () => {
        teams[25] = { ...billing, myMembershipRequest: payroll.myMembershipRequest };
        return HttpResponse.json(
          {
            code: "membership_request_pending",
            message: "You've already asked to join this Team.",
          },
          { status: 409 },
        );
      }),
      handlers.teamsById([{ ...billing, myMembershipRequest: payroll.myMembershipRequest }], (id) =>
        asked.push(id),
      ),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(await screen.findByRole("button", { name: "Show 1 more" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "Request to join the Billing Team" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Request to join the Billing Team" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("already asked");
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    // The row says so, though the list's check reads only its first page.
    await waitFor(() => {
      expect(within(row("Billing")).getByText("Request pending")).toBeInTheDocument();
    });
    expect(
      within(row("Billing")).queryByRole("button", { name: "Request to join the Billing Team" }),
    ).toBeNull();
    expect(asked).toEqual([billing.id]);
  });

  it("shows a request decided elsewhere once cancelling it fails, with two pages shown", async () => {
    const teams = [...firstPage, payroll];
    const asked: string[] = [];
    // Approved meanwhile: Avery is a Team member now.
    const approved: Team = { ...payroll, myRole: "member", myMembershipRequest: null };
    useTeams(teams);
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/membership-requests/:membershipRequestId/cancel", () => {
        teams[25] = approved;
        return HttpResponse.json(
          { code: "membership_request_decided", message: "This request was approved meanwhile." },
          { status: 409 },
        );
      }),
      handlers.teamsById([approved], (id) => asked.push(id)),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(await screen.findByRole("button", { name: "Show 1 more" }));
    await userEvent.click(
      await screen.findByRole("button", { name: "Cancel request to join the Payroll Team" }),
    );
    expect(await notifications()).toHaveTextContent("Couldn’t cancel the request.");
    await waitFor(() => {
      expect(within(row("Payroll")).queryByText("Request pending")).toBeNull();
    });
    expect(within(row("Payroll")).queryByRole("button")).toBeNull();
    expect(asked).toEqual([payroll.id]);
  });

  it("says in the dialog when you've already asked (409)", async () => {
    const message =
      "You've already asked to join this Team. Wait for one of its Team owners to decide, or cancel your request and ask again.";
    useTeams([billing]);
    server.use(
      handlers.createMembershipRequestFails(409, "membership_request_pending", message),
      // Refused, it loads the Team again, to show it as it is now.
      handlers.teamsById([{ ...billing, myMembershipRequest: payroll.myMembershipRequest }]),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(
      await screen.findByRole("button", { name: "Request to join the Billing Team" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Request to join the Billing Team" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(message);
  });

  it("says in the dialog when you've asked too often (429)", async () => {
    const message =
      "You've submitted 10 requests, claim requests and Membership requests together, in this Organization in the last hour, and each sends email. Try again in 30 minutes, or ask an Organization admin or Team owner directly.";
    useTeams([billing]);
    server.use(
      handlers.createMembershipRequestFails(429, "membership_requests_rate_limited", message),
    );
    renderApp("/o/fabrikam/teams?mine=false");
    await userEvent.click(
      await screen.findByRole("button", { name: "Request to join the Billing Team" }),
    );
    const dialog = screen.getByRole("dialog", { name: "Request to join the Billing Team" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Send request" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(message);
    // The dialog stays open, so the message can be sent later.
    expect(within(dialog).getByRole("button", { name: "Send request" })).toBeEnabled();
  });
});

describe("Request to join on the Team page", () => {
  it("is the header's primary action for someone outside the Team", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(billing),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${billing.id}`);
    const ask = await screen.findByRole("button", { name: "Request to join the Billing Team" });
    expect(ask.className).toContain("bg-accent");
    expect(screen.queryByText("Request pending")).toBeNull();
  });

  it("shows the request pending, with Cancel request, once asked", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(payroll),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${payroll.id}`);
    expect(
      await screen.findByRole("button", { name: "Cancel request to join the Payroll Team" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Request pending")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Request to join/ })).toBeNull();
  });

  it("isn't there for the Team's own members", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.team(ledger),
      handlers.teamMembers({ members: [] }),
      ...teamPageExtras(),
    );
    renderApp(`/o/fabrikam/teams/${ledger.id}`);
    await screen.findByRole("table", { name: "Members of Ledger" });
    expect(screen.queryByRole("button", { name: /^Request to join/ })).toBeNull();
    expect(screen.queryByText("Request pending")).toBeNull();
  });
});
