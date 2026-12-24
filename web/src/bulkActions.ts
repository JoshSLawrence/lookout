import type { LinkProps } from "@tanstack/react-router";

import type {
  AppRegistration,
  AppRegistrationFilters,
  BulkAction,
  BulkActionName,
  Team,
} from "./api/client";
import { onBindings, updateEndingLead, updateSkippedWords } from "./bulkBindings";
import {
  memberEndingLead,
  memberIng,
  memberNoun,
  memberSkippedWords,
  memberTitle,
  onMembers,
} from "./bulkMembers";
import { cleanableExpired } from "./expiredCleanup";
import { canBeClaimed, counted, isConnection } from "./labels";
import type { RequestItem, RequestsSearch } from "./requests";

// The words and the arithmetic of bulk actions (bulk-actions.md §4, §7, §9),
// apart from the components that show them, so each is tested on its own.

/**
 * Whether what the person typed is the phrase: capitals, spaces and the
 * comma in a number don't matter, but the words and the number do (§7.3).
 * The server checks it the same way.
 */
export function samePhrase(typed: string, phrase: string): boolean {
  const norm = (s: string) => s.toLowerCase().replace(/,/g, "").replace(/\s+/g, " ").trim();
  return norm(typed) !== "" && norm(typed) === norm(phrase);
}

/**
 * About how long, as a person would say it, or "" for under a minute,
 * which isn't said (§7.4): "About a minute", "About 2 minutes", "About 40
 * minutes", "About 3 hours".
 */
export function aboutHowLong(seconds: number): string {
  const min = seconds / 60;
  if (min < 1) return "";
  if (min < 1.5) return "About a minute";
  if (min < 10) return `About ${String(Math.round(min))} minutes`;
  if (min < 90) return `About ${String(Math.round(min / 5) * 5)} minutes`;
  const hours = Math.round(min / 30) / 2;
  return `About ${String(hours).replace(".5", "½")} hours`;
}

/**
 * What "all that match" names, as ListStatus does (§4.1): the search, in
 * quotes, when it's the only filter; "these filters" when there are others;
 * nothing when the list has none but its own scope, such as a Team's.
 */
export function matchesWhat(
  filters: AppRegistrationFilters,
  scope: AppRegistrationFilters,
): string {
  const own = (Object.keys(filters) as (keyof AppRegistrationFilters)[]).filter(
    (k) => filters[k] !== undefined && k !== "sort" && k !== "order" && !(k in scope),
  );
  if (own.length === 0) return "";
  if (own.length === 1 && own[0] === "name") return `that match “${String(filters.name)}”`;
  return "that match these filters";
}

/** What's selected: some rows by ID, or every row that matches, less some. */
export type SelectionState =
  { kind: "ids"; ids: ReadonlySet<string> } | { kind: "all"; except: ReadonlySet<string> };

/**
 * What the selection bar says, and the link it offers, if any (§4.1):
 * "3 selected"; "All 25 shown are selected." with "Select all 886 that
 * match these filters"; "All 886 that match are selected."; "884 of 886
 * that match are selected.".
 */
export function selectionWords({
  selection,
  selected,
  total,
  shown,
  allShownTicked,
  what,
  plural,
}: {
  selection: SelectionState;
  /** How many are selected. */
  selected: number;
  /** How many the list has, by the server. */
  total: number | undefined;
  /** How many rows are shown. */
  shown: number;
  /** Whether every row shown is ticked. */
  allShownTicked: boolean;
  /** What they match, from matchesWhat. */
  what: string;
  /** What several rows are, such as "app registrations". */
  plural: string;
}): { count: number; before: string; after: string; link?: string } {
  const all = (n: number) =>
    what ? `${n.toLocaleString()} ${what}` : `${n.toLocaleString()} ${plural}`;
  if (selection.kind === "all" && total !== undefined) {
    if (selection.except.size === 0) {
      return { count: total, before: "All ", after: ` ${what || plural} are selected.` };
    }
    return {
      count: selected,
      before: "",
      after: ` of ${all(total)} are selected.`,
    };
  }
  if (allShownTicked && total !== undefined && total > shown) {
    return {
      count: shown,
      before: "All ",
      after: " shown are selected.",
      link: `Select all ${all(total)}`,
    };
  }
  return { count: selected, before: "", after: " selected" };
}

/**
 * What the hidden status line says of the selection, as it changes
 * (§11.1): "3 selected", "All 25 shown are selected", "All 886 that match
 * are selected", "Selection cleared".
 */
export function selectionAnnouncement(words: ReturnType<typeof selectionWords>): string {
  return `${words.before}${words.count.toLocaleString()}${words.after}`.replace(/\.$/, "");
}

/** What the person may do, as far as the browser knows, for an action's guess. */
export interface BulkCan {
  /** Whether they manage the Team, as its Team owner or an Organization admin. */
  manage: (teamId: string) => boolean;
  /** Whether they may claim, or request, for any Team: they manage one. */
  claim: boolean;
}

