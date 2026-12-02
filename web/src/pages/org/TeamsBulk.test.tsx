import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { BulkAction, BulkActionItem, Team } from "../../api/client";
import { contoso, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Delete Teams, in bulk (slice 7 of docs/design/proposals/bulk-actions.md):
// the box column and the selection bar on the Teams list, the confirm
// dialog with the table of what goes and its phrase, the line above the
// list, and the result page under Teams.

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };

function team(name: string, i: number, over: Partial<Team> = {}): Team {
  return {
    id: `a0a0a0a0-0000-4000-8000-0000000000${String(i).padStart(2, "0")}`,
    name,
    createdAt: "2026-11-15T12:00:00Z",
    memberCount: 3,
    owners: [avery],
    myRole: "owner",
    canManage: true,
    myMembershipRequest: null,
    ...over,
  };
}

const payments = team("Payments", 1);
const operations = team("Operations", 2);
// One the person doesn't manage.
const billing = team("Legacy Billing", 3, { myRole: null, canManage: false, owners: [] });

const bulkId = "b0b0b0b0-0000-4000-8000-000000000007";

function bulk(
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: bulkId,
    action: "teams.delete",
    status: "prepared",
    preparedBy: avery.id,
    preparedByName: "Avery Operator",
    preparedAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(),
    selection: { kind: "query", teamQuery: { q: "a", mine: false }, except: 0 },
    counts: {
      total: 3,
      skipped: 1,
      waiting: 2,
      running: 0,
      done: 0,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [
      {
        reason: "forbidden",
        asItRan: false,
        message: "Only its Team owners and Organization admins can delete it.",
        count: 1,
      },
    ],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    confirmPhrase: "delete 2 Teams",
    estimatedSeconds: 0,
    teamsTake: { members: 6, claims: 61, bindings: 14, requests: 3 },
    ...over,
  };
}

function item(t: Team, position: number, over: Partial<BulkActionItem> = {}): BulkActionItem {
  return {
    position,
    objectId: t.id,
    name: t.name,
    state: "waiting",
    deletedKeyIds: [],
    attempts: 0,
    ...over,
  };
}

const waitingItems = [
  item(payments, 1, { takes: { members: 4, claims: 40, bindings: 9, requests: 2 } }),
  item(operations, 2, { takes: { members: 2, claims: 21, bindings: 5, requests: 1 } }),
];

/** The Teams list, of teams, as an Organization admin. */
function showTeams(teams: Team[], path = "/o/contoso/teams") {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.teams({ teams }),
  );
  return renderApp(path);
}

/** The prepare, items, start and stop requests, with their bodies, answered as given. */
function serveBulk(
  prepared: BulkAction,
  items: BulkActionItem[] = waitingItems,
  started: BulkAction = { ...prepared, status: "running", startedAt: new Date().toISOString() },
) {
  const asked: { prepare: unknown[]; start: unknown[]; items: string[] } = {
    prepare: [],
    start: [],
    items: [],
  };
  server.use(
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      asked.prepare.push(await request.json());
      return HttpResponse.json(prepared, { status: 201 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", ({ request }) => {
      const url = new URL(request.url);
      asked.items.push(url.search);
      const outcome = url.searchParams.get("outcome");
      const limit = Number(url.searchParams.get("limit") ?? 25);
      const after = Number(url.searchParams.get("cursor") ?? 0);
      const rows = items.filter((i) => outcome === null || i.state === outcome);
      const page = rows.filter((i) => i.position > after).slice(0, limit);
      const last = page.at(-1);
      return HttpResponse.json({
        items: page,
        ...(last && rows.some((i) => i.position > last.position)
          ? { nextCursor: String(last.position) }
          : {}),
      });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request }) => {
      asked.start.push(await request.json());
      return HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(started)),
  );
  return asked;
}

const bar = () => screen.getByRole("toolbar", { name: "Actions for the selected Teams" });

async function teamsTable(): Promise<HTMLElement> {
  const box = await screen.findByRole("checkbox", { name: "Select Payments" });
  const table = box.closest("table");
  if (!table) throw new Error("the box isn't in a table");
  return table;
}

