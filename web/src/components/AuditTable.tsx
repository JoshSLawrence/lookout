import type { InfiniteData, UseInfiniteQueryResult } from "@tanstack/react-query";
import { ScrollText, SearchX } from "lucide-react";

import type { AuditPage } from "../api/client";
import { actingRoleLabel, auditOutcome, describeAuditEntry } from "../labels";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  Pill,
  SkeletonRows,
  Table,
  Time,
  type Column,
} from "./ui";

const columns: Column[] = ["When", "Who", "What"];

/**
 * A page of audit entries, newest first, with a button for older ones,
 * and a status line that counts what's shown. With filtered, it says
 * they match the filters, and an empty log offers Clear filters.
 */
export function AuditTable({
  query,
  label = "Audit log",
  filtered = false,
  onClearFilters,
}: {
  query: UseInfiniteQueryResult<InfiniteData<AuditPage>>;
  /** The table's name, such as Audit log, or Activity of a Team. */
  label?: string;
  filtered?: boolean;
  onClearFilters?: () => void;
}) {
  if (!query.data) {
    if (query.isError) return <ErrorAlert error={query.error} />;
    return (
      <>
        <p className="sr-only">Loading the audit log…</p>
        <Table head={columns} label={label}>
          <SkeletonRows columns={columns.length} />
        </Table>
      </>
    );
  }
  // Failing to load older entries keeps the ones already shown.
  const olderError = query.isError ? query.error : null;
  const entries = query.data.pages.flatMap((p) => p.entries);
  if (entries.length === 0) {
    return filtered ? (
      <EmptyState
        icon={SearchX}
        title="Nothing matches these filters"
        action={
          onClearFilters && (
            <Button variant="primary" size="sm" onClick={onClearFilters}>
              Clear filters
            </Button>
          )
        }
      >
        No audit entry matches them all.
      </EmptyState>
    ) : (
      <EmptyState icon={ScrollText} title="Nothing has been recorded yet">
        Every change appears here as it happens.
      </EmptyState>
    );
  }
  const count = `${String(entries.length)} ${entries.length === 1 ? "entry" : "entries"}`;
  return (
    <>
      <p role="status" className="mb-2.5 text-[13px] text-fg-2">
        {query.hasNextPage
          ? `The newest ${count}${filtered ? " that match these filters" : ""}. Load older ones below.`
          : `${count}${filtered ? (entries.length === 1 ? " matches" : " match") + " these filters" : ""}.`}
      </p>
      <Table head={columns} label={label}>
        {entries.map((e) => {
          const outcome = auditOutcome(e.action);
          return (
            <tr key={e.id}>
              <Cell className="align-top whitespace-nowrap text-fg-2 tabular-nums">
                <Time at={e.at} />
              </Cell>
              <Cell className="min-w-36 align-top">
                <span className="font-medium">{e.actor.account?.displayName ?? "Lookout"}</span>
                <span className="block text-xs text-fg-3">{actingRoleLabel[e.actingRole]}</span>
              </Cell>
              <Cell className="min-w-64 align-top">
                {outcome && (
                  <Pill tone={outcome.tone} dot className="mr-2 align-[1px]">
                    {outcome.label}
                  </Pill>
                )}
                {describeAuditEntry(e)}
              </Cell>
            </tr>
          );
        })}
      </Table>
      {query.hasNextPage && (
        <div className="mt-3.5 flex justify-center">
          <Button
            variant="ghost"
            size="sm"
            loading={query.isFetchingNextPage}
            loadingLabel="Loading…"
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
