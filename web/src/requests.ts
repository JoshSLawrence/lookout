// The Requests view: Claim requests and Membership requests, merged from
// their two typed lists into one, then split into the view's tabs and
// filtered. The server says, per Request, whether the signed-in Account may
// decide or cancel it; nothing here works that out from roles.

import type { ClaimRequest, MembershipRequest } from "./api/client";

/** A Claim request or a Membership request. */
export type RequestItem =
  { kind: "claim"; request: ClaimRequest } | { kind: "membership"; request: MembershipRequest };

export type RequestKind = RequestItem["kind"];

export const requestKindLabel: Record<RequestKind, string> = {
  claim: "Claim request",
  membership: "Membership request",
};

/** The kind filter's plural names, as its chips say them. */
export const requestKindPlural: Record<RequestKind, string> = {
  claim: "Claim requests",
  membership: "Membership requests",
};

export type RequestsTab = "decide" | "yours" | "decided";

/**
 * The Requests view's tab and filters, as they live in the URL. The
 * filters are the page's, not one tab's: they stay as each tab opens.
 */
export interface RequestsSearch {
  /** To decide, the first tab, when unset. */
  tab?: Exclude<RequestsTab, "decide">;
  /** Both kinds when unset. */
  kind?: RequestKind;
  /** Only Requests about this Team. */
  teamId?: string;
}

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
// To decide, the first, has no parameter: an older link's ?tab=decide is
// dropped, which opens it.
const tabs = new Set<unknown>(["yours", "decided"]);
const kinds = new Set<unknown>(["claim", "membership"]);

/**
 * Keeps the Requests view's tab and filters from a URL's search, and drops
 * anything else, so a mistyped link shows the whole view rather than an
 * error.
 */
export function validateRequestsSearch(search: Record<string, unknown>): RequestsSearch {
  const out: RequestsSearch = {};
  if (tabs.has(search.tab)) out.tab = search.tab as Exclude<RequestsTab, "decide">;
  if (kinds.has(search.kind)) out.kind = search.kind as RequestKind;
  if (typeof search.teamId === "string" && uuidPattern.test(search.teamId)) {
    out.teamId = search.teamId.toLowerCase();
  }
  return out;
}

/** Both kinds of Request in one list, unordered. */
export function mergeRequests(
  claimRequests: readonly ClaimRequest[],
  membershipRequests: readonly MembershipRequest[],
): RequestItem[] {
  return [
    ...claimRequests.map((request) => ({ kind: "claim" as const, request })),
    ...membershipRequests.map((request) => ({ kind: "membership" as const, request })),
  ];
}

const time = (at: string | null) => (at === null ? 0 : Date.parse(at));

/**
 * The view's three tabs, from the pending and the decided Requests the
 * Account can see:
 *
 * - To decide: the pending ones it may approve or deny, oldest first.
 * - Yours: the pending ones it submitted, which are exactly those it may
 *   cancel, oldest first. Beside them, teams: its Teams' other pending
 *   requests, which it may only see.
 * - Decided: the rest, newest decision first.
 */
export function partitionRequests(
  pending: readonly RequestItem[],
  decided: readonly RequestItem[],
) {
  const oldestFirst = (a: RequestItem, b: RequestItem) =>
    time(a.request.createdAt) - time(b.request.createdAt);
  const open = pending.filter((r) => r.request.status === "pending").sort(oldestFirst);
  return {
    decide: open.filter((r) => r.request.canDecide),
    yours: open.filter((r) => r.request.canCancel),
    teams: open.filter((r) => !r.request.canDecide && !r.request.canCancel),
    decided: [...decided]
      .filter((r) => r.request.status !== "pending")
      .sort((a, b) => time(b.request.decidedAt) - time(a.request.decidedAt)),
  };
}

/** The Requests that match the kind and Team filters. */
export function filterRequests(
  requests: readonly RequestItem[],
  { kind, teamId }: Pick<RequestsSearch, "kind" | "teamId">,
): RequestItem[] {
  return requests.filter(
    (r) =>
      (kind === undefined || r.kind === kind) &&
      (teamId === undefined || r.request.team.id === teamId),
  );
}

/** How many pending Requests the Account may decide: the sidebar's count. */
export function toDecideCount(
  claimRequests: readonly ClaimRequest[] | undefined,
  membershipRequests: readonly MembershipRequest[] | undefined,
): number {
  const count = (rs: readonly { canDecide: boolean }[] | undefined) =>
    (rs ?? []).filter((r) => r.canDecide).length;
  return count(claimRequests) + count(membershipRequests);
}

/** Who asked: their name, or "a former member" once their Account is gone. */
export function requesterName(r: RequestItem): string {
  return r.request.requestedBy?.displayName ?? "a former member";
}

/**
 * What a Request asks, in a few words, for the accessible names of its
 * buttons: "the Payments Team’s request for billing-api", or "Alex Chen’s
 * request to join the Payments Team".
 */
export function requestName(r: RequestItem): string {
  return r.kind === "claim"
    ? `the ${r.request.team.name} Team’s request for ${r.request.appRegistration.displayName}`
    : `${requesterName(r)}’s request to join the ${r.request.team.name} Team`;
}

/** What the requester wrote: a Claim request's justification, or a Membership request's message. */
export function requestText(r: RequestItem): string | null {
  return r.kind === "claim" ? r.request.justification : r.request.message;
}