/** The bulk actions of the app registration lists, in the bar's order (§2): Claim, Request, then Clean up expired, which deletes, last. */
export interface AppRegistrationBulkAction {
  action: BulkActionName;
  /** The bar's button, before its "…". */
  label: string;
  /** The button when it applies to only some of those selected: "Clean up expired on 19 of 25". */
  some: (applies: number, selected: number) => string;
  /** Whether it removes something, when it's a red ghost, last. */
  danger: boolean;
  /**
   * Whether it applies to the row, by the row's data, as the person: the
   * browser's guess, for the count on the button. The server decides.
   */
  applies: (app: AppRegistration, can: BulkCan) => boolean;
}

/**
 * Claim, in bulk (§6, slice 4). The guess is the row's own Claim button's:
 * unclaimed, not a connection's, not deleted in Entra, and a Team to claim
 * for. Whether a Team owner is one of its Entra owners is the server's to
 * say, by its mirror, as the dialog opens.
 */
export const claim: AppRegistrationBulkAction = {
  action: "app_registrations.claim",
  label: "Claim",
  some: (applies, selected) => `Claim ${applies.toLocaleString()} of ${selected.toLocaleString()}`,
  danger: false,
  applies: (app, can) => can.claim && canBeClaimed(app),
};

/**
 * Request, in bulk (§7.2, slice 5). The guess is the row's own Request
 * button's, as Claim's: unclaimed, not a connection's, not deleted in
 * Entra, and a Team to request for. Whether the Team already asks for it
 * is the server's to say, as each row is requested.
 */
export const request: AppRegistrationBulkAction = {
  action: "app_registrations.request",
  label: "Request",
  some: (applies, selected) =>
    `Request ${applies.toLocaleString()} of ${selected.toLocaleString()}`,
  danger: false,
  applies: (app, can) => can.claim && canBeClaimed(app),
};

export const cleanUpExpired: AppRegistrationBulkAction = {
  action: "app_registrations.clean_up_expired",
  label: "Clean up expired",
  some: (applies, selected) =>
    `Clean up expired on ${applies.toLocaleString()} of ${selected.toLocaleString()}`,
  danger: true,
  applies: (app, can) =>
    !isConnection(app) &&
    !app.deletedInEntraAt &&
    app.teamId !== null &&
    can.manage(app.teamId) &&
    app.writeAccess &&
    cleanableExpired(app).length > 0,
};

/** The bulk actions of the Requests view (§2, slice 6): Approve and Deny on To decide, Cancel on Yours. */
export interface RequestBulkAction {
  action: BulkActionName;
  /** The bar's button, before its "…". */
  label: string;
  /** The button when it applies to only some of those selected: "Approve 12 of 15". */
  some: (applies: number, selected: number) => string;
  /** Whether it turns something down or withdraws it, when it's a red ghost, last. */
  danger: boolean;
  /** Whether the server says the person may, now, as the row's own buttons go by: the browser's guess. */
  applies: (r: RequestItem) => boolean;
}

const someOf = (verb: string) => (applies: number, selected: number) =>
  `${verb} ${applies.toLocaleString()} of ${selected.toLocaleString()}`;

/** Approve, in bulk: the rows the row's own Approve is on. */
export const approveRequests: RequestBulkAction = {
  action: "requests.approve",
  label: "Approve",
  some: someOf("Approve"),
  danger: false,
  // A Transfer request is accepted on its own, after reading what it
  // brings (#408): a bulk action skips it.
  applies: (r) => r.kind !== "transfer" && r.request.canDecide,
};

/** Deny, in bulk: a red ghost, as the row's own Deny is, after Approve. */
export const denyRequests: RequestBulkAction = {
  action: "requests.deny",
  label: "Deny",
  some: someOf("Deny"),
  danger: true,
  applies: (r) => r.kind !== "transfer" && r.request.canDecide,
};

/** Cancel, in bulk: the person's own, which the row's own Cancel is on. */
export const cancelRequests: RequestBulkAction = {
  action: "requests.cancel",
  label: "Cancel",
  some: someOf("Cancel"),
  danger: true,
  applies: (r) => r.kind !== "transfer" && r.request.canCancel,
};

/** The bulk action of the Teams list (§2, slice 7): Delete, a red ghost. */
export interface TeamBulkAction {
  action: BulkActionName;
  /** The bar's button, before its "…". */
  label: string;
  /** The button when it applies to only some of those selected: "Delete 2 of 3". */
  some: (applies: number, selected: number) => string;
  /** Whether it removes something, when it's a red ghost, last. */
  danger: boolean;
  /** Whether the server says the person may, as the Team's own Delete Team goes by: the browser's guess. */
  applies: (team: Team) => boolean;
}

/** Delete Teams, in bulk: the Teams whose own page offers Delete Team…, those the person manages. */
export const deleteTeams: TeamBulkAction = {
  action: "teams.delete",
  label: "Delete",
  some: (applies, selected) => `Delete ${applies.toLocaleString()} of ${selected.toLocaleString()}`,
  danger: true,
  applies: (team) => team.canManage,
};

/** Whether the action is the Teams list's, on Teams. */
export function onTeams(action: BulkActionName): boolean {
  return action.startsWith("teams.");
}

