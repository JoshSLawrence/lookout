import type { InfiniteData, UseInfiniteQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ScrollText, SearchX } from "lucide-react";

import type { AuditEntry, AuditPage } from "../api/client";
import { auditObject, splitAround } from "../auditLinks";
import { actingRoleLabel, auditOutcome, describeAuditEntry } from "../labels";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  ListStatus,
  Pill,
  SkeletonRows,
  Table,
  Time,
  dataLinkStyles,
  type Column,
} from "./ui";

const columns: Column[] = ["When", "Who", "What"];

/**
 * An entry's sentence, with the Entra tenant, Key Vault connection,
 * Registered vault or Mail connection it's about as a data link to its
 * page, with orgSlug: for Organization admins, whose pages they are.
 */
function Sentence({ entry, orgSlug }: { entry: AuditEntry; orgSlug?: string }) {
  const sentence = describeAuditEntry(entry);
  const object = orgSlug === undefined ? undefined : auditObject(orgSlug, entry);
  const parts = object && splitAround(sentence, object);
  if (!object || !parts) return sentence;
  const [before, name, after] = parts;
  return (
    <>
      {before}
      <Link {...object.link} className={dataLinkStyles}>
        {name}
      </Link>
      {after}
    </>
  );
}

/**
 * A page of audit entries, newest first, with a button for older ones,
 * and a status line that counts what's shown. With filtered, it says
 * they match the filters, and an empty log offers Clear filters. With
 * orgSlug, an entry's Entra tenant, Key Vault connection, Registered vault
 * or Mail connection links to its page: only for Organization admins.
 */
export function AuditTable({
  query,
  label = "Audit log",
  filtered = false,
  onClearFilters,
  orgSlug,
}: {
  query: UseInfiniteQueryResult<InfiniteData<AuditPage>>;
  /** The table's name, such as Audit log, or Activity of a Team. */
  label?: string;
  filtered?: boolean;
  onClearFilters?: () => void;
  /** The Organization whose admin reads it, to link its objects. */
  orgSlug?: string;
}) {
  const entries = query.data?.pages.flatMap((p) => p.entries);
  const loading = entries === undefined && !query.isError;
  return (
    <>
      <ListStatus
        count={entries?.length}
        noun="entry"
        plural="entries"
        qualifiers={[
          filtered && "matching these filters",
          query.hasNextPage && "the newest, with older ones below",
        ]}
      />
      {loading && <p className="sr-only">Loading the audit log…</p>}
      {entries?.length === 0 &&
        (filtered ? (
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
        ))}
      {(loading || (entries !== undefined && entries.length > 0)) && (
        <Table head={columns} label={label}>
          {loading && <SkeletonRows columns={columns.length} />}
          {entries?.map((e) => {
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
                  <Sentence entry={e} orgSlug={orgSlug} />
                </Cell>
              </tr>
            );
          })}
        </Table>
      )}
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
      {/* Failing to load older entries keeps the ones already shown. */}
      <ErrorAlert error={query.error} />
    </>
  );
}
