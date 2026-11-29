import type { TeamFilters } from "../../api/queries";

/**
 * The Teams page's search and Your Teams / All Teams toggle, as they live in
 * the URL so a filtered list can be shared and survives a reload. They're
 * named as the API names them. Without mine, the page shows All Teams, so a
 * link that means the Account's own Teams says mine=true.
 */
export type TeamsSearch = TeamFilters;

/** The longest name search the API takes. */
export const MAX_TEAM_QUERY_LENGTH = 100;

/**
 * Keeps only what the API would accept in a URL's search, and drops the
 * rest, so a mistyped link shows the list rather than an error.
 */
export function validateTeamsSearch(search: Record<string, unknown>): TeamsSearch {
  const out: TeamsSearch = {};
  if (typeof search.q === "string" || typeof search.q === "number") {
    const q = String(search.q).trim().slice(0, MAX_TEAM_QUERY_LENGTH);
    if (q) out.q = q;
  }
  if (search.mine === true || search.mine === "true") out.mine = true;
  if (search.mine === false || search.mine === "false") out.mine = false;
  return out;
}
