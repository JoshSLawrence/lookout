import type { InfiniteData, UseInfiniteQueryResult } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ScrollText, SearchX } from "lucide-react";

import type { AuditEntry, AuditObject, AuditPage } from "../api/client";
import { OpenableObjects, actorLink, sentenceLinks } from "../auditLinks";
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

/**
 * An entry's sentence, with each object it names that has a page as a data
 * link to it, with orgSlug, where the page's objects say the reader may
 * open it and it isn't the page's own (own), as sentenceLinks says. The
 * link's text is the name; a screen reader hears its kind after it. A name
 * that isn't a link is plain text, unmarked.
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
  const sentence = auditSentence(entry);
  const links = orgSlug === undefined ? [] : sentenceLinks(sentence, orgSlug, objects, own);
  return sentence.map((part, i) => {
    if (typeof part === "string") return part;
    const link = links[i];
    if (link === undefined) return part.name;
    return (
      // Its kind is in its name, after the words it shows, rather than in
      // hidden text, which Chromium sets apart with a space ("Vault writer ,
      // Key Vault connection") and places outside the table's scroll
      // container, widening a phone's page.
      <Link key={link.key} {...link.link} className={dataLinkStyles} aria-label={link.label}>
        {part.name}
      </Link>
    );
  });
}

/**
 * Who wrote an entry: the member's name, a data link to their page where
 * the page's objects say the reader may open it (#294, D4), or Lookout.
 */
function Who({
  entry,
  orgSlug,
  objects,
}: {
  entry: AuditEntry;
  orgSlug?: string;
  objects: OpenableObjects;
}) {
  const name = entry.actor.account?.displayName ?? "Lookout";
  const link = orgSlug === undefined ? undefined : actorLink(orgSlug, entry, objects);
  if (link === undefined) return <span className="font-medium">{name}</span>;
  return (
    <Link {...link.link} className={`font-medium ${dataLinkStyles}`} aria-label={link.label}>
      {name}
    </Link>
  );
}

/**
 * A page of audit entries, newest first, with a button for older ones,
 * and a status line that counts what's shown. With filtered, it says
 * they match the filters, and an empty log offers Clear filters. With
 * orgSlug, the objects a sentence names link to their places, and Who to
 * the member's page, where the API says the reader may open them, except
 * own, the page's own object.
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
                  <Who entry={e} orgSlug={orgSlug} objects={objects} />
                  <span className="block text-xs text-fg-3">{actingRoleLabel[e.actingRole]}</span>
                </Cell>
                {/* A long name, such as a Key Vault secret's, breaks rather than widening the table. */}
                <Cell className="min-w-64 align-top [overflow-wrap:anywhere]">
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
