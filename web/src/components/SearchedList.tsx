import type { ReactNode } from "react";

import type { PagedList } from "../usePagedList";
import type { SearchedList } from "../useSearchedList";
import { Callout, ListStatus } from "./ui";

/**
 * The status line of a searched paged list (lists-at-scale.md §4.7, §5):
 * while a search is out, what it searches; with close matches, none of
 * the whole list, showing the closest; else how many match, of the whole
 * list when searched. Qualifiers go before the search, such as a filter.
 */
export function SearchedListStatus({
  list,
  paged,
  noun,
  whole,
  searchingCount = whole,
  qualifiers = [],
  covered,
  children,
}: {
  list: SearchedList<unknown>;
  paged: Pick<PagedList<unknown>, "foot" | "status">;
  /** What one row is, such as "Team". */
  noun: string;
  /** How many there are without the search, once known. */
  whole: number | undefined;
  /** What the line counts while a search is out, by default whole. */
  searchingCount?: number;
  qualifiers?: ReactNode[];
  /** Whether a SelectionBar is over it. */
  covered: boolean;
  /** Beside the count, such as the active filters. */
  children?: ReactNode;
}) {
  const quoted = list.q !== undefined && `“${list.q}”`;
  if (list.searching) {
    return (
      <ListStatus count={searchingCount} noun={noun} searching covered={covered} className="">
        {children}
      </ListStatus>
    );
  }
  if (list.closeMatches) {
    return (
      <ListStatus
        count={0}
        of={whole}
        noun={noun}
        qualifiers={[
          ...qualifiers,
          quoted,
          list.closest === 1
            ? "showing the closest"
            : `showing the ${String(list.closest)} closest`,
        ]}
        covered={covered}
        className=""
      >
        {children}
      </ListStatus>
    );
  }
  return (
    <ListStatus
      count={paged.foot.total}
      of={list.q === undefined ? undefined : whole}
      noun={noun}
      qualifiers={[...qualifiers, quoted]}
      loaded={paged.status}
      covered={covered}
      className=""
    >
      {children}
    </ListStatus>
  );
}

/** Over close matches, once they're the list's own: that nothing matched the search exactly. */
export function CloseMatchesNote({ list }: { list: SearchedList<unknown> }) {
  if (!list.closeMatches || list.narrowed || list.q === undefined) return null;
  return (
    <Callout tone="info" className="mb-3">
      <p>Nothing matches “{list.q}” exactly. These are close.</p>
    </Callout>
  );
}
