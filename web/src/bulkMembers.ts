import type { BulkAction, BulkActionName, Invitation } from "./api/client";
import { counted } from "./labels";

// Members, in bulk (bulk-actions.md slice 8): removing a Team's members
// from it, members from the Organization, and revoking and resending
// Invitations. Their words and arithmetic, apart from the components that
// show them, as bulkActions.ts has the app registration lists'.

/** The actions of the lists of people and of Invitations. */
export type MemberBulkActionName = Extract<
  BulkActionName,
  "team_members.remove" | "members.remove" | "invitations.revoke" | "invitations.resend"
>;

/** Whether the action is of a list of people or of Invitations. */
export function onMembers(action: BulkActionName): action is MemberBulkActionName {
  return (
    action === "team_members.remove" ||
    action === "members.remove" ||
    action === "invitations.revoke" ||
    action === "invitations.resend"
  );
}

/** Whether the action is of Invitations. */
export function onInvitations(action: BulkActionName): boolean {
  return action === "invitations.revoke" || action === "invitations.resend";
}

/** One action of the bar over a list of people or of Invitations. */
export interface MemberBulkAction<Row> {
  action: MemberBulkActionName;
  /** The bar's button, before its "…". */
  label: string;
  /** The button when it applies to only some of those selected: "Remove 12 of 15". */
  some: (applies: number, selected: number) => string;
  /** Whether it removes or revokes something: a red ghost, last. */
  danger: boolean;
  /** Whether it applies to the row, as far as the browser knows: the row's own button's guess. The server decides. */
  applies: (row: Row) => boolean;
}

const someOf = (verb: string) => (applies: number, selected: number) =>
  `${verb} ${applies.toLocaleString()} of ${selected.toLocaleString()}`;

/** A person in a list of people, as the bar's guess needs them. */
export interface PersonRow {
  /** Whether it's the signed-in Account, which a bulk Remove skips. */
  self: boolean;
}

/**
 * Remove, from a Team's Members tab: the row's own Remove's guess, which
 * its Team owners and Organization admins have on every row but their
 * own (Leave Team… is in the header). A Team's last Team owner is the
 * server's to skip.
 */
export const removeTeamMembers: MemberBulkAction<PersonRow> = {
  action: "team_members.remove",
  label: "Remove",
  some: someOf("Remove"),
  danger: true,
  applies: (row) => !row.self,
};

/** Remove, from the Organization's Members: every row but the person's own, which a bulk Remove skips. */
export const removeMembers: MemberBulkAction<PersonRow> = {
  action: "members.remove",
  label: "Remove",
  some: someOf("Remove"),
  danger: true,
  applies: (row) => !row.self,
};

/** Whether an Invitation can still be revoked or resent: pending, or pending and expired, as the row's own buttons go by. */
export function openInvitation(inv: Pick<Invitation, "status">): boolean {
  return inv.status === "pending" || inv.status === "expired";
}

/** Resend, from the Invitations: a secondary, first. */
export const resendInvitations: MemberBulkAction<Pick<Invitation, "status">> = {
  action: "invitations.resend",
  label: "Resend",
  some: someOf("Resend"),
  danger: false,
  applies: openInvitation,
};

/** Revoke, from the Invitations: a red ghost, last, as the row's own Revoke is. */
export const revokeInvitations: MemberBulkAction<Pick<Invitation, "status">> = {
  action: "invitations.revoke",
  label: "Revoke",
  some: someOf("Revoke"),
  danger: true,
  applies: openInvitation,
};

/** What "all that match" names, as the list's status line names its search: “pat”, or nothing without one. */
export function searchMatchWhat(q: string | undefined): string {
  return q === undefined ? "" : `that match “${q}”`;
}

/** What each action does, in each of its forms. */
const words: Record<
  MemberBulkActionName,
  { verb: string; ing: string; ed: string; noun: string; titled: string }
> = {
  "team_members.remove": {
    verb: "Remove",
    ing: "Removing",
    ed: "removed",
    noun: "member",
    titled: "Remove members",
  },
  "members.remove": {
    verb: "Remove",
    ing: "Removing",
    ed: "removed",
    noun: "member",
    titled: "Remove members",
  },
  "invitations.revoke": {
    verb: "Revoke",
    ing: "Revoking",
    ed: "revoked",
    noun: "Invitation",
    titled: "Revoke Invitations",
  },
  "invitations.resend": {
    verb: "Resend",
    ing: "Resending",
    ed: "resent",
    noun: "Invitation",
    titled: "Resend Invitations",
  },
};

/** The action's title, as its dialog, result page and line name it before it counts: "Remove members". */
export function memberTitle(action: MemberBulkActionName): string {
  return words[action].titled;
}

