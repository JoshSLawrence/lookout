import type { InfiniteData, UseInfiniteQueryResult } from "@tanstack/react-query";

import type { AuditPage } from "../api/client";
import { actingRoleLabel, describeAuditEntry } from "../labels";
import { Button, Cell, ErrorAlert, Loading, Table, Time } from "./ui";

/** A page of audit entries, newest first, with a button for older ones. */
export function AuditTable({ query }: { query: UseInfiniteQueryResult<InfiniteData<AuditPage>> }) {
  if (!query.data) return query.isError ? <ErrorAlert error={query.error} /> : <Loading />;
  // Failing to load older entries keeps the ones already shown.
  const olderError = query.isError ? query.error : null;
  const entries = query.data.pages.flatMap((p) => p.entries);
  if (entries.length === 0) {
    return <p className="text-sm text-stone-500">Nothing has been recorded yet.</p>;
  }
  return (
    <>
      <Table head={["When", "Who", "What"]}>
        {entries.map((e) => (
          <tr key={e.id}>
            <Cell className="whitespace-nowrap text-stone-600">
              <Time at={e.at} />
            </Cell>
            <Cell>
              {e.actor.account?.displayName ?? "Lookout"}
              <span className="block text-xs text-stone-500">{actingRoleLabel[e.actingRole]}</span>
            </Cell>
            <Cell>{describeAuditEntry(e)}</Cell>
          </tr>
        ))}
      </Table>
      {query.hasNextPage && (
        <div className="mt-4">
          <Button
            disabled={query.isFetchingNextPage}
            onClick={() => {
              void query.fetchNextPage();
            }}
          >
            Load older entries
          </Button>
        </div>
      )}
      <ErrorAlert error={olderError} />
    </>
  );
}
