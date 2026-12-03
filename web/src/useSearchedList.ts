import { useState } from "react";

import { matches } from "./search";
import type { PagedList } from "./usePagedList";

/** The rows last drawn, kept while a new search is out, to narrow at once in the browser. */
interface Drawn<TItem> {
  /** Which list they're of: its cached pages, as the query has them, the search and the scope. */
  pages: unknown;
  q: string | undefined;
  scope: string | undefined;
  items: TItem[];
}

/** A searched paged list's rows, as they're to be drawn, and what its status line and Callout say. */
export interface SearchedList<TItem> {
  /** The search the rows are of: the URL's. */
  q: string | undefined;
  /** Whether a search is out: typed, and not yet in the URL, or in it and not yet answered. */
  searching: boolean;
  /** Whether the rows are those last drawn, narrowed in the browser while the search is out. */
  narrowed: boolean;
  /** The rows to draw, or undefined while the first page loads. */
  items: TItem[] | undefined;
  /** What to mark in the rows: the search, what's typed while narrowed, or nothing for close matches. */
  mark: string | undefined;
  /** Whether nothing matched, and the rows are the closest instead. */
  closeMatches: boolean;
  /** How many close matches there are, when they're shown. */
  closest: number;
}

/**
 * A paged list searched by the API (lists-at-scale.md §5, §6), as it's to
 * be drawn: while a search is out, the rows last drawn, narrowed at once by
 * the same rules as the server's (§5.1); otherwise the list's own. The rows
 * kept are taken again whenever the cached pages change, as when a change
 * puts a row in place, so the narrowed rows are never older than those
 * drawn.
 */
export function useSearchedList<TItem, TPage extends { closeMatches?: boolean }>(
  paged: PagedList<TItem, TPage>,
  {
    q,
    typed,
    fields,
    scope,
  }: {
    /** The URL's search. */
    q: string | undefined;
    /** What's typed, as it's searched for. */
    typed: string | undefined;
    /** What a row is searched by. */
    fields: (item: TItem) => readonly (string | null | undefined)[];
    /**
     * What else the list is of, such as a toggle or its filters, as a key:
     * rows drawn for another don't narrow.
     */
    scope?: string;
  },
): SearchedList<TItem> {
  const pages = paged.query.data?.pages;
  const [drawn, setDrawn] = useState<Drawn<TItem>>();
  if (
    paged.items !== undefined &&
    (drawn === undefined ||
      drawn.pages !== pages ||
      drawn.q !== q ||
      drawn.scope !== scope ||
      drawn.items.length !== paged.items.length)
  ) {
    setDrawn({ pages, q, scope, items: paged.items });
  }
  const searching =
    typed !== undefined && (typed !== q || (paged.items === undefined && !paged.query.isError));
  const narrowed =
    searching && drawn !== undefined && drawn.scope === scope
      ? drawn.items.filter((item) => matches(fields(item), typed))
      : undefined;
  const closeMatches = pages?.[0]?.closeMatches === true;
  return {
    q,
    searching,
    narrowed: narrowed !== undefined,
    items: narrowed ?? paged.items,
    mark: narrowed ? typed : closeMatches ? undefined : q,
    closeMatches,
    // Close matches come as one page, with none after it.
    closest: closeMatches ? (paged.items?.length ?? 0) : 0,
  };
}