/** What one row of the action is: "member", or "Invitation". */
export function memberNoun(action: MemberBulkActionName): string {
  return words[action].noun;
}

/** The action's verb: "Remove", "Revoke" or "Resend". */
export function memberVerb(action: MemberBulkActionName): string {
  return words[action].verb;
}

/** The action's past tense, as "None of the 7 selected can be removed" has it. */
export function memberPast(action: MemberBulkActionName): string {
  return words[action].ed;
}

/** The verb with its count and noun, the dialog's title and its button: "Remove 12 members", "Resend 8 Invitations". */
export function memberVerbCount(action: MemberBulkActionName, n: number): string {
  return `${words[action].verb} ${counted(n, words[action].noun)}`;
}

/** The Team a team_members.remove is of, as its words name it: "the Payments Team", or "the Team" once that's gone. */
function theTeam(b: Pick<BulkAction, "teamName">): string {
  return b.teamName === undefined ? "the Team" : `the ${b.teamName} Team`;
}

/**
 * The dialog's paragraph of consequence (§7.2), as each single action's own
 * dialog says it, for several: what happens to them, and how it's undone.
 */
export function memberConsequence(b: BulkAction): string {
  const one = b.counts.waiting === 1;
  switch (b.action) {
    case "team_members.remove":
      return `${one ? "They leave" : "They each leave"} ${theTeam(b)}. You can add them back.`;
    case "members.remove":
      return `${one ? "They lose" : "They each lose"} access to this Organization and leave every Team they’re on, and their pending requests to join Teams are cancelled. You can invite them again.`;
    case "invitations.revoke":
      return one
        ? "Its link stops working, so it can’t be used to join. You can send a new Invitation later."
        : "Their links stop working, so none of them can be used to join. You can send new Invitations later.";
    case "invitations.resend":
      return one
        ? "It can be accepted for 14 days from now. It’s emailed again once it’s done."
        : "Each can be accepted for 14 days from now. Each is emailed again, on its own, to its own address, once it’s done.";
  }
  return "";
}

/** What a running one is doing, as its line's bold part says it: "Removing members from the Payments Team". */
export function memberIng(b: Pick<BulkAction, "action" | "teamName">): string {
  if (!onMembers(b.action)) return "";
  const w = words[b.action];
  switch (b.action) {
    case "team_members.remove":
      return `${w.ing} members from ${theTeam(b)}`;
    case "members.remove":
      return `${w.ing} members from the Organization`;
  }
  return `${w.ing} Invitations`;
}

/** How many rows were skipped for reason as it ran. */
function skippedAsItRan(b: BulkAction, reason?: string): number {
  return b.skipped
    .filter((s) => s.asItRan && (reason === undefined || s.reason === reason))
    .reduce((n, s) => n + s.count, 0);
}

/**
 * What the line says of the rows skipped as it ran, each kind in a
 * sentence: those who'd have left a Team with no Team owner, those already
 * gone, Invitations already answered, and any other.
 */
export function memberSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const lastOwner = skippedAsItRan(b, "last_team_owner");
  const gone = skippedAsItRan(b, "not_member");
  const answered = skippedAsItRan(b, "answered");
  const other = skippedAsItRan(b) - lastOwner - gone - answered;
  const team = b.action === "team_members.remove" ? theTeam(b) : "a Team";
  return [
    lastOwner > 0 &&
      (lastOwner === 1
        ? `1 was skipped: removing them too would have left ${team} with no Team owner.`
        : `${n(lastOwner)} were skipped: removing them too would have left ${team} with no Team owner.`),
    gone > 0 &&
      (gone === 1
        ? "1 was already gone by the time Lookout came to them."
        : `${n(gone)} were already gone by the time Lookout came to them.`),
    answered > 0 &&
      (answered === 1
        ? "1 was already answered or revoked by the time Lookout came to it."
        : `${n(answered)} were already answered or revoked by the time Lookout came to them.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/**
 * The bold part of how one ended, having done some: "Removed 38 members from
 * the Payments Team.", "Revoked 8 Invitations.". Nothing done: "Nothing
 * was removed.".
 */
export function memberEndingLead(b: BulkAction): string {
  if (!onMembers(b.action)) return "";
  const w = words[b.action];
  if (b.counts.done === 0) return `Nothing was ${w.ed}.`;
  const did = `${w.ed.charAt(0).toUpperCase()}${w.ed.slice(1)} ${counted(b.counts.done, w.noun)}`;
  switch (b.action) {
    case "team_members.remove":
      return `${did} from ${theTeam(b)}.`;
    case "members.remove":
      return `${did} from the Organization.`;
  }
  return `${did}.`;
}
