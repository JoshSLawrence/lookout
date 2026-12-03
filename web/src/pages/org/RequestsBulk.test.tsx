import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { BulkAction, ClaimRequest, MembershipRequest } from "../../api/client";
import { contoso, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Approve, Deny and Cancel, in bulk, on the Requests view (bulk-actions.md
// slice 6): selection on To decide and Yours, the bar's actions, the
// dialog with its reason and phrase, and the line once it starts.

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const alex = { id: "a1a1a1a1-0000-4000-8000-000000000001", displayName: "Alex Chen" };
const payments = { id: "7e7e7e7e-0000-4000-8000-000000000001", name: "Payments" };

/** The nth pending claim request, submitted a minute after the one before. */
function claimRequest(n: number, over: Partial<ClaimRequest> = {}): ClaimRequest {
  const id = String(n).padStart(12, "0");
  return {
    id: `5e5e5e5e-0000-4000-8000-${id}`,
    appRegistration: {
      id: `c1c1c1c1-0000-4000-8000-${id}`,
      displayName: `payments-batch-${String(n).padStart(2, "0")}`,
      appId: `e1e1e1e1-0000-4000-8000-${id}`,
      entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
    },
    team: payments,
    requestedBy: avery,
    justification: "Payments runs the nightly batch.",
    status: "pending",
    createdAt: new Date(Date.parse("2026-11-15T12:00:00Z") + n * 60_000).toISOString(),
    decidedAt: null,
    decidedBy: null,
    reason: null,
    automatic: false,
    canDecide: true,
    canCancel: false,
    ...over,
  };
}

const membershipRequest: MembershipRequest = {
  id: "6f6f6f6f-0000-4000-8000-000000000001",
  team: payments,
  requestedBy: alex,
  message: "I run the payments batch.",
  status: "pending",
  createdAt: "2026-11-16T13:00:00Z",
  decidedAt: null,
  decidedBy: null,
  reason: null,
  automatic: false,
  canDecide: true,
  canCancel: false,
};

/** A bulk action on requests, prepared, as the server answers it. */
function prepared(over: Partial<BulkAction> = {}, waiting = 30): BulkAction {
  return {
    id: "b0b0b0b0-0000-4000-8000-000000000006",
    action: "requests.approve",
    status: "prepared",
    preparedAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(),
    selection: { kind: "query", requestQuery: { tab: "decide" }, except: 0 },
    counts: {
      total: waiting + 1,
      skipped: 1,
      waiting,
      running: 0,
      done: 0,
      failed: 0,
      notStarted: 0,
    },
    skipped: [
      {
        reason: "not_pending",
        message: "Already denied by Sam Rivera.",
        count: 1,
        asItRan: false,
      },
    ],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    estimatedSeconds: 0,
    confirmPhrase: `approve ${String(waiting)} requests`,
    waitingRequests: { claim: waiting, membership: 0 },
    ...over,
  };
}

/** Serves the Requests view and the bulk actions, recording what's prepared and started. */
function serve(claims: ClaimRequest[], memberships: MembershipRequest[], b: BulkAction) {
  const asked: { prepare: unknown[]; start: unknown[] } = { prepare: [], start: [] };
  const started = { ...b, status: "running" as const, startedAt: new Date().toISOString() };
  let mine: BulkAction[] = [];
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    ...handlers.requests(() => ({ claims, memberships })),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions", () => HttpResponse.json({ bulkActions: mine })),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      asked.prepare.push(await request.json());
      return HttpResponse.json(b, { status: 201 });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request }) => {
      asked.start.push(await request.json());
      mine = [started];
      return HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(started)),
  );
  return asked;
}

const bar = () => screen.getByRole("toolbar", { name: "Actions for the selected requests" });

