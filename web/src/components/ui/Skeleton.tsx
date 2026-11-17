import { cx } from "./styles";

/** A placeholder block where content is loading. Size it with className. */
export function Skeleton({ className }: { className?: string }) {
  return (
    <span
      aria-hidden
      className={cx(
        "block animate-pulse rounded-sm bg-surface-3 motion-reduce:animate-none",
        className,
      )}
    />
  );
}

/**
 * Skeleton lines for something that's loading, read as "Loading…" by a
 * screen reader. It isn't a live region: a page's own status line, such as
 * the master list's row count, is the one role="status" on it.
 */
export function Loading({ label = "Loading…", lines = 3 }: { label?: string; lines?: number }) {
  return (
    <div className="mt-6 flex flex-col gap-2.5">
      <span className="sr-only">{label}</span>
      {Array.from({ length: lines }, (_, i) => (
        <Skeleton key={i} className={cx("h-4", i === lines - 1 ? "w-2/5" : "w-full max-w-xl")} />
      ))}
    </div>
  );
}

/** Skeleton rows for a Table that's loading, under its real header. */
export function SkeletonRows({ columns, rows = 3 }: { columns: number; rows?: number }) {
  return (
    <>
      {Array.from({ length: rows }, (_, r) => (
        <tr key={r} aria-hidden>
          {Array.from({ length: columns }, (_, c) => (
            <td key={c} className="px-2.5 py-[9px]">
              <Skeleton className={cx("h-4", c === 0 ? "w-3/4" : "w-1/2")} />
            </td>
          ))}
        </tr>
      ))}
    </>
  );
}
