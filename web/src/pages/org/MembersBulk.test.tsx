import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { BulkAction, Invitation, Member, Team, TeamMember } from "../../api/client";
import { contoso, fabrikam, handlers, summary, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Members in bulk (slice 8 of docs/design/proposals/bulk-actions.md):
// Remove from a Team's Members tab, Remove from the Organization's Members,
// and Resend and Revoke from its Invitations, each with the selection bar,
// the confirm dialog and its phrase, and the line above the list.

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const blake = { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" };
const dana = { id: "d0d0d0d0-0000-4000-8000-000000000001", displayName: "Dana Invitee" };
const gale = { id: "d0d0d0d0-0000-4000-8000-000000000002", displayName: "Gale Garcia" };

const bulkId = "f1f1f1f1-0000-4000-8000-000000000001";

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 4,
  owners: [avery],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

function orgMember(a: { id: string; displayName: string }, role: Member["role"]): Member {
  return {
    account: { ...a, email: null, username: null },
    role,
    joinedAt: "2026-11-01T09:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

function teamMember(a: { id: string; displayName: string }, role: TeamMember["role"]): TeamMember {
  return {
    account: { ...a, email: null, username: null },
    role,
    addedAt: "2026-11-15T12:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

function invitation(n: number, email: string, status: Invitation["status"]): Invitation {
  return {
    id: `e0e0e0e0-0000-4000-8000-${String(n).padStart(12, "0")}`,
    email,
    status,
    invitedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
    createdAt: "2026-11-15T12:00:00Z",
    sentAt: "2026-11-15T12:00:00Z",
    expiresAt: "2026-11-29T12:00:00Z",
    respondedAt: status === "pending" ? null : "2026-11-16T12:00:00Z",
  };
}

/** A bulk action of action, prepared, with counts and over over it. */
function bulk(
  action: BulkAction["action"],
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: bulkId,
    action,
    status: "prepared",
    preparedBy: avery.id,
    preparedByName: "Avery Operator",
    preparedAt: new Date().toISOString(),
    expiresAt: new Date(Date.now() + 15 * 60_000).toISOString(),
    selection: { kind: "ids", ids: 2 },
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
    skipped: [],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    confirmPhrase: undefined,
    estimatedSeconds: 0,
    ...over,
  };
}

/** The prepare and start requests, with their bodies, answered as given. */
function serveBulk(
  prepared: BulkAction,
  started: BulkAction = { ...prepared, status: "running", startedAt: new Date().toISOString() },
) {
  const asked: { prepare: unknown[]; start: unknown[] } = { prepare: [], start: [] };
  server.use(
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions", async ({ request }) => {
      asked.prepare.push(await request.json());
      return HttpResponse.json(prepared, { status: 201 });
    }),
    http.post("*/api/v1/orgs/:orgSlug/bulk-actions/:id/start", async ({ request }) => {
      asked.start.push(await request.json());
      return HttpResponse.json(started, { status: 202 });
    }),
    http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(started)),
  );
  return asked;
}

const members = {
  members: [orgMember(avery, "admin"), orgMember(blake, "member"), orgMember(dana, "member")],
};

const invitations = {
  invitations: [
    invitation(1, "kim@adatum.example", "pending"),
    invitation(2, "lee@adatum.example", "expired"),
    invitation(3, "max@adatum.example", "accepted"),
  ],
};

function showMembers(path = "/o/contoso/members") {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.members(members),
    handlers.invitations(invitations),
  );
  return renderApp(path);
}

/** The Team digest the Team page's rail shows. */
const digest = {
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
} as const;

/** The table a row's box is in, once its rows are there. */
async function tableOf(box: string): Promise<HTMLElement> {
  const found = await screen.findByRole("checkbox", { name: box });
  const table = found.closest("table");
  if (!table) throw new Error("the box isn't in a table");
  return table;
}

const toolbar = (name: string) => screen.getByRole("toolbar", { name });

describe("removing members from the Organization in bulk", () => {
  it("offers Remove for the rows ticked but the person's own, with how many", async () => {
    showMembers();
    const table = await tableOf("Select Dana Invitee");
    // Only your own row: nothing in the bar applies to it.
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Avery Operator" }));
    const bar = toolbar("Actions for the selected members");
    expect(within(bar).queryByRole("button", { name: /^Remove/ })).not.toBeInTheDocument();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Blake Member" }));
    expect(within(bar).getByRole("button", { name: "Remove 1 of 2…" })).toBeVisible();
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Dana Invitee" }));
    expect(within(bar).getByRole("button", { name: "Remove 2 of 3…" })).toBeVisible();
  });

  it("prepares all that match the search, says what happens, and asks for the phrase", async () => {
    const asked = serveBulk(
      bulk(
        "members.remove",
        {
          confirmPhrase: "remove 2 members",
          skipped: [
            {
              reason: "self",
              asItRan: false,
              message: "That's you. To leave the Organization, remove yourself from your own row.",
              count: 1,
            },
          ],
        },
        { total: 3, skipped: 1, waiting: 2 },
      ),
    );
    showMembers();
    const table = await tableOf("Select Dana Invitee");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    const bar = toolbar("Actions for the selected members");
    await userEvent.click(within(bar).getByRole("button", { name: /^Remove/ }));

    const dialog = await screen.findByRole("dialog", { name: "Remove 2 members" });
    const phrase = await within(dialog).findByRole("textbox", {
      name: /Type remove 2 members to confirm/,
    });
    expect(asked.prepare).toEqual([
      {
        action: "members.remove",
        selection: {
          ids: [avery.id, blake.id, dana.id],
        },
      },
    ]);
    expect(dialog).toHaveTextContent(
      "They each lose access to this Organization and leave every Team they’re on, and their pending requests to join Teams are cancelled. You can invite them again.",
    );
    expect(dialog).toHaveTextContent("1 of the 3 selected is skipped");
    expect(dialog).toHaveTextContent("That's you.");
    expect(phrase).toHaveFocus();
    const verb = within(dialog).getByRole("button", { name: "Remove 2 members" });
    expect(verb).toHaveAttribute("aria-disabled", "true");
    await userEvent.type(phrase, "Remove 2 MEMBERS");
    await userEvent.click(verb);
    await waitFor(() => {
      expect(asked.start).toEqual([{ confirm: "Remove 2 MEMBERS" }]);
    });
    expect(await screen.findByText("Removing members from the Organization.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "See each result" })).toHaveAttribute(
      "href",
      `/o/contoso/members/bulk-actions/${bulkId}`,
    );
  });

  it("selects all that match the search, less those unticked", async () => {
    const many = {
      members: Array.from({ length: 30 }, (_, i) =>
        orgMember(
          {
            id: `d0d0d0d0-0000-4000-8000-${String(100 + i).padStart(12, "0")}`,
            displayName: `Pat Person ${String(i)}`,
          },
          "member",
        ),
      ),
    };
    const asked = serveBulk(bulk("members.remove", { confirmPhrase: "remove 29 members" }));
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(many),
      handlers.invitations(invitations),
    );
    renderApp("/o/contoso/members?q=pat");
    const table = await tableOf("Select Pat Person 0");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 25 shown" }));
    const bar = toolbar("Actions for the selected members");
    await userEvent.click(
      within(bar).getByRole("button", { name: "Select all 30 that match “pat”" }),
    );
    expect(bar).toHaveTextContent("All 30 that match “pat” are selected.");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Pat Person 0" }));
    expect(bar).toHaveTextContent("29 of 30 that match “pat” are selected.");
    // With all that match, the browser can't count: no count on the button.
    await userEvent.click(within(bar).getByRole("button", { name: "Remove…" }));
    await screen.findByRole("dialog");
    expect(asked.prepare).toEqual([
      {
        action: "members.remove",
        selection: {
          memberQuery: { q: "pat" },
          except: ["d0d0d0d0-0000-4000-8000-000000000100"],
        },
      },
    ]);
  });
});

describe("resending and revoking Invitations in bulk", () => {
  it("offers Resend, then Revoke, for those still open, with how many", async () => {
    showMembers("/o/contoso/members?tab=invitations");
    const table = await tableOf("Select the Invitation to kim@adatum.example");
    await userEvent.click(
      within(table).getByRole("checkbox", { name: "Select the Invitation to max@adatum.example" }),
    );
    const bar = toolbar("Actions for the selected Invitations");
    // Accepted: neither applies.
    expect(within(bar).queryAllByRole("button", { name: /^(Resend|Revoke)/ })).toHaveLength(0);
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    const buttons = within(bar)
      .getAllByRole("button")
      .map((b) => b.textContent);
    expect(buttons.slice(-2)).toEqual(["Resend 2 of 3…", "Revoke 2 of 3…"]);
  });

  it("asks for the phrase, says each is emailed on its own, and starts it", async () => {
    const asked = serveBulk(
      bulk(
        "invitations.resend",
        {
          confirmPhrase: "resend 2 Invitations",
          skipped: [{ reason: "answered", asItRan: false, message: "Already accepted.", count: 1 }],
        },
        { total: 3, skipped: 1, waiting: 2 },
      ),
    );
    showMembers("/o/contoso/members?tab=invitations");
    const table = await tableOf("Select the Invitation to kim@adatum.example");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 3 shown" }));
    await userEvent.click(
      within(toolbar("Actions for the selected Invitations")).getByRole("button", {
        name: "Resend 2 of 3…",
      }),
    );
    const dialog = await screen.findByRole("dialog", { name: "Resend 2 Invitations" });
    expect(dialog).toHaveTextContent(
      "Each can be accepted for 14 days from now. Each is emailed again, on its own, to its own address, once it’s done.",
    );
    expect(dialog).toHaveTextContent("Already accepted.");
    const phrase = await within(dialog).findByRole("textbox", {
      name: /Type resend 2 Invitations to confirm/,
    });
    await userEvent.type(phrase, "resend 2 invitations{Enter}");
    await waitFor(() => {
      expect(asked.start).toEqual([{ confirm: "resend 2 invitations" }]);
    });
    expect(asked.prepare).toEqual([
      {
        action: "invitations.resend",
        selection: { ids: invitations.invitations.map((i) => i.id) },
      },
    ]);
    expect(await screen.findByText("Resending Invitations.")).toBeInTheDocument();
  });

  it("says none can be revoked, and why, with no verb", async () => {
    serveBulk(
      bulk(
        "invitations.revoke",
        {
          skipped: [{ reason: "answered", asItRan: false, message: "Already accepted.", count: 1 }],
        },
        { total: 1, skipped: 1, waiting: 0 },
      ),
    );
    showMembers("/o/contoso/members?tab=invitations");
    const table = await tableOf("Select the Invitation to kim@adatum.example");
    await userEvent.click(
      within(table).getByRole("checkbox", { name: "Select the Invitation to kim@adatum.example" }),
    );
    await userEvent.click(
      within(toolbar("Actions for the selected Invitations")).getByRole("button", {
        name: "Revoke…",
      }),
    );
    const dialog = await screen.findByRole("dialog", {
      name: "None of the 1 selected can be revoked",
    });
    expect(within(dialog).queryByRole("button", { name: /^Revoke/ })).not.toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Close" })).toBeVisible();
  });
});

describe("removing a Team's members in bulk", () => {
  function showTeam(team: Team, list: TeamMember[], bulks: BulkAction[] = []) {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(team.canManage ? contoso : fabrikam),
      handlers.team(team),
      handlers.teamMembers({ members: list }),
      handlers.myBulkActions(bulks),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
      handlers.appRegistrationSummary(summary()),
      handlers.teamDigest(digest),
    );
    return renderApp(`/o/${team.canManage ? "contoso" : "fabrikam"}/teams/${team.id}`);
  }
  const list = [
    teamMember(avery, "owner"),
    teamMember(blake, "member"),
    teamMember(dana, "member"),
    teamMember(gale, "member"),
  ];

  it("lets its Team owner remove the rows ticked, for the Team", async () => {
    const asked = serveBulk(
      bulk(
        "team_members.remove",
        { confirmPhrase: "remove 2 members", teamId: payments.id, teamName: "Payments" },
        { total: 2, skipped: 0, waiting: 2 },
      ),
    );
    showTeam(payments, list);
    const table = await tableOf("Select Blake Member");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Blake Member" }));
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select Gale Garcia" }));
    await userEvent.click(
      within(toolbar("Actions for the selected members")).getByRole("button", {
        name: "Remove…",
      }),
    );
    const dialog = await screen.findByRole("dialog", { name: "Remove 2 members" });
    expect(dialog).toHaveTextContent("They each leave the Payments Team. You can add them back.");
    expect(asked.prepare).toEqual([
      {
        action: "team_members.remove",
        selection: { teamId: payments.id, ids: [blake.id, gale.id] },
      },
    ]);
  });

  it("selects all that match for the Team", async () => {
    const many = Array.from({ length: 30 }, (_, i) =>
      teamMember(
        {
          id: `d0d0d0d0-0000-4000-8000-${String(200 + i).padStart(12, "0")}`,
          displayName: `Pat Person ${String(i)}`,
        },
        "member",
      ),
    );
    const asked = serveBulk(bulk("team_members.remove", { confirmPhrase: "remove 30 members" }));
    showTeam(payments, many);
    const table = await tableOf("Select Pat Person 0");
    await userEvent.click(within(table).getByRole("checkbox", { name: "Select all 25 shown" }));
    const bar = toolbar("Actions for the selected members");
    await userEvent.click(within(bar).getByRole("button", { name: "Select all 30 members" }));
    await userEvent.click(within(bar).getByRole("button", { name: "Remove…" }));
    await screen.findByRole("dialog");
    expect(asked.prepare).toEqual([
      {
        action: "team_members.remove",
        selection: { teamId: payments.id, memberQuery: {}, except: [] },
      },
    ]);
  });

  it("has no boxes for a Team member who doesn't manage it", async () => {
    showTeam({ ...payments, myRole: "member", canManage: false, owners: [blake] }, list);
    const row = await screen.findByRole("row", { name: /Blake Member/ });
    const table = row.closest("table");
    expect(table).not.toBeNull();
    expect(within(table as HTMLElement).queryByRole("checkbox")).not.toBeInTheDocument();
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
  });

  it("says how it ended, above the Team's members, linking its result under the Team", async () => {
    const ended = bulk(
      "team_members.remove",
      {
        status: "finished",
        teamId: payments.id,
        teamName: "Payments",
        startedAt: new Date().toISOString(),
        endedAt: new Date().toISOString(),
        skipped: [
          {
            reason: "last_team_owner",
            asItRan: true,
            message:
              "The Payments Team's last Team owner. Remove them on their own, from their row, to choose who takes over.",
            count: 1,
          },
        ],
      },
      { total: 4, skipped: 1, waiting: 0, done: 3 },
    );
    server.use(http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(ended)));
    showTeam(payments, list, [ended]);
    expect(await screen.findByText("Removed 3 members from the Payments Team.")).toBeVisible();
    expect(
      screen.getAllByText(
        /1 was skipped: removing them too would have left the Payments Team with no Team owner\./,
      )[0],
    ).toBeVisible();
    expect(screen.getByRole("link", { name: "See each result" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${payments.id}/bulk-actions/${bulkId}`,
    );
  });
});

describe("a Remove's result page", () => {
  it("names each member, unlinked, under Members, from the list it came from", async () => {
    const ended = bulk(
      "members.remove",
      {
        status: "finished",
        startedAt: "2026-11-29T14:05:00Z",
        endedAt: "2026-11-29T14:05:02Z",
        selection: { kind: "query", memberQuery: { q: "pat" }, except: 0 },
      },
      { total: 2, skipped: 0, waiting: 0, done: 2 },
    );
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", () =>
        HttpResponse.json({
          items: [
            {
              position: 1,
              objectId: blake.id,
              name: "Blake Member",
              state: "done",
              message: "Removed from the Organization.",
              deletedKeyIds: [],
              attempts: 1,
            },
          ],
          nextCursor: null,
        }),
      ),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id", () => HttpResponse.json(ended)),
    );
    renderApp(`/o/contoso/members/bulk-actions/${bulkId}`);
    expect(await screen.findByRole("heading", { name: "Remove members" })).toBeVisible();
    expect(
      screen
        .getAllByRole("link", { name: "Members" })
        .some((l) => l.getAttribute("href") === "/o/contoso/members?q=pat"),
    ).toBe(true);
    await screen.findByText("Removed from the Organization.");
    const rows = screen.getByRole("table", { name: "Each row of the bulk action" });
    expect(within(rows).getByRole("columnheader", { name: "Member" })).toBeInTheDocument();
    expect(within(rows).getByText("Blake Member")).toBeVisible();
    expect(within(rows).queryByRole("link", { name: "Blake Member" })).not.toBeInTheDocument();
    expect(rows).toHaveTextContent("Removed from the Organization.");
  });

  it("tries a Team's failed rows again for the same Team", async () => {
    const ended = bulk(
      "team_members.remove",
      {
        status: "finished",
        teamId: payments.id,
        teamName: "Payments",
        startedAt: "2026-11-29T14:05:00Z",
        endedAt: "2026-11-29T14:05:02Z",
      },
      { total: 1, skipped: 0, waiting: 0, failed: 1 },
    );
    const asked = serveBulk(bulk("team_members.remove", { confirmPhrase: undefined }), ended);
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      http.get("*/api/v1/orgs/:orgSlug/bulk-actions/:id/items", () =>
        HttpResponse.json({
          items: [
            {
              position: 1,
              objectId: gale.id,
              name: "Gale Garcia",
              state: "failed",
              message: "Lookout hit an error it didn't expect each time it tried, so it stopped.",
              deletedKeyIds: [],
              attempts: 4,
            },
          ],
          nextCursor: null,
        }),
      ),
    );
    renderApp(`/o/contoso/teams/${payments.id}/bulk-actions/${bulkId}`);
    await userEvent.click(await screen.findByRole("button", { name: "Try the 1 failed again" }));
    await screen.findByRole("dialog");
    expect(asked.prepare).toEqual([
      { action: "team_members.remove", selection: { teamId: payments.id, ids: [gale.id] } },
    ]);
  });
});