describe("selecting requests", () => {
  it("approves every request on To decide that matches, with one reason and the phrase", async () => {
    const claims = Array.from({ length: 30 }, (_, i) => claimRequest(i + 1));
    const asked = serve(claims, [], prepared());
    renderApp("/o/contoso/requests");
    const table = await screen.findByRole("table", { name: "Requests to decide", busy: false });

    // Every row has a box, named for it.
    await userEvent.click(
      within(table).getByRole("checkbox", {
        name: "Select the Payments Team’s request for payments-batch-01",
      }),
    );
    expect(bar()).toHaveTextContent("1 selected");
    expect(within(bar()).getByRole("button", { name: "Approve…" })).toBeInTheDocument();
    expect(within(bar()).getByRole("button", { name: "Deny…" })).toBeInTheDocument();

    // The heading's box, then all that match: the tab's query.
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 25 shown" }));
    expect(bar()).toHaveTextContent("All 25 shown are selected.");
    await userEvent.click(within(bar()).getByRole("button", { name: "Select all 30 requests" }));
    expect(bar()).toHaveTextContent("All 30 requests are selected.");
    await userEvent.click(within(bar()).getByRole("button", { name: "Approve…" }));

    const dialog = await screen.findByRole("dialog", { name: "Approve 30 requests" });
    expect(asked.prepare).toEqual([
      { action: "requests.approve", selection: { requestQuery: { tab: "decide" }, except: [] } },
    ]);
    expect(dialog).toHaveTextContent(
      "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied. Each Team’s owners are emailed about their Team’s requests once it’s done.",
    );
    expect(dialog).toHaveTextContent("1 of the 31 selected is skipped");
    expect(dialog).toHaveTextContent("Already denied by Sam Rivera.");
    // The reason comes first, with focus; the verb waits for the phrase.
    const reason = within(dialog).getByRole("textbox", { name: /Reason \(optional\)/ });
    await waitFor(() => {
      expect(reason).toHaveFocus();
    });
    const verb = within(dialog).getByRole("button", { name: "Approve 30 requests" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.type(reason, "Reviewed in November.");
    await userEvent.type(
      within(dialog).getByRole("textbox", { name: /Type approve 30 requests to confirm/ }),
      "Approve 30 requests{Enter}",
    );
    await waitFor(() => {
      expect(asked.start).toEqual([
        { confirm: "Approve 30 requests", reason: "Reviewed in November." },
      ]);
    });
    // Its line, above the tabs, links to the result page under Requests.
    const see = await screen.findByRole("link", { name: "See each result" });
    expect(see).toHaveAttribute(
      "href",
      "/o/contoso/requests/bulk-actions/b0b0b0b0-0000-4000-8000-000000000006",
    );
    expect(screen.getByText("Approving requests.")).toBeInTheDocument();
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
  });

  it("sends the rows ticked by ID, of both kinds", async () => {
    const asked = serve(
      [claimRequest(1)],
      [membershipRequest],
      prepared({ action: "requests.deny", confirmPhrase: "deny 2 requests" }, 2),
    );
    renderApp("/o/contoso/requests");
    const table = await screen.findByRole("table", { name: "Requests to decide", busy: false });
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 2 shown" }));
    // Both may be decided: no count on the buttons.
    expect(within(bar()).getByRole("button", { name: "Deny…" })).toBeInTheDocument();
    await userEvent.click(within(bar()).getByRole("button", { name: "Deny…" }));
    const dialog = await screen.findByRole("dialog", { name: "Deny 2 requests" });
    expect(asked.prepare).toEqual([
      {
        action: "requests.deny",
        selection: { ids: [claimRequest(1).id, membershipRequest.id] },
      },
    ]);
    expect(within(dialog).getByRole("button", { name: "Deny 2 requests" })).toBeInTheDocument();
  });

  it("cancels the person's own from Yours, and keeps them on dismissal", async () => {
    const mine = [1, 2].map((n) => claimRequest(n, { canDecide: false, canCancel: true }));
    serve(
      mine,
      [],
      prepared(
        {
          action: "requests.cancel",
          confirmPhrase: "cancel 2 requests",
          skipped: [],
          selection: { kind: "ids", ids: 2 },
        },
        2,
      ),
    );
    renderApp("/o/contoso/requests?tab=yours");
    const table = await screen.findByRole("table", { name: "Your requests", busy: false });
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 2 shown" }));
    expect(within(bar()).queryByRole("button", { name: /Approve|Deny/ })).not.toBeInTheDocument();
    await userEvent.click(within(bar()).getByRole("button", { name: "Cancel…" }));
    const dialog = await screen.findByRole("dialog", { name: "Cancel 2 requests" });
    expect(dialog).toHaveTextContent(
      "No one will decide them any more, and no one is emailed. You can ask again later.",
    );
    expect(within(dialog).queryByRole("textbox", { name: /Reason/ })).not.toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep requests" }));
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  });

  it("has no boxes on Decided", async () => {
    serve([claimRequest(1, { status: "approved", canDecide: false })], [], prepared());
    renderApp("/o/contoso/requests?tab=decided");
    const table = await screen.findByRole("table", { name: "Decided requests", busy: false });
    expect(within(table).queryByRole("checkbox")).not.toBeInTheDocument();
  });
});
