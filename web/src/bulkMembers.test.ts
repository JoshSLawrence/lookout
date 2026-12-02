import { describe, expect, it } from "vitest";

import type { BulkAction } from "./api/client";
import { bulkActionTitles, bulkLine, rowNoun } from "./bulkActions";
import {
  memberConsequence,
  memberSkippedWords,
  openInvitation,
  removeMembers,
  removeTeamMembers,
  resendInvitations,
  revokeInvitations,
  searchMatchWhat,
} from "./bulkMembers";

// The words of slice 8 of docs/design/proposals/bulk-actions.md: Remove
// from a Team or the Organization, and Revoke and Resend Invitations.

function bulk(
  action: BulkAction["action"],
  over: Partial<BulkAction> = {},
  counts: Partial<BulkAction["counts"]> = {},
): BulkAction {
  return {
    id: "f1f1f1f1-0000-4000-8000-000000000001",
    action,
    status: "finished",
    preparedAt: "2026-11-29T14:05:00Z",
    startedAt: "2026-11-29T14:05:00Z",
    endedAt: "2026-11-29T14:05:02Z",
    expiresAt: "2026-11-29T14:20:00Z",
    selection: { kind: "ids", ids: 3 },
    counts: {
      total: 3,
      skipped: 0,
      waiting: 0,
      running: 0,
      done: 3,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    estimatedSeconds: 0,
    ...over,
  };
}

describe("the bar's guesses", () => {
  it("removes anyone but the person, and changes only Invitations still open", () => {
    expect(removeMembers.applies({ self: true })).toBe(false);
    expect(removeTeamMembers.applies({ self: false })).toBe(true);
    expect(openInvitation({ status: "expired" })).toBe(true);
    expect(revokeInvitations.applies({ status: "accepted" })).toBe(false);
    expect(resendInvitations.applies({ status: "pending" })).toBe(true);
    // Resend is a secondary; Revoke and Remove, red ghosts, last.
    expect([resendInvitations.danger, revokeInvitations.danger, removeMembers.danger]).toEqual([
      false,
      true,
      true,
    ]);
    expect(removeMembers.some(12, 15)).toBe("Remove 12 of 15");
  });

  it("names the search all that match is of", () => {
    expect(searchMatchWhat("pat")).toBe("that match “pat”");
    expect(searchMatchWhat(undefined)).toBe("");
  });
});

describe("the dialog", () => {
  it("says what each does, for one and for several", () => {
    const team = { teamName: "Payments" };
    expect(memberConsequence(bulk("team_members.remove", team, { waiting: 1 }))).toBe(
      "They leave the Payments Team. You can add them back.",
    );
    expect(memberConsequence(bulk("team_members.remove", team, { waiting: 2 }))).toBe(
      "They each leave the Payments Team. You can add them back.",
    );
    expect(memberConsequence(bulk("invitations.revoke", {}, { waiting: 1 }))).toBe(
      "Its link stops working, so it can’t be used to join. You can send a new Invitation later.",
    );
    expect(memberConsequence(bulk("invitations.resend", {}, { waiting: 1 }))).toBe(
      "It can be accepted for 14 days from now. It’s emailed again once it’s done.",
    );
    expect(bulkActionTitles["invitations.resend"]).toBe("Resend Invitations");
    expect(rowNoun("members.remove")).toBe("member");
    expect(rowNoun("invitations.revoke")).toBe("Invitation");
  });
});

describe("the line", () => {
  it("counts members while it runs, for the Team", () => {
    const line = bulkLine(
      bulk(
        "team_members.remove",
        { status: "running", teamName: "Payments", endedAt: undefined },
        { waiting: 2, done: 1 },
      ),
      // 5 seconds in: too soon to say how long is left.
      Date.parse("2026-11-29T14:05:05Z"),
    );
    expect(line.lead).toBe("Removing members from the Payments Team.");
    expect(line.rest).toBe("1 of 3 members done.");
  });

  it("says how each ended, and what was skipped as it ran", () => {
    expect(bulkLine(bulk("members.remove")).lead).toBe("Removed 3 members from the Organization.");
    expect(bulkLine(bulk("invitations.resend")).lead).toBe("Resent 3 Invitations.");
    const skipped = bulk(
      "team_members.remove",
      {
        teamName: "Payments",
        skipped: [
          { reason: "last_team_owner", asItRan: true, message: "…", count: 1 },
          { reason: "not_member", asItRan: true, message: "…", count: 2 },
          { reason: "self", asItRan: false, message: "…", count: 1 },
        ],
      },
      { total: 5, skipped: 4, done: 1 },
    );
    expect(memberSkippedWords(skipped)).toEqual([
      "1 was skipped: removing them too would have left the Payments Team with no Team owner.",
      "2 were already gone by the time Lookout came to them.",
    ]);
    const ended = bulkLine(skipped);
    expect(ended.tone).toBe("success");
    expect(ended.lead).toBe("Removed 1 member from the Payments Team.");
    const answered = bulk(
      "invitations.revoke",
      { skipped: [{ reason: "answered", asItRan: true, message: "Already accepted.", count: 1 }] },
      { total: 3, skipped: 1, done: 0, failed: 2 },
    );
    const failed = bulkLine(answered);
    expect([failed.tone, failed.lead, failed.rest, failed.see]).toEqual([
      "danger",
      "Nothing was revoked.",
      "2 failed. 1 was already answered or revoked by the time Lookout came to it.",
      "See the 2 that failed",
    ]);
  });
});
