import { MAX_SEARCH_LENGTH, cutToMaxLength } from "../../search";

/** The Members page's tabs. */
export type MembersTab = "members" | "invitations";

/** The longest member search the page keeps, in code points, as the one search takes. */
export const MAX_MEMBER_SEARCH_LENGTH = MAX_SEARCH_LENGTH;

/**
 * The Members page's search, as it lives in the URL: the open tab, unless
 * it's Members, the default; and with Members, the search, ?q=….
 */
export interface MembersSearch {
  tab?: "invitations";
  /** The members whose name, email or username has every word of it. */
  q?: string;
}

export function validateMembersSearch(search: Record<string, unknown>): MembersSearch {
  if (search.tab === "invitations") return { tab: "invitations" };
  // A search of digits only comes back from the URL as a number.
  if (typeof search.q === "string" || typeof search.q === "number") {
    const q = cutToMaxLength(String(search.q)).trim();
    if (q) return { q };
  }
  return {};
}