describe("selecting Teams", () => {
  it("offers Delete, a red ghost, for the Teams the person manages, with how many", async () => {
    showTeams([payments, operations, billing]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Payments" }));
    expect(within(bar()).getByRole("button", { name: "Delete…" })).toBeVisible();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Legacy Billing" }));
    expect(within(bar()).getByRole("button", { name: "Delete 1 of 2…" })).toBeVisible();
    expect(bar()).toHaveTextContent("2 selected");
  });

  it("offers no Delete when the person manages none of those selected", async () => {
    showTeams([payments, billing]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Legacy Billing" }));
    expect(bar()).toHaveTextContent("1 selected");
    expect(within(bar()).queryByRole("button", { name: /Delete/ })).not.toBeInTheDocument();
  });

  it("selects every Team that matches the search, by the list's own query", async () => {
    const asked = serveBulk(bulk());
    const many = Array.from({ length: 30 }, (_, i) => team(`Payments ${String(i + 10)}`, i + 10));
    showTeams([...many, billing], "/o/contoso/teams?q=payments");
    const table = await screen
      .findByRole("checkbox", { name: "Select Payments 10" })
      .then((b) => b.closest("table"));
    if (!table) throw new Error("no table");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 25 shown" }));
    await userEvent.click(
      within(bar()).getByRole("button", { name: "Select all 30 that match “payments”" }),
    );
    expect(bar()).toHaveTextContent("All 30 that match “payments” are selected.");
    await userEvent.click(within(bar()).getByRole("button", { name: "Delete…" }));
    await screen.findByRole("dialog", { name: "Delete 2 Teams" });
    expect(asked.prepare).toEqual([
      {
        action: "teams.delete",
        selection: { teamQuery: { q: "payments", mine: false }, except: [] },
      },
    ]);
  });
});

describe("the Delete dialog", () => {
  it("says what the Teams take with them, lists each, and asks for the phrase", async () => {
    const asked = serveBulk(bulk());
    showTeams([payments, operations, billing]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Delete 2 of 3…" }));

    const dialog = await screen.findByRole("dialog", { name: "Delete 2 Teams" });
    expect(asked.prepare).toEqual([
      {
        action: "teams.delete",
        selection: { ids: [payments.id, operations.id, billing.id] },
      },
    ]);
    expect(dialog).toHaveTextContent(
      "This ends their 6 memberships, releases the 61 app registrations they claim, deleting the 14 Rotation bindings on them, and cancels their 3 pending requests. Nothing changes in Entra or Key Vault. This can’t be undone.",
    );
    // The table of what goes: each Team with its counts.
    const goes = await within(dialog).findByRole("table", { name: "The 2 Teams to delete" });
    const rows = within(goes).getAllByRole("row");
    expect(rows.map((r) => r.textContent)).toEqual([
      "TeamMembersClaimsRotation bindings",
      "Payments4409",
      "Operations2215",
    ]);
    expect(asked.items).toEqual(["?limit=100&outcome=waiting"]);
    expect(dialog).toHaveTextContent("1 of the 3 selected is skipped");
    expect(dialog).toHaveTextContent("Only its Team owners and Organization admins can delete it.");

    const phrase = within(dialog).getByRole("textbox", { name: /Type delete 2 Teams to confirm/ });
    expect(phrase).toHaveFocus();
    const verb = within(dialog).getByRole("button", { name: "Delete 2 Teams" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.click(verb);
    expect(asked.start).toEqual([]);
    await userEvent.type(phrase, "Delete 2 teams");
    expect(verb).not.toHaveAttribute("aria-disabled");
    await userEvent.keyboard("{Enter}");
    await waitFor(() => {
      expect(asked.start).toEqual([{ confirm: "Delete 2 teams" }]);
    });
    // The line counts the Teams done, and links to their result under Teams.
    expect(await screen.findByText("Deleting Teams.")).toBeVisible();
    expect(screen.getAllByText(/0 of 2 Teams done\./)[0]).toBeVisible();
    expect(screen.getByRole("link", { name: "See each result" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/bulk-actions/${bulkId}`,
    );
  });

  it("asks for one Team's name, exactly, as Delete Team does", async () => {
    const asked = serveBulk(
      bulk(
        {
          skipped: [],
          confirmPhrase: "Payments",
          teamsTake: { members: 4, claims: 1, bindings: 0, requests: 0 },
        },
        { total: 1, skipped: 0, waiting: 1 },
      ),
      [item(payments, 1, { takes: { members: 4, claims: 1, bindings: 0, requests: 0 } })],
    );
    showTeams([payments, operations]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Payments" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Delete…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete the Payments Team" });
    expect(dialog).toHaveTextContent(
      "This ends its 4 memberships and releases the 1 app registration it claims. Nothing changes in Entra or Key Vault. This can’t be undone.",
    );
    const phrase = await within(dialog).findByRole("textbox", { name: /Type Payments to confirm/ });
    const verb = within(dialog).getByRole("button", { name: "Delete Team" });
    await userEvent.type(phrase, "payments");
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.clear(phrase);
    await userEvent.type(phrase, "Payments");
    expect(verb).not.toHaveAttribute("aria-disabled");
    await userEvent.click(verb);
    await waitFor(() => {
      expect(asked.start).toEqual([{ confirm: "Payments" }]);
    });
  });

  it("reads 100 Teams at a time, and shows more on asking", async () => {
    const many = Array.from({ length: 130 }, (_, i) =>
      item(team(`Team ${String(i + 1)}`, i + 1), i + 1, {
        takes: { members: 1, claims: 0, bindings: 0, requests: 0 },
      }),
    );
    const asked = serveBulk(
      bulk(
        {
          skipped: [],
          confirmPhrase: "delete 130 Teams",
          teamsTake: { members: 130, claims: 0, bindings: 0, requests: 0 },
        },
        { total: 130, skipped: 0, waiting: 130 },
      ),
      many,
    );
    showTeams([payments, operations]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 2 shown" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Delete…" }));
    const dialog = await screen.findByRole("dialog", { name: "Delete 130 Teams" });
    expect(dialog).toHaveTextContent("This ends their 130 memberships. This can’t be undone.");
    const goes = await within(dialog).findByRole("table", { name: "The 130 Teams to delete" });
    await waitFor(() => {
      expect(within(goes).getAllByRole("row")).toHaveLength(101);
    });
    expect(dialog).toHaveTextContent("Showing 100 of 130.");
    await userEvent.click(within(dialog).getByRole("button", { name: "Show 30 more" }));
    await waitFor(() => {
      expect(within(goes).getAllByRole("row")).toHaveLength(131);
    });
    expect(asked.items).toEqual([
      "?limit=100&outcome=waiting",
      "?limit=100&outcome=waiting&cursor=100",
    ]);
    expect(within(dialog).queryByRole("button", { name: /more$/ })).not.toBeInTheDocument();
  });

  it("says none can be deleted, and why, with no verb", async () => {
    serveBulk(
      bulk(
        {
          confirmPhrase: undefined,
          teamsTake: { members: 0, claims: 0, bindings: 0, requests: 0 },
        },
        { total: 1, skipped: 1, waiting: 0 },
      ),
      [],
    );
    showTeams([payments, billing]);
    const table = await teamsTable();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 2 shown" }));
    await userEvent.click(within(bar()).getByRole("button", { name: "Delete 1 of 2…" }));
    const dialog = await screen.findByRole("dialog", {
      name: "None of the 1 selected can be deleted",
    });
    expect(dialog).toHaveTextContent("Only its Team owners and Organization admins can delete it.");
    expect(within(dialog).queryByRole("table")).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeVisible();
    expect(within(dialog).queryByRole("button", { name: /^Delete/ })).not.toBeInTheDocument();
  });
});

describe("a Delete's result page", () => {
  it("is under Teams, and links a Team only while it may still be there", async () => {
    const ended = bulk(
      {
        status: "finished",
        startedAt: new Date().toISOString(),
        endedAt: new Date().toISOString(),
        confirmPhrase: undefined,
        selection: { kind: "query", teamQuery: { q: "a", mine: true }, except: 0 },
      },
      { waiting: 0, done: 1, failed: 1 },
    );
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(ended)),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", () =>
        HttpResponse.json({
          items: [
            item(payments, 1, { state: "done", message: "Deleted." }),
            item(operations, 2, {
              state: "failed",
              message:
                "The person who started this bulk action is no longer a Team owner of the Operations Team or an Organization admin, so Lookout left it.",
            }),
            item(billing, 3, {
              state: "skipped",
              reason: "forbidden",
              message: "Only its Team owners and Organization admins can delete it.",
            }),
          ],
        }),
      ),
    );
    renderApp(`/o/contoso/teams/bulk-actions/${bulkId}`);
    expect(await screen.findByRole("heading", { name: "Delete Teams" })).toBeVisible();
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Teams" })).toHaveAttribute(
      "href",
      "/o/contoso/teams",
    );
    const failedLink = await screen.findByRole("link", { name: "Operations" });
    const rows = failedLink.closest("table");
    if (!rows) throw new Error("the row isn't in a table");
    expect(within(rows).getByText("Payments")).toBeVisible();
    // Deleted, it has no page.
    expect(within(rows).queryByRole("link", { name: "Payments" })).not.toBeInTheDocument();
    expect(within(rows).getByRole("link", { name: "Operations" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${operations.id}`,
    );
    expect(within(rows).getByRole("link", { name: "Legacy Billing" })).toBeVisible();
    expect(screen.getByText(/· from/).parentElement).toHaveTextContent(
      "· from Teams · Your Teams · “a”",
    );
  });
});
