import type { InfiniteData, QueryKey, UseInfiniteQueryOptions } from "@tanstack/react-query";

import type { AuditEntry, AuditPage } from "./api/client";
import { usePagedList, type PagedList } from "./usePagedList";
import type { RowsAtATime } from "./useRowsAtATime";

/** What the audit log and every Activity list: their entries, newest first. */
export type AuditList = PagedList<AuditEntry, AuditPage>;

/**
 * An audit log's entries, a page at a time, for AuditTable: options gives
 * its query for a page of so many rows. Every audit log and Activity
 * shares one rows at a time.
 */
export function useAuditList<TKey extends QueryKey>(
  options: (
    rows: RowsAtATime,
  ) => UseInfiniteQueryOptions<AuditPage, Error, InfiniteData<AuditPage>, TKey, string>,
): AuditList {
  return usePagedList("audit", options, {
    items: (p) => p.entries,
    describe: (added, shown) =>
      `${added.toLocaleString()} older ${added === 1 ? "entry" : "entries"} shown. Showing ${shown.toLocaleString()}.`,
  });
}
