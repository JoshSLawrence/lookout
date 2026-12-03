import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";

import type { Team, TeamDigest, TeamEmail } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 3,
  owners: [{ id: testMeWithOrgs.account.id, displayName: "Avery Operator" }],
  myRole: "owner",
  canManage: true,
  myMembershipRequest: null,
};

const digest: TeamDigest = {
  cadence: "weekly",
  time: "08:00",
  weekday: "monday",
  monthDay: 1,
  timeZone: "UTC",
  nextDigestAt: "2026-11-23T08:00:00Z",
  canManage: true,
  canSendToSelf: true,
  recipients: 2,
  members: 2,
  membersReceiving: 2,
  extraAddresses: 0,
  sendsToRecipientsLeft: 3,
};

const counts: Omit<TeamEmail, "canManage" | "choices"> = {
  members: 3,
  receiving: { digest: 2, routine: 1, attention: 2 },
};

/** The Team members' choices, as Team owners and Organization admins see them. */
const choices: NonNullable<TeamEmail["choices"]> = [
  {
    account: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
    role: "owner",
    // A Team owner may turn Needs attention off, as any Team member may.
    receives: { digest: true, routine: true, attention: false },
  },
  {
    account: { id: "a1a1a1a1-0000-4000-8000-000000000002", displayName: "Dana Kim" },
    role: "member",
    receives: { digest: false, routine: false, attention: true },
  },
  {
    account: { id: "a1a1a1a1-0000-4000-8000-000000000003", displayName: "Priya Nair" },
    role: "member",
    receives: { digest: true, routine: false, attention: true },
  },
];

function useTeam(team: Team, org = contoso, email?: TeamEmail) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(org),
    handlers.team(team),
    handlers.teamMembers({ members: [] }),
    handlers.members({ members: [] }),
    handlers.teamDigest({ ...digest, canManage: team.canManage }),
    handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    // What the Team page counts of them: nothing.
    handlers.emptySummary(),
  );
  if (email) server.use(handlers.teamEmail(email));
}

async function openNotificationsTab() {
  await userEvent.click(await screen.findByRole("tab", { name: "Notifications" }));
  // The tab's settings form, which has the Team digest.
  const form = await screen.findByRole("form", { name: "Team notifications of Payments" });
  await within(form).findByRole("region", { name: "Team digest" });
}

describe("Who gets this Team’s email", () => {
  it("shows a Team owner each member’s choices, read-only, with the counts", async () => {
    useTeam(payments, contoso, { ...counts, canManage: true, choices });
    renderApp(`/o/contoso/teams/${payments.id}`);
    await openNotificationsTab();
    const card = await screen.findByRole("region", { name: "Who gets this Team’s email" });
    const table = await within(card).findByRole("table", { name: "Team members’ choices" });
    const rows = within(table).getAllByRole("row");
    expect(rows.map((r) => r.textContent)).toEqual([
      "MemberTeam roleTeam digestRoutine updatesNeeds attention",
      "Avery Operator(you)Team ownerOnOnOff",
      "Dana KimTeam memberOffOffOn",
      "Priya NairTeam memberOnOffOn",
      "Receiving2 of 31 of 32 of 3",
    ]);
    // Read-only: only each member changes their own, on their own page.
    expect(within(card).queryByRole("switch")).toBeNull();
    expect(within(card).getByRole("link", { name: "Notifications page" })).toHaveAttribute(
      "href",
      "/o/contoso/notifications",
    );
  });

  it("shows an Organization admin who isn't on the Team the members’ choices too", async () => {
    useTeam({ ...payments, myRole: null, owners: [] }, contoso, {
      ...counts,
      canManage: true,
      choices: choices.slice(1),
    });
    renderApp(`/o/contoso/teams/${payments.id}`);
    await openNotificationsTab();
    const card = await screen.findByRole("region", { name: "Who gets this Team’s email" });
    const table = await within(card).findByRole("table", { name: "Team members’ choices" });
    expect(within(table).getByRole("row", { name: /Dana Kim/ })).toBeInTheDocument();
    expect(table).not.toHaveTextContent("(you)");
  });

  it("shows a Team member only how many get each group", async () => {
    useTeam({ ...payments, myRole: "member", canManage: false }, fabrikam, {
      ...counts,
      canManage: false,
    });
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    await openNotificationsTab();
    const card = await screen.findByRole("region", { name: "Who gets this Team’s email" });
    expect(await within(card).findByText("1 of 3 Team members")).toBeInTheDocument();
    const terms = within(card)
      .getAllByRole("term")
      .map((t) => t.textContent);
    expect(terms).toEqual(["Team digest", "Routine updates", "Needs attention"]);
    expect(
      within(card)
        .getAllByRole("definition")
        .map((d) => d.textContent),
    ).toEqual(["2 of 3 Team members", "1 of 3 Team members", "2 of 3 Team members"]);
    expect(within(card).queryByRole("table")).toBeNull();
    expect(card).not.toHaveTextContent("Dana Kim");
    expect(card).toHaveTextContent(
      "Only Team owners and Organization admins see who turned what off.",
    );
  });

  it("isn't there for an Organization member who isn't on the Team", async () => {
    useTeam({ ...payments, myRole: null, canManage: false }, fabrikam);
    let asked = 0;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/teams/:teamId/email", () => {
        asked++;
        return HttpResponse.json({ code: "team_member_required", message: "" }, { status: 403 });
      }),
    );
    renderApp(`/o/fabrikam/teams/${payments.id}`);
    await openNotificationsTab();
    expect(screen.queryByRole("region", { name: "Who gets this Team’s email" })).toBeNull();
    expect(asked).toBe(0);
  });
});
