// The Requests view: Claim requests and Membership requests, which the
// API lists together, a tab at a time, already filtered, searched and
// counted. The server says, per Request, whether the signed-in Account may
// decide or cancel it; nothing here works that out from roles.

import type { ClaimRequest, MembershipRequest, RequestListItem } from "./api/client";
import { cutToMaxLength } from "./search";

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
  /** The search: who asked, the Team or the app registration. */
  q?: string;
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
  // Trimmed and cut to the one search's 200 characters. A search of digits
  // only comes back from the URL as a number.
  if (typeof search.q === "string" || typeof search.q === "number") {
    const q = cutToMaxLength(String(search.q)).trim();
    if (q) out.q = q;
  }
  return out;
}

/** A request as the API lists it, as the view's tables take it. */
export function requestItem(item: RequestListItem): RequestItem {
  if (item.claimRequest) return { kind: "claim", request: item.claimRequest };
  if (item.membershipRequest) return { kind: "membership", request: item.membershipRequest };
  throw new Error(`A ${item.kind} request with nothing in it`);
}

/**
 * What the search looks at in a Request, as the API searches it: who
 * asked, the Team, and a Claim request's app registration, by name or
 * application (client) ID.
 */
export function requestSearchFields(r: RequestItem): (string | null | undefined)[] {
  return [
    r.request.requestedBy?.displayName,
    r.request.team.name,
    ...(r.kind === "claim"
      ? [r.request.appRegistration.displayName, r.request.appRegistration.appId]
      : []),
  ];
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