/** Whether the action is one of the Requests view's, on requests. */
export function onRequests(action: BulkActionName): boolean {
  return action.startsWith("requests.");
}

/** What a bulk action's rows are: "request", "Team", "Rotation binding", "member", "Invitation" or "app registration". */
export function rowNoun(action: BulkActionName): string {
  if (onRequests(action)) return "request";
  if (onTeams(action)) return "Team";
  if (onBindings(action)) return "Rotation binding";
  return onMembers(action) ? memberNoun(action) : "app registration";
}

/**
 * What "all that match" names on the Teams list, as its status line names
 * it (§4.1): the search, in quotes, or nothing. The toggle is the list's
 * own scope, which the count already says ("All Teams", "Your Teams").
 */
export function teamsMatchWhat(q: string | undefined): string {
  return q === undefined ? "" : `that match “${q}”`;
}

/**
 * What "all that match" names on a tab of the Requests view, as its
 * status line names it (§4.1): the search, in quotes, when it's the only
 * filter; "these filters" when there are others; nothing when there's
 * none.
 */
export function requestsMatchWhat(search: RequestsSearch): string {
  const filtered = search.kind !== undefined || search.teamId !== undefined;
  if (search.q !== undefined && !filtered) return `that match “${search.q}”`;
  return filtered || search.q !== undefined ? "that match these filters" : "";
}

/**
 * Where a bulk action's result page is: under Requests for an action on
 * requests, whose crumb is the Requests view; under Teams for an action on
 * Teams, whose crumb is Teams; under Defaults for an update of Rotation
 * bindings to them, whose crumb is the list of those that differ; and
 * otherwise under the Organization, whose crumb is App registrations (§9.3).
 */
export function bulkActionPath(action: BulkActionName) {
  return onRequests(action)
    ? ("/o/$orgSlug/requests/bulk-actions/$bulkActionId" as const)
    : onTeams(action)
      ? ("/o/$orgSlug/teams/bulk-actions/$bulkActionId" as const)
      : onBindings(action)
        ? ("/o/$orgSlug/defaults/rotation-bindings/bulk-actions/$bulkActionId" as const)
        : ("/o/$orgSlug/bulk-actions/$bulkActionId" as const);
}

/**
 * A bulk action's result page, where its list is: under the Team for a
 * Team's members, so its crumb is the Team; under Members for the
 * Organization's members and its Invitations; and otherwise where
 * bulkActionPath says (§9.3). It opens on the rows of outcome, or all.
 */
export function bulkResultPage(
  orgSlug: string,
  b: Pick<BulkAction, "id" | "action" | "teamId">,
  outcome?: "failed",
): LinkProps {
  const search = outcome === undefined ? {} : { outcome };
  if (b.action === "team_members.remove" && b.teamId !== undefined) {
    return {
      to: "/o/$orgSlug/teams/$teamId/bulk-actions/$bulkActionId",
      params: { orgSlug, teamId: b.teamId, bulkActionId: b.id },
      search,
    };
  }
  if (onMembers(b.action)) {
    return {
      to: "/o/$orgSlug/members/bulk-actions/$bulkActionId",
      params: { orgSlug, bulkActionId: b.id },
      search,
    };
  }
  return { to: bulkActionPath(b.action), params: { orgSlug, bulkActionId: b.id }, search };
}

/**
 * A Delete's paragraph of consequence (§7.3): what the Teams take with
 * them, summed, in the words one Delete Team says it in, each part only
 * when there's any; then that nothing changes in Entra or Key Vault, and
 * it can't be undone.
 */
export function deleteTeamsConsequence(b: BulkAction): string {
  const t = b.teamsTake ?? { members: 0, claims: 0, bindings: 0, requests: 0 };
  const one = b.counts.waiting === 1;
  const their = one ? "its" : "their";
  const they = one ? "it" : "they";
  const parts = [
    t.members > 0 && `ends ${their} ${counted(t.members, "membership")}`,
    t.claims > 0 &&
      `releases the ${counted(t.claims, "app registration")} ${they} claim${one ? "s" : ""}${
        t.bindings > 0
          ? `, deleting the ${counted(t.bindings, "Rotation binding")} on ${t.claims === 1 ? "it" : "them"}`
          : ""
      }`,
    t.requests > 0 && `cancels ${their} ${counted(t.requests, "pending request")}`,
  ].filter((p): p is string => typeof p === "string");
  // "a and b", or "a, b, and c" once a part has a comma of its own or there
  // are three, so "deleting …" reads as the release's.
  const and = parts.length > 2 || parts.some((p) => p.includes(",")) ? ", and " : " and ";
  const last = parts.pop();
  const what =
    last === undefined
      ? ""
      : `This ${parts.length === 0 ? last : `${parts.join(", ")}${and}${last}`}. `;
  const nothing = t.claims > 0 ? "Nothing changes in Entra or Key Vault. " : "";
  return `${what}${nothing}This can’t be undone.`;
}

