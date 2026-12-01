import { MAX_SEARCH_LENGTH, cutToMaxLength } from "../../search";

/** The Members page's tabs. */
export type MembersTab = "members" | "invitations";

/** The longest member search the page keeps, in code points, as the one search takes. */
export const MAX_MEMBER_SEARCH_LENGTH = MAX_SEARCH_LENGTH;

/**
 * The Members page's search, as it lives in the URL: the open tab, unless
 * it's Members, the default; and the open tab's search, ?q=…, as each tab
 * is a list with a search box.
 */
export interface MembersSearch {
  tab?: "invitations";
  /**
   * On Members, the members whose name, email or username has every word
   * of it; on Invitations, the Invitations whose email address has.
   */
  q?: string;
}

export function validateMembersSearch(search: Record<string, unknown>): MembersSearch {
  const tab = search.tab === "invitations" ? ({ tab: "invitations" } as const) : {};
  // A search of digits only comes back from the URL as a number.
  if (typeof search.q === "string" || typeof search.q === "number") {
    const q = cutToMaxLength(String(search.q)).trim();
    if (q) return { ...tab, q };
  }
  return tab;
}
