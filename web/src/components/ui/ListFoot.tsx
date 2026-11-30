import { ChevronDown } from "lucide-react";

import type { PagedListFoot } from "../../usePagedList";
import { isRowsAtATime, rowsChoices } from "../../useRowsAtATime";
import { Button } from "./Button";
import { controlFocus, controlMotion, cx } from "./styles";

/**
 * Under a list's table: how many rows are shown, Show more, and Rows at a
 * time, in three places across its width (lists-at-scale.md §4.2). Under
 * 640px of its own width it's three centred lines, the button the full
 * width. A list of 25 or fewer has none. With older, it's the audit log's,
 * which has no total and pages back in time: "Showing 25, the newest" and
 * Load 25 older.
 */
export function ListFoot({
  foot: { shown, total, hasMore, next, loading, rows, showMore, setRows, announcement, footRef },
  older = false,
  className,
}: {
  foot: PagedListFoot;
  older?: boolean;
  className?: string;
}) {
  if (!hasMore && !loading && shown <= rowsChoices[0]) return null;
  return (
    <div ref={footRef} className={cx("@container mt-3.5", className)}>
      <div className="grid grid-cols-1 items-center justify-items-center gap-2.5 text-[13px] text-fg-2 tabular-nums @min-[640px]:grid-cols-[1fr_auto_1fr] @min-[640px]:gap-x-3.5">
        <p className="@min-[640px]:justify-self-start">
          {hasMore ? (
            <>
              Showing <b className="font-semibold text-fg">{shown.toLocaleString()}</b>
              {total === undefined ? ", the newest" : ` of ${total.toLocaleString()}`}
            </>
          ) : (
            <>
              Showing all <b className="font-semibold text-fg">{shown.toLocaleString()}</b>
            </>
          )}
        </p>
        {hasMore ? (
          <Button
            size="sm"
            loading={loading}
            loadingLabel="Loading…"
            // Focus stays on it while its page loads, then moves to the first new row.
            keepFocus
            className="w-full @min-[640px]:w-auto"
            onClick={() => {
              if (!loading) showMore();
            }}
          >
            {older ? `Load ${next.toLocaleString()} older` : `Show ${next.toLocaleString()} more`}
          </Button>
        ) : (
          <span className="hidden @min-[640px]:block" />
        )}
        <label className="inline-flex items-center gap-1.5 text-xs whitespace-nowrap text-fg-3 @min-[640px]:justify-self-end">
          Rows at a time
          <span className="relative inline-flex">
            <select
              value={rows}
              onChange={(e) => {
                const n = Number(e.target.value);
                if (isRowsAtATime(n)) setRows(n);
              }}
              className={cx(
                "h-[26px] cursor-pointer appearance-none rounded-sm border border-border-strong bg-surface pr-6 pl-2 text-[12.5px] text-fg-2 tabular-nums",
                controlMotion,
                controlFocus,
              )}
            >
              {rowsChoices.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
            <ChevronDown
              aria-hidden
              size={13}
              className="pointer-events-none absolute top-1/2 right-1.5 -translate-y-1/2 text-fg-3"
            />
          </span>
        </label>
      </div>
      <p role="status" className="sr-only">
        {announcement}
      </p>
    </div>
  );
}