/** What a bulk action does, as the title of its dialog, its result page and its line. */
export const bulkActionTitles: Record<BulkActionName, string> = {
  "app_registrations.clean_up_expired": "Clean up expired client secrets",
  "app_registrations.claim": "Claim app registrations",
  "app_registrations.request": "Request app registrations",
  "requests.approve": "Approve requests",
  "requests.deny": "Deny requests",
  "requests.cancel": "Cancel requests",
  "teams.delete": "Delete Teams",
  "team_members.remove": memberTitle("team_members.remove"),
  "members.remove": memberTitle("members.remove"),
  "invitations.revoke": memberTitle("invitations.revoke"),
  "invitations.resend": memberTitle("invitations.resend"),
  "rotation_bindings.update_to_defaults": "Update Rotation bindings to current defaults",
};

/**
 * What a Delete's line says of the rows skipped as it ran, each kind in a
 * sentence: those someone else deleted by then, and any other.
 */
function deleteSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const deleted = skippedFor(b, "already_deleted", true);
  const other = skippedAsItRanOf(b) - deleted;
  return [
    deleted > 0 &&
      (deleted === 1
        ? "1 was already deleted by the time Lookout came to it."
        : `${n(deleted)} were already deleted by the time Lookout came to them.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/**
 * How a Delete ended: "Deleted 12 Teams.", with what was skipped as it
 * ran; with failures, a warning; nothing deleted, danger if any failed.
 */
function deleteEnding(b: BulkAction): BulkLine {
  const failed = b.counts.failed;
  const n = (k: number) => k.toLocaleString();
  const skipped = deleteSkippedWords(b);
  const seeFailed = `See the ${n(failed)} that failed`;
  if (b.counts.done === 0) {
    const rest =
      failed === 0
        ? skipped.join(" ")
        : skipped.length === 0
          ? failed === 1
            ? "It failed."
            : `All ${n(failed)} failed.`
          : [`${n(failed)} failed.`, ...skipped].join(" ");
    return {
      tone: failed > 0 ? "danger" : "info",
      running: false,
      lead: "Nothing was deleted.",
      rest,
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
    };
  }
  return {
    tone: failed > 0 ? "warning" : "success",
    running: false,
    lead: `Deleted ${counted(b.counts.done, "Team")}.`,
    rest: [failed > 0 && `${n(failed)} failed.`, ...skipped].filter(Boolean).join(" "),
    see: failed > 0 ? seeFailed : "See each result",
    failed: failed > 0,
  };
}

/** The verb of a bulk action on requests, in each of its forms. */
const decisionWords: Partial<Record<BulkActionName, { verb: string; ing: string; ed: string }>> = {
  "requests.approve": { verb: "Approve", ing: "Approving", ed: "approved" },
  "requests.deny": { verb: "Deny", ing: "Denying", ed: "denied" },
  "requests.cancel": { verb: "Cancel", ing: "Cancelling", ed: "cancelled" },
};

/** A bulk action on requests' verb, "Approve", "Deny" or "Cancel". */
export function decisionVerb(action: BulkActionName): string {
  return decisionWords[action]?.verb ?? "";
}

/** A bulk action on requests' past tense, as "None of the 7 selected can be approved" has it. */
export function decisionPast(action: BulkActionName): string {
  return decisionWords[action]?.ed ?? "";
}

/**
 * An Approve's or a Deny's paragraph of consequence (§7.2): what becomes
 * of the requests of each kind, and who's emailed, once it's done: each
 * Team's owners about their own claim requests, including those an
 * approval denies, and each person who asked to join about theirs. It
 * doesn't say once for each Team: a Team gets an email for each thing said
 * of its requests (§8.12).
 */
export function decideConsequence(b: BulkAction): string {
  const claim = b.waitingRequests?.claim ?? 0;
  const membership = b.waitingRequests?.membership ?? 0;
  const parts: string[] = [];
  if (b.action === "requests.approve") {
    if (claim === 1) {
      parts.push(
        "Its Team claims the app registration it asked for, and other Teams’ pending requests for it are denied.",
      );
    } else if (claim > 1) {
      parts.push(
        "Each Team claims the app registration it asked for, and other Teams’ pending requests for those are denied.",
      );
    }
    if (membership === 1) parts.push("The person who asked to join becomes a Team member.");
    else if (membership > 1) parts.push("Each person who asked to join becomes a Team member.");
  }
  if (claim > 0 && membership > 0) {
    parts.push(
      "Each Team’s owners are emailed about their Team’s requests, and each person who asked to join about theirs, once it’s done.",
    );
  } else if (claim > 0) {
    parts.push("Each Team’s owners are emailed about their Team’s requests once it’s done.");
  } else if (membership === 1) {
    parts.push("The person who asked to join is emailed about it once it’s done.");
  } else if (membership > 1) {
    parts.push("Each person who asked to join is emailed about it once it’s done.");
  }
  return parts.join(" ");
}

/** A Cancel's paragraph of consequence: no one decides them any more, and no one is emailed. */
export function cancelConsequence(b: BulkAction): string {
  return b.counts.waiting === 1
    ? "No one will decide it any more, and no one is emailed. You can ask again later."
    : "No one will decide them any more, and no one is emailed. You can ask again later.";
}

/**
 * What an Approve's, a Deny's or a Cancel's line says of the rows skipped
 * as it ran, each kind in a sentence: those decided or cancelled by then,
 * and any other.
 */
function decisionSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const decided = skippedFor(b, "not_pending", true);
  const other = skippedAsItRanOf(b) - decided;
  return [
    decided > 0 &&
      (decided === 1
        ? "1 was already decided or cancelled by the time Lookout came to it."
        : `${n(decided)} were already decided or cancelled by the time Lookout came to them.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/**
 * How an Approve, a Deny or a Cancel ended: "Approved 38 requests.", with
 * what was skipped as it ran; with failures, a warning; nothing done,
 * danger if any failed.
 */
function decisionEnding(b: BulkAction): BulkLine {
  const failed = b.counts.failed;
  const n = (k: number) => k.toLocaleString();
  const skipped = decisionSkippedWords(b);
  const seeFailed = `See the ${n(failed)} that failed`;
  const ed = decisionPast(b.action);
  if (b.counts.done === 0) {
    const rest =
      failed === 0
        ? skipped.join(" ")
        : skipped.length === 0
          ? failed === 1
            ? "It failed."
            : `All ${n(failed)} failed.`
          : [`${n(failed)} failed.`, ...skipped].join(" ");
    return {
      tone: failed > 0 ? "danger" : "info",
      running: false,
      lead: `Nothing was ${ed}.`,
      rest,
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
    };
  }
  const verb = ed.charAt(0).toUpperCase() + ed.slice(1);
  return {
    tone: failed > 0 ? "warning" : "success",
    running: false,
    lead: `${verb} ${counted(b.counts.done, "request")}.`,
    rest: [failed > 0 && `${n(failed)} failed.`, ...skipped].filter(Boolean).join(" "),
    see: failed > 0 ? seeFailed : "See each result",
    failed: failed > 0,
  };
}

/** How many rows were skipped for reason, as it was prepared or as it ran, or, given asItRan, only so. */
function skippedFor(b: BulkAction, reason: string, asItRan?: boolean): number {
  return b.skipped
    .filter((s) => s.reason === reason && (asItRan === undefined || s.asItRan === asItRan))
    .reduce((n, s) => n + s.count, 0);
}

/** How many rows were skipped as it ran, rather than as it was prepared. */
function skippedAsItRanOf(b: BulkAction): number {
  return b.skipped.filter((s) => s.asItRan).reduce((n, s) => n + s.count, 0);
}

/**
 * What became of the rows skipped as it ran, each kind in a sentence of
 * its own: for a cleanup, those with nothing left to clean up (the
 * server's words, run.go); for a Claim, claimWords'.
 */
function skippedAsItRanWords(b: BulkAction): string[] {
  if (b.action === "app_registrations.claim") return claimSkippedWords(b);
  if (b.action === "app_registrations.request") return requestSkippedWords(b);
  if (onRequests(b.action)) return decisionSkippedWords(b);
  if (onTeams(b.action)) return deleteSkippedWords(b);
  if (onMembers(b.action)) return memberSkippedWords(b);
  if (onBindings(b.action)) return updateSkippedWords(b);
  const nothingLeft = skippedFor(b, "nothing_to_clean_up");
  return nothingLeft > 0 ? [`${nothingLeft.toLocaleString()} had nothing left to clean up.`] : [];
}

/**
 * When Lookout's last sync read the Entra owners a Team owner's Claim goes
 * by, as the dialog says it (§7.2): "less than a minute ago", "a minute
 * ago", "6 minutes ago".
 */
export function syncAgo(at: string, now = Date.now()): string {
  const minutes = Math.max(0, Math.floor((now - new Date(at).getTime()) / 60_000));
  if (minutes === 0) return "less than a minute ago";
  if (minutes === 1) return "a minute ago";
  return `${String(minutes)} minutes ago`;
}

/**
 * A Claim's paragraph of consequence (§7.2). An Organization admin's: the
 * rows are claimed directly, and other Teams' pending requests for them are
 * denied. A Team owner's: Lookout's last sync has them as an Entra owner of
 * these, so they're claimed directly; and, when some were skipped for it,
 * that they can request the others afterwards.
 */
export function claimConsequence(b: BulkAction, now = Date.now()): string {
  const k = b.counts.waiting;
  if (b.ownersReadAt === undefined) {
    return k === 1
      ? "It’s claimed for the Team directly. Pending claim requests for it from other Teams are denied."
      : "They’re claimed for the Team directly. Pending claim requests for them from other Teams are denied.";
  }
  const these = k === 1 ? "this one, so it’s" : `these ${k.toLocaleString()}, so they’re`;
  const others = notOwnerCount(b) > 0 ? " You can request the others afterwards." : "";
  return `Lookout’s last sync, ${syncAgo(b.ownersReadAt, now)}, has you as an Entra owner of ${these} claimed for the Team directly.${others}`;
}

/**
 * A Request's paragraph of consequence (§7.2): the Organization admins get
 * one email about them once it's done, and decide each one. It doesn't
 * count them: a row the Team requested in the last hour emails no one.
 */
export function requestConsequence(b: BulkAction): string {
  return b.counts.waiting === 1
    ? "Organization admins get an email about it once it’s done, and decide it."
    : "Organization admins get one email about them once it’s done, and decide each one.";
}

/**
 * What a Request's line says of the rows skipped as it ran, each kind in a
 * sentence: those the Team already asked for, those claimed by then, and
 * any other.
 */
function requestSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const pending = skippedFor(b, "request_pending", true);
  const claimed = skippedFor(b, "already_claimed", true);
  const other = skippedAsItRanOf(b) - pending - claimed;
  return [
    pending > 0 &&
      (pending === 1
        ? `1 was skipped: ${theTeam(b)} already has a pending request for it.`
        : `${n(pending)} were skipped: ${theTeam(b)} already has pending requests for them.`),
    claimed > 0 &&
      (claimed === 1
        ? "1 was already claimed by the time Lookout came to it."
        : `${n(claimed)} were already claimed by the time Lookout came to them.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/** The Team a Claim claims for, or a Request requests for, as the line names it: "the Payments Team", or "its Team" if it hasn't one yet. */
function theTeam(b: BulkAction): string {
  return b.teamName === undefined ? "its Team" : `the ${b.teamName} Team`;
}

/**
 * How many of a Claim's rows were skipped as the person isn't one of their
 * Entra owners, as it was prepared or as it ran: those "Request those 3…"
 * offers to request (§9.2).
 */
export function notOwnerCount(b: BulkAction): number {
  return b.action === "app_registrations.claim" ? skippedFor(b, "not_entra_owner") : 0;
}

/**
 * What a Claim's line says of its skipped rows: those skipped for not being
 * the person's in Entra, as it was prepared or as it ran (§9.2), then those
 * skipped for any other reason as it ran, each kind in a sentence.
 */
function claimSkippedWords(b: BulkAction): string[] {
  const n = (k: number) => k.toLocaleString();
  const notOwner = notOwnerCount(b);
  const claimed = skippedFor(b, "already_claimed", true);
  const outOfDate = skippedFor(b, "owners_out_of_date", true);
  const other = skippedAsItRanOf(b) - claimed - outOfDate - skippedFor(b, "not_entra_owner", true);
  return [
    notOwner > 0 &&
      (notOwner === 1
        ? "1 was skipped: you aren’t one of its Entra owners."
        : `${n(notOwner)} were skipped: you aren’t one of their Entra owners.`),
    claimed > 0 &&
      (claimed === 1
        ? "1 was already claimed by the time Lookout came to it."
        : `${n(claimed)} were already claimed by the time Lookout came to them.`),
    outOfDate > 0 &&
      (outOfDate === 1
        ? "1 wasn’t claimed: Lookout’s copy of its Entra owners went out of date. Try again after the next sync."
        : `${n(outOfDate)} weren’t claimed: Lookout’s copy of their Entra owners went out of date. Try again after the next sync.`),
    other > 0 &&
      (other === 1
        ? "1 more was skipped as Lookout came to it."
        : `${n(other)} more were skipped as Lookout came to them.`),
  ].filter((w): w is string => typeof w === "string");
}

/**
 * How far a bulk action has got: of the rows it set out to do, how many
 * have an outcome. Rows skipped as it was prepared aren't counted; those
 * skipped as it ran are, as done.
 */
export function progressOf(b: BulkAction): { done: number; of: number } {
  const ranSkipped = skippedAsItRanOf(b);
  const of = b.counts.total - (b.counts.skipped - ranSkipped);
  return { done: b.counts.done + b.counts.failed + ranSkipped, of };
}

/**
 * About how long is left of a running bulk action, from the pace it's
 * keeping (§9.1), or "" when that isn't known yet or is under a minute.
 */
export function timeLeft(b: BulkAction, now: number): string {
  if (b.startedAt === undefined) return "";
  const { done, of } = progressOf(b);
  const elapsed = (now - new Date(b.startedAt).getTime()) / 1000;
  if (done === 0 || elapsed < 10) return "";
  const left = ((of - done) * elapsed) / done;
  const words = aboutHowLong(left);
  return words && `${words} left.`;
}

/** The tone of a bulk action's line: info while it runs or once stopped, then by how it ended. */
export type LineTone = "info" | "success" | "warning" | "danger";

/** What a bulk action's line says, and offers (§9.1, §9.2). */
export interface BulkLine {
  tone: LineTone;
  running: boolean;
  /** The bold part, a sentence. */
  lead: string;
  /** The rest, if any. */
  rest: string;
  /** The link to its result page: "See each result", or "See the 3 that failed". */
  see: string;
  /** Whether it says something failed, when it's an alert. */
  failed: boolean;
  /** For a Claim that ended: how many "Request those 3…" requests, the rows skipped as the person isn't their Entra owner. */
  requestThose?: number;
  /** For a Claim that ended having claimed some: the Team whose app registrations "Open the Team’s app registrations" opens. */
  openTeam?: string;
}

/** What a bulk action's line says: running, or how it ended (§9.1, §9.2). */
export function bulkLine(b: BulkAction, now = Date.now()): BulkLine {
  const { done, of } = progressOf(b);
  const apps = (n: number) => counted(n, rowNoun(b.action));
  if (b.status === "running" || b.status === "prepared") {
    const left = timeLeft(b, now);
    return {
      tone: "info",
      running: true,
      lead: `${ing(b)}.`,
      rest: `${done.toLocaleString()} of ${apps(of)} done.${left ? ` ${left}` : ""}`,
      see: "See each result",
      failed: false,
    };
  }
  const failed = b.counts.failed;
  const ranSkipped = skippedAsItRanWords(b);
  const seeFailed = `See the ${failed.toLocaleString()} that failed`;
  if (b.status === "stopped") {
    // Only rows done are said to be done: a failure is named as one, a row
    // skipped as it ran says why, and a row still running as Stop came is
    // still finishing. A part with nothing in it isn't said.
    const n = (k: number) => k.toLocaleString();
    const { done: doneCount, running, notStarted } = b.counts;
    const parts = [
      doneCount === 0
        ? of === 1
          ? "It wasn’t done."
          : `None of the ${n(of)} were done.`
        : `${n(doneCount)} of ${n(of)} ${doneCount === 1 ? "was" : "were"} done, and stay${doneCount === 1 ? "s" : ""} done.`,
      failed > 0 && `${n(failed)} failed.`,
      ...ranSkipped,
      running > 0 && `${n(running)} ${running === 1 ? "is" : "are"} still finishing.`,
      notStarted > 0 && `${n(notStarted)} ${notStarted === 1 ? "wasn’t" : "weren’t"} started.`,
    ];
    return {
      tone: failed > 0 ? "warning" : "info",
      running: false,
      lead: "Stopped.",
      rest: parts.filter(Boolean).join(" "),
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
      ...claimLinks(b),
    };
  }
  if (b.action === "app_registrations.claim") return claimEnding(b);
  if (b.action === "app_registrations.request") return requestEnding(b);
  if (onRequests(b.action)) return decisionEnding(b);
  if (onTeams(b.action)) return deleteEnding(b);
  if (onMembers(b.action)) return ending(b, memberEndingLead(b), memberSkippedWords(b));
  if (onBindings(b.action)) return ending(b, updateEndingLead(b), updateSkippedWords(b));
  const secrets = counted(b.clientSecretsDeleted, "expired client secret");
  if (b.counts.done === 0 && failed > 0) {
    // Every row failed, or the rest were skipped as it ran: it says which.
    const rest =
      ranSkipped.length === 0
        ? failed === 1
          ? "It failed."
          : `All ${failed.toLocaleString()} failed.`
        : [`${failed.toLocaleString()} failed.`, ...ranSkipped].join(" ");
    return {
      tone: "danger",
      running: false,
      lead: "Nothing was cleaned up.",
      rest,
      see: seeFailed,
      failed: true,
    };
  }
  if (b.counts.done === 0) {
    // Every row was skipped as it ran: it had nothing left.
    const rest = "Each one had nothing left to clean up by the time Lookout came to it.";
    return {
      tone: "info",
      running: false,
      lead: "Nothing was cleaned up.",
      rest,
      see: "See each result",
      failed: false,
    };
  }
  const lead = `Cleaned up ${secrets} on ${apps(b.counts.done)}.`;
  if (failed > 0) {
    return {
      tone: "warning",
      running: false,
      lead,
      rest: `${failed.toLocaleString()} failed.`,
      see: seeFailed,
      failed: true,
    };
  }
  return { tone: "success", running: false, lead, rest: "", see: "See each result", failed: false };
}

/** The links a Claim's line offers once it has ended (§9.2, §10.3). */
function claimLinks(b: BulkAction): Pick<BulkLine, "requestThose" | "openTeam"> {
  if (b.action !== "app_registrations.claim") return {};
  const notOwner = notOwnerCount(b);
  return {
    ...(notOwner > 0 ? { requestThose: notOwner } : {}),
    ...(b.counts.done > 0 && b.teamId !== undefined ? { openTeam: b.teamId } : {}),
  };
}

/**
 * How a Claim ended (§9.2): "Claimed 9 app registrations for the Payments
 * Team." with what was skipped for the person's Entra ownership, and as it
 * ran; with failures, a warning; nothing claimed, danger if any failed.
 */
function claimEnding(b: BulkAction): BulkLine {
  const failed = b.counts.failed;
  const n = (k: number) => k.toLocaleString();
  const skipped = claimSkippedWords(b);
  const seeFailed = `See the ${n(failed)} that failed`;
  const links = claimLinks(b);
  if (b.counts.done === 0) {
    const rest =
      failed === 0
        ? skipped.join(" ")
        : skipped.length === 0
          ? failed === 1
            ? "It failed."
            : `All ${n(failed)} failed.`
          : [`${n(failed)} failed.`, ...skipped].join(" ");
    return {
      tone: failed > 0 ? "danger" : "info",
      running: false,
      lead: "Nothing was claimed.",
      rest,
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
      ...links,
    };
  }
  const lead = `Claimed ${counted(b.counts.done, "app registration")} for ${theTeam(b)}.`;
  return {
    tone: failed > 0 ? "warning" : "success",
    running: false,
    lead,
    rest: [failed > 0 && `${n(failed)} failed.`, ...skipped].filter(Boolean).join(" "),
    see: failed > 0 ? seeFailed : "See each result",
    failed: failed > 0,
    ...links,
  };
}

/**
 * How a Request ended: "Requested 6 app registrations for the Payments
 * Team." with what was skipped as it ran; with failures, a warning; nothing
 * requested, danger if any failed.
 */
function requestEnding(b: BulkAction): BulkLine {
  const failed = b.counts.failed;
  const n = (k: number) => k.toLocaleString();
  const skipped = requestSkippedWords(b);
  const seeFailed = `See the ${n(failed)} that failed`;
  if (b.counts.done === 0) {
    const rest =
      failed === 0
        ? skipped.join(" ")
        : skipped.length === 0
          ? failed === 1
            ? "It failed."
            : `All ${n(failed)} failed.`
          : [`${n(failed)} failed.`, ...skipped].join(" ");
    return {
      tone: failed > 0 ? "danger" : "info",
      running: false,
      lead: "Nothing was requested.",
      rest,
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
    };
  }
  return {
    tone: failed > 0 ? "warning" : "success",
    running: false,
    lead: `Requested ${counted(b.counts.done, "app registration")} for ${theTeam(b)}.`,
    rest: [failed > 0 && `${n(failed)} failed.`, ...skipped].filter(Boolean).join(" "),
    see: failed > 0 ? seeFailed : "See each result",
    failed: failed > 0,
  };
}

/** What a running bulk action is doing, as its line's bold part says it. */
function ing(b: BulkAction): string {
  switch (b.action) {
    case "app_registrations.clean_up_expired":
      return "Cleaning up expired client secrets";
    case "app_registrations.claim":
      return `Claiming for ${theTeam(b)}`;
    case "app_registrations.request":
      return `Requesting for ${theTeam(b)}`;
    case "requests.approve":
    case "requests.deny":
    case "requests.cancel":
      return `${decisionWords[b.action]?.ing ?? ""} requests`;
    case "teams.delete":
      return "Deleting Teams";
    case "team_members.remove":
    case "members.remove":
    case "invitations.revoke":
    case "invitations.resend":
      return memberIng(b);
    case "rotation_bindings.update_to_defaults":
      return "Updating Rotation bindings to current defaults";
  }
}

/**
 * How a Remove, a Revoke, a Resend or an update to the defaults ended: its
 * lead, "Removed 38 members from the Payments Team.", with what was skipped
 * as it ran; with failures, a warning; nothing done, danger if any failed.
 */
function ending(b: BulkAction, lead: string, skipped: string[]): BulkLine {
  const failed = b.counts.failed;
  const n = (k: number) => k.toLocaleString();
  const seeFailed = `See the ${n(failed)} that failed`;
  if (b.counts.done === 0) {
    const rest =
      failed === 0
        ? skipped.join(" ")
        : skipped.length === 0
          ? failed === 1
            ? "It failed."
            : `All ${n(failed)} failed.`
          : [`${n(failed)} failed.`, ...skipped].join(" ");
    return {
      tone: failed > 0 ? "danger" : "info",
      running: false,
      lead,
      rest,
      see: failed > 0 ? seeFailed : "See each result",
      failed: failed > 0,
    };
  }
  return {
    tone: failed > 0 ? "warning" : "success",
    running: false,
    lead,
    rest: [failed > 0 && `${n(failed)} failed.`, ...skipped].filter(Boolean).join(" "),
    see: failed > 0 ? seeFailed : "See each result",
    failed: failed > 0,
  };
}

/** What a bulk action's line says to a screen reader: its words, with the true count. */
export function progressAnnouncement(b: BulkAction, now = Date.now()): string {
  const line = bulkLine(b, now);
  return `${line.lead} ${line.rest}`.trim();
}

/**
 * When the line is said again (§11.1): while it runs, as its count passes
 * each tenth, not every 2 seconds; otherwise whenever its words change, as
 * when rows still finishing after Stop fail.
 */
export function announcementMoment(b: BulkAction): string {
  if (b.status !== "running") return `${b.status} ${progressAnnouncement(b)}`;
  const { done, of } = progressOf(b);
  return `running ${String(of === 0 ? 0 : Math.floor((done / of) * 10))}`;
}

/**
 * How often a bulk action is read: every 2 seconds for its first minute,
 * then every 10 (§9.1), while it runs, and once stopped, while rows it had
 * started still finish. Not at all once nothing more can change.
 */
export function pollEvery(b: BulkAction | undefined, now = Date.now()): number | false {
  if (b === undefined) return false;
  const moving = b.status === "running" || (b.status === "stopped" && b.counts.running > 0);
  if (!moving) return false;
  const since = b.startedAt ? now - new Date(b.startedAt).getTime() : 0;
  return since < 60_000 ? 2_000 : 10_000;
}
