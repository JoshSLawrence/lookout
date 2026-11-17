/** The Members page's tabs. */
export type MembersTab = "members" | "invitations";

/**
 * The Members page's search, as it lives in the URL: the open tab, unless
 * it's Members, the default.
 */
export interface MembersSearch {
  tab?: "invitations";
}

export function validateMembersSearch(search: Record<string, unknown>): MembersSearch {
  return search.tab === "invitations" ? { tab: "invitations" } : {};
}
