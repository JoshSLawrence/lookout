import { Fragment, type ReactNode } from "react";

import type { PagedListStatus } from "../../usePagedList";
import { cx, linkStyles } from "./styles";

/**
 * The line above a list that reports it, the same way everywhere: how many,
 * in bold, of what, then each qualifier, such as an active filter, after a
 * middle dot, with no full stop. Without a count, such as while the list
 * loads, it holds its place and says nothing. Children go beside it, such
 * as the active filters' chips. A paged list's (loaded) says how old its
 * rows are once they're a minute old, with Refresh, which starts it again
 * at its top (lists-at-scale.md §4.5). The age is outside the live region,
 * so it isn't read out each minute.
 */
export function ListStatus({
  count,
  of,
  noun,
  plural = `${noun}s`,
  qualifiers = [],
  loaded,
  children,
}: {
  count: number | undefined;
  /** How many there are in all, when count is of those matching a search. */
  of?: number;
  /** What one is, such as "app registration". */
  noun: string;
  /** What several are, unless that's the noun and an s. */
  plural?: string;
  /** What else to say of the list, in order. Those that are false are left out. */
  qualifiers?: ReactNode[];
  /** A paged list's rows' age and Refresh, from usePagedList. */
  loaded?: PagedListStatus;
  children?: ReactNode;
}) {
  return (
    <div className="mb-2.5 flex min-h-6 flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-fg-2">
      <p>
        <span role="status" ref={loaded?.ref}>
          {count !== undefined && (
            <>
              <b className="font-semibold text-fg">{count.toLocaleString()}</b>
              {of !== undefined && ` of ${of.toLocaleString()}`}
              {` ${(of ?? count) === 1 ? noun : plural}`}
              {qualifiers
                .filter((q) => q !== undefined && q !== null && q !== false)
                .map((q, i) => (
                  // They're few, and keep their order.
                  <Fragment key={i}> · {q}</Fragment>
                ))}
            </>
          )}
        </span>
        {count !== undefined && loaded?.ago !== undefined && (
          <>
            {` · loaded ${loaded.ago} `}
            <button
              type="button"
              onClick={loaded.refresh}
              className={cx("cursor-pointer font-medium", linkStyles)}
            >
              Refresh
            </button>
          </>
        )}
      </p>
      {children}
    </div>
  );
}
