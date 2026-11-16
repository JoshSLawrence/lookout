import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { Member, OwnershipTransfer, Team, TeamMember } from "../../api/client";
import { contoso, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const avery = { id: testMeWithOrgs.account.id, displayName: "Avery Operator" };
const dana = { id: "d0d0d0d0-0000-4000-8000-000000000001", displayName: "Dana Invitee" };
const blake = { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" };

const payments: Team = {
  id: "a0a0a0a0-0000-4000-8000-000000000001",
  name: "Payments",
  createdAt: "2026-11-15T12:00:00Z",
  memberCount: 2,
  owners: [avery],
  myRole: "owner",
  canManage: true,
};

function teamMember(a: { id: string; displayName: string }, role: TeamMember["role"]): TeamMember {
  return {
    account: { ...a, email: null, username: null },
    role,
    addedAt: "2026-11-15T12:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

function orgMember(a: { id: string; displayName: string }, role: Member["role"]): Member {
  return {
    account: { ...a, email: null, username: null },
    role,
    joinedAt: "2026-11-01T09:00:00Z",
    lastSignInAt: "2026-11-14T08:30:00Z",
  };
}

const orgMembers = {
  members: [orgMember(avery, "admin"), orgMember(blake, "member"), orgMember(dana, "member")],
};

describe("Teams", () => {
  it("lists Teams and creates one", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.teams({ teams: [{ ...payments, myRole: null }] }),
      handlers.createTeam(
        { ...payments, id: "a0a0a0a0-0000-4000-8000-000000000002", name: "Billing" },
        (r) => {
          void r.json().then((b: unknown) => sent.push(b));
        },
      ),
      handlers.team({ ...payments, id: "a0a0a0a0-0000-4000-8000-000000000002", name: "Billing" }),
      handlers.teamMembers({ members: [teamMember(avery, "owner")] }),
      handlers.members(orgMembers),
    );
    renderApp("/o/contoso/teams");
    const row = (await screen.findByRole("link", { name: "Payments" })).closest("tr");
    if (!row) throw new Error("no row for Payments");
    expect(within(row).getByText("Avery Operator")).toBeInTheDocument();
    expect(within(row).getByText("—")).toBeInTheDocument();

    await userEvent.type(screen.getByRole("textbox", { name: "Team name" }), "Billing");
    await userEvent.click(screen.getByRole("button", { name: "Create Team" }));
    expect(await screen.findByRole("heading", { name: "Billing" })).toBeInTheDocument();
    expect(sent).toEqual([{ name: "Billing" }]);
    expect(window.location.pathname).toBe("/o/contoso/teams/a0a0a0a0-0000-4000-8000-000000000002");
  });

  it("asks for a replacement before demoting the last Team owner", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.team(payments),
      handlers.teamMembers({ members: [teamMember(avery, "owner"), teamMember(dana, "member")] }),
      handlers.members(orgMembers),
      handlers.setTeamMemberRole(teamMember(avery, "member"), (r) => {
        void r.json().then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/teams/${payments.id}`);
    expect(await screen.findByRole("heading", { name: "Payments" })).toBeInTheDocument();
    // Members show their last sign-in.
    const danaRow = (await screen.findByText("Dana Invitee")).closest("tr");
    if (!danaRow) throw new Error("no row for Dana");
    expect(within(danaRow).getByRole("time")).toHaveAttribute("datetime", "2026-11-14T08:30:00Z");

    await userEvent.click(
      screen.getByRole("button", { name: "Make Avery Operator a Team member" }),
    );
    const form = await screen.findByRole("form", { name: "Replacement Team owner" });
    expect(sent).toEqual([]);
    const confirm = within(form).getByRole("button", { name: "Make Avery Operator a Team member" });
    expect(confirm).toBeDisabled();
    await userEvent.selectOptions(
      within(form).getByRole("combobox", { name: "Replacement Team owner" }),
      "Dana Invitee",
    );
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(sent).toEqual([{ role: "member", replacementOwnerId: dana.id }]);
    });
  });

  it("previews a Team ownership transfer, then applies it", async () => {
    const transfer: OwnershipTransfer = {
      source: blake,
      target: dana,
      removeSource: true,
      teams: [{ team: { id: payments.id, name: "Payments" }, target: "added", source: "removed" }],
    };
    const previews: string[] = [];
    const applied: unknown[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(orgMembers),
      handlers.member({
        member: orgMember(blake, "member"),
        teams: [
          { team: { id: payments.id, name: "Payments" }, role: "owner", lastTeamOwner: true },
        ],
      }),
      handlers.previewOwnershipTransfer(transfer, (r) => {
        previews.push(new URL(r.url).search);
      }),
      handlers.transferOwnership(transfer, (r) => {
        void r.json().then((b: unknown) => applied.push(b));
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    expect(await screen.findByRole("heading", { name: "Blake Member" })).toBeInTheDocument();
    expect(screen.getByText("Last Team owner")).toBeInTheDocument();

    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "New Team owner" }),
      "Dana Invitee",
    );
    await userEvent.click(
      screen.getByRole("checkbox", { name: "Remove Blake Member from those Teams" }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Preview" }));
    expect(
      await screen.findByText("Dana Invitee joins as Team owner; Blake Member leaves the Team"),
    ).toBeInTheDocument();
    expect(previews).toEqual([`?targetAccountId=${dana.id}&removeSource=true`]);
    expect(applied).toEqual([]);

    await userEvent.click(screen.getByRole("button", { name: "Transfer ownership" }));
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Transferred Team ownership of 1 Team to Dana Invitee.",
    );
    expect(applied).toEqual([
      { targetAccountId: dana.id, removeSource: true, teamIds: [payments.id] },
    ]);
  });

  it("names a replacement for each Team when removing its last Team owner", async () => {
    const removed: string[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.members(orgMembers),
      handlers.member({
        member: orgMember(blake, "member"),
        teams: [
          { team: { id: payments.id, name: "Payments" }, role: "owner", lastTeamOwner: true },
        ],
      }),
      handlers.removeMember((r) => {
        removed.push(new URL(r.url).search);
      }),
    );
    renderApp(`/o/contoso/members/${blake.id}`);
    const remove = await screen.findByRole("button", { name: "Remove from the Organization" });
    expect(remove).toBeDisabled();
    await userEvent.selectOptions(
      screen.getByRole("combobox", { name: "Team owner of Payments" }),
      "Avery Operator",
    );
    await userEvent.click(remove);
    await userEvent.click(screen.getByRole("button", { name: "Remove Blake Member" }));
    await waitFor(() => {
      expect(removed).toEqual([
        `?replacementOwner=${encodeURIComponent(`${payments.id}:${avery.id}`)}`,
      ]);
    });
  });
});
