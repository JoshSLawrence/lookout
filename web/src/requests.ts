// The Requests view: Claim requests, Membership requests and Transfer
// requests, which the API lists together, a tab at a time, already
// filtered, searched and counted. The server says, per Request, whether the signed-in Account may
// decide or cancel it; nothing here works that out from roles.

import type {
  ClaimRequest,
  MembershipRequest,
  RequestListItem,
  RequestTab,
  TransferRequest,
} from "./api/client";
import { cutToMaxLength } from "./search";

/** A Claim request, a Membership request or a Transfer request. */
export type RequestItem =
  | { kind: "claim"; request: ClaimRequest }
  | { kind: "membership"; request: MembershipRequest }
  | { kind: "transfer"; request: TransferRequest };

export type RequestKind = RequestItem["kind"];

export const requestKindLabel: Record<RequestKind, string> = {
  claim: "Claim request",
  membership: "Membership request",
  transfer: "Transfer",
};

/** The kind filter's plural names, as its chips say them. */
export const requestKindPlural: Record<RequestKind, string> = {
  claim: "Claim requests",
  membership: "Membership requests",
  transfer: "Transfer requests",
};

/**
 * The Requests view's tabs: the API's lists but teams, your Teams' others,
 * which Yours shows beside your own.
 */
export type RequestsTab = Exclude<RequestTab, "teams">;

/**
 * The Requests view's tab and filters, as they live in the URL. The
 * filters are the page's, not one tab's: they stay as each tab opens.
 */
export interface RequestsSearch {
  /** To decide, the first tab, when unset. */
  tab?: Exclude<RequestsTab, "decide">;
  /** Every kind when unset. */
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
const kinds = new Set<unknown>(["claim", "membership", "transfer"]);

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
  if (item.transferRequest) return { kind: "transfer", request: item.transferRequest };
  throw new Error(`A ${item.kind} request with nothing in it`);
}

/**
 * The Team a Request is for: a Claim request's, the one to join, or the
 * one a Transfer request asks to take the app registration.
 */
export function requestTeam(r: RequestItem): { id: string | null; name: string } {
  return r.kind === "transfer" ? r.request.toTeam : r.request.team;
}

/**
 * What the search looks at in a Request, as the API searches it: who
 * asked, the Team, a Transfer request's other Team, and a Claim or
 * Transfer request's app registration, by name or application (client) ID.
 */
export function requestSearchFields(r: RequestItem): (string | null | undefined)[] {
  return [
    r.request.requestedBy?.displayName,
    requestTeam(r).name,
    ...(r.kind === "transfer" ? [r.request.fromTeam.name] : []),
    ...(r.kind === "membership"
      ? []
      : [r.request.appRegistration.displayName, r.request.appRegistration.appId]),
  ];
}

/** Who asked: their name, or "a former member" once their Account is gone. */
export function requesterName(r: RequestItem): string {
  return r.request.requestedBy?.displayName ?? "a former member";
}

/**
 * What a Request asks, in a few words, for the accessible names of its
 * buttons: "the Payments Team’s request for billing-api", "Alex Chen’s
 * request to join the Payments Team", or "the transfer of billing-api to
 * the Payments Team".
 */
export function requestName(r: RequestItem): string {
  switch (r.kind) {
    case "claim":
      return `the ${r.request.team.name} Team’s request for ${r.request.appRegistration.displayName}`;
    case "transfer":
      return `the transfer of ${r.request.appRegistration.displayName} to the ${r.request.toTeam.name} Team`;
    default:
      return `${requesterName(r)}’s request to join the ${r.request.team.name} Team`;
  }
}

/**
 * What the requester wrote: a Claim request's justification, a Membership
 * request's message, or a Transfer request's note.
 */
export function requestText(r: RequestItem): string | null {
  switch (r.kind) {
    case "claim":
      return r.request.justification;
    case "transfer":
      return r.request.note;
    default:
      return r.request.message;
  }
}

/** What the requester's words are called: "Justification", "Message" or "Note". */
export function requestTextName(r: RequestItem): string {
  return r.kind === "claim" ? "Justification" : r.kind === "transfer" ? "Note" : "Message";
}
