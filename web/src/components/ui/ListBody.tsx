import type { ReactNode } from "react";

import { SkeletonRows } from "./Skeleton";
import { Table, type Column } from "./Table";

/**
 * The body of a list, the same way everywhere: while its rows load, a
 * skeleton table under the real header, named as the table is and busy, and
 * "Loading…" for a screen reader; nothing if they couldn't load, as the
 * error above says why; empty once there are none; else children, the
 * table of the rows.
 */
export function ListBody<T>({
  rows,
  failed,
  head,
  label,
  loading,
  empty,
  children,
}: {
  /** The rows, or undefined while they load. */
  rows: T[] | undefined;
  /** Whether they couldn't load. */
  failed: boolean;
  /** The skeleton table's header: the real table's. */
  head: Column[];
  /** The skeleton table's name: the real table's. */
  label: string;
  /** What a screen reader says while they load: "Loading Teams…". */
  loading: string;
  /** What's shown when there are none, such as an EmptyState, or nothing. */
  empty: ReactNode;
  children: (rows: T[]) => ReactNode;
}) {
  if (rows === undefined) {
    if (failed) return null;
    return (
      <>
        <p className="sr-only">{loading}</p>
        <Table head={head} label={label} busy>
          <SkeletonRows columns={head.length} />
        </Table>
      </>
    );
  }
  return rows.length === 0 ? empty : children(rows);
}
