import { Fragment, useSyncExternalStore, type ReactNode } from "react";

import { formatLag } from "../../labels";
import { pagedListFreshMs, type PagedListStatus } from "../../usePagedList";
import { cx, linkStyles } from "./styles";

/**
 * The clock the age is read from: to the second, rounded up, so an age is
 * never said younger than it is. It ticks every 10 seconds, so the line
 * alone is drawn again as it moves, and is read again whenever the line is.
 */
function subscribeToClock(onChange: () => void) {
  const timer = setInterval(onChange, 10_000);
  return () => {
    clearInterval(timer);
  };
}
function clock() {
  return Math.ceil(Date.now() / 1000) * 1000;
}

/** How long ago a paged list's rows loaded, such as "12 min ago", when the line says so. */
function useAgo(loaded: PagedListStatus | undefined): string | undefined {
  const now = useSyncExternalStore(subscribeToClock, clock);
  if (loaded?.loadedAt === undefined) return undefined;
  const age = Math.max(0, now - loaded.loadedAt);
  if (age < pagedListFreshMs && !loaded.outOfDate) return undefined;
  return `${formatLag(Math.floor(age / 1000))} ago`;
}

/**
 * The line above a list that reports it, the same way everywhere: how many,
 * in bold, of what, then each qualifier, such as an active filter, after a
 * middle dot, with no full stop. Without a count, such as while the list
 * loads, it holds its place and says nothing. Children go beside it, such
 * as the active filters' chips. A paged list's (loaded) says how old its
 * rows are once they're a minute old, or whenever they're marked out of
 * date, with Refresh, which starts it again at its top (lists-at-scale.md
 * §4.5). The age is outside the live region,
 * so it isn't read out each minute. While a search is out (searching), it
 * says what's searched instead, "Searching 300 Teams…", count being the
 * whole list's (§4.7), or "Searching Teams…" until that's known. Covered,
 * by a SelectionBar, it keeps its place but can't be seen or reached, but
 * for its count, which a screen reader still has (bulk-actions.md §11.1).
 */
export function ListStatus({
  count,
  of,
  noun,
  plural = `${noun}s`,
  qualifiers = [],
  loaded,
  searching = false,
  covered = false,
  className = "mb-2.5",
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
  /** Whether a search of the list is out, when count is how many it searches. */
  searching?: boolean;
  /** Whether a SelectionBar is over it. */
  covered?: boolean;
  /** Its margin, by default the 10px above a table. */
  className?: string;
  children?: ReactNode;
}) {
  const ago = useAgo(loaded);
  return (
    <div
      className={cx(
        "flex min-h-6 flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-fg-2",
        covered && "invisible",
        className,
      )}
    >
      <p>
        <span role="status" ref={loaded?.ref} className={covered ? "visible sr-only" : undefined}>
          {searching &&
            (count === undefined
              ? `Searching ${plural}…`
              : `Searching ${count.toLocaleString()} ${count === 1 ? noun : plural}…`)}
          {count !== undefined && !searching && (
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
        {count !== undefined && !searching && loaded !== undefined && ago !== undefined && (
          <>
            {` · loaded ${ago} `}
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
