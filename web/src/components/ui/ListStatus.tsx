import { Fragment, type ReactNode } from "react";

/**
 * The line above a list that reports it, the same way everywhere: how many,
 * in bold, of what, then each qualifier, such as an active filter, after a
 * middle dot, with no full stop. Without a count, such as while the list
 * loads, it holds its place and says nothing. Children go beside it, such
 * as the active filters' chips.
 */
export function ListStatus({
  count,
  of,
  noun,
  plural = `${noun}s`,
  qualifiers = [],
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
  children?: ReactNode;
}) {
  return (
    <div className="mb-2.5 flex min-h-6 flex-wrap items-center gap-x-3 gap-y-2 text-[13px] text-fg-2">
      <p role="status">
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
      </p>
      {children}
    </div>
  );
}
