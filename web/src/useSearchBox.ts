import { useEffect, useEffectEvent } from "react";

import { cutToMaxLength } from "./search";
import { trimmedSearch, useUrlSearchBox } from "./useUrlSearchBox";

/** How long a search box waits for typing to stop before it searches (§5.5). */
export const SEARCH_DELAY_MS = 150;

/** A SearchBox's state, from useSearchBox. */
export interface SearchBoxState {
  /** What the box shows, spaces and all. */
  text: string;
  setText: (text: string) => void;
  /** Searches for what's typed now, rather than once typing stops. */
  searchNow: () => void;
  /** Empties the box, and searches for nothing at once. */
  clear: () => void;
  /** To spread on the input, so the URL never rewrites it mid-composition. */
  composition: {
    onCompositionStart: () => void;
    onCompositionEnd: () => void;
  };
}

/**
 * A search box whose search is in the URL (lists-at-scale.md §5.5), for
 * SearchBox. search is the URL's; onSearch puts a new one there, in place of
 * the entry it's on, and the list's query, keyed on it, asks the server, so
 * a newer search leaves the one in flight, whose request is then aborted. It
 * searches SEARCH_DELAY_MS after typing stops, and at once on searchNow, as
 * on Enter or leaving the box, and on clear. It searches only while active,
 * such as while its tab is the one open.
 *
 * What's typed is trimmed, and cut to 200 characters (code points, as the
 * server counts them), for the URL; the box keeps it as typed. While an
 * input method composes, the URL never rewrites the box, and what's typed is
 * searched for all the same, as keyboards that suggest words, such as
 * Android's, compose every word (useUrlSearchBox). The Enter and Escape that
 * confirm or cancel a composition are the input method's (SearchBox).
 */
export function useSearchBox({
  search,
  onSearch,
  active = true,
  delay = SEARCH_DELAY_MS,
}: {
  search: string | undefined;
  onSearch: (search: string | undefined) => void;
  active?: boolean;
  delay?: number;
}): SearchBoxState {
  const { text, setText, typed, sent, composition } = useUrlSearchBox(search, (t) =>
    trimmedSearch(cutToMaxLength(t)),
  );
  const send = (value: string | undefined) => {
    sent(value);
    onSearch(value);
  };
  const searchNow = () => {
    if (active && typed !== search) send(typed);
  };
  const searchLater = useEffectEvent(searchNow);
  useEffect(() => {
    if (!active || typed === search) return;
    const timer = setTimeout(searchLater, delay);
    return () => {
      clearTimeout(timer);
    };
  }, [active, typed, search, delay]);
  return {
    text,
    setText,
    searchNow,
    clear: () => {
      setText("");
      if (active && search !== undefined) send(undefined);
    },
    composition,
  };
}
