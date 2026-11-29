import type { InfiniteData, UseInfiniteQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ScrollText, SearchX } from "lucide-react";

import type { AuditEntry, AuditObject, AuditPage } from "../api/client";
import { OpenableObjects, auditNamePage, auditObjectKind } from "../auditLinks";
import { actingRoleLabel, auditOutcome, auditSentence } from "../labels";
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

/** The most links a sentence has: more would run together. */
const maxLinks = 3;

/**
 * An entry's sentence, with each object it names that has a page as a data
 * link to it, with orgSlug, where the page's objects say the reader may
 * open it and it isn't the page's own (own). The link's text is the name;
 * a screen reader hears its kind after it. A name that isn't a link is
 * plain text, unmarked, and so is an object's name after its first link,
 * and any after maxLinks.
 */
function Sentence({
  entry,
  orgSlug,
  objects,
  own,
}: {
  entry: AuditEntry;
  orgSlug?: string;
  objects: OpenableObjects;
  own?: AuditObject;
}) {
  const linked = new Set<string>();
  return auditSentence(entry).map((part) => {
    if (typeof part === "string") return part;
    const key = `${part.type}:${part.id}`;
    const link =
      orgSlug === undefined || linked.has(key) || linked.size >= maxLinks
        ? undefined
        : auditNamePage(orgSlug, part, objects, own);
    if (link === undefined) return part.name;
    linked.add(key);
    return (
      // Its kind is in its name, after the words it shows, rather than in
      // hidden text, which Chromium sets apart with a space ("Vault writer ,
      // Key Vault connection") and places outside the table's scroll
      // container, widening a phone's page.
      <Link
        key={key}
        {...link}
        className={dataLinkStyles}
        aria-label={`${part.name}, ${auditObjectKind[part.type]}`}
      >
        {part.name}
      </Link>
    );
  });
}

/**
 * A page of audit entries, newest first, with a button for older ones,
 * and a status line that counts what's shown. With filtered, it says
 * they match the filters, and an empty log offers Clear filters. With
 * orgSlug, the objects a sentence names link to their pages where the API
 * says the reader may open them, except own, the page's own object.
 */
export function AuditTable({
  query,
  label = "Audit log",
  filtered = false,
  onClearFilters,
  orgSlug,
  own,
}: {
  query: UseInfiniteQueryResult<InfiniteData<AuditPage>>;
  /** The table's name, such as Audit log, or Activity of a Team. */
  label?: string;
  filtered?: boolean;
  onClearFilters?: () => void;
  /** The Organization whose objects to link. */
  orgSlug?: string;
  /** The page's own object, as an Activity's, which isn't linked. */
  own?: AuditObject;
}) {
  const entries = query.data?.pages.flatMap((p) => p.entries);
  const objects = new OpenableObjects(query.data?.pages);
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
                  <Sentence entry={e} orgSlug={orgSlug} objects={objects} own={own} />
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
