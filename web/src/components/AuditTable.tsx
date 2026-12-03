import { Link } from "@tanstack/react-router";
import { ScrollText, SearchX } from "lucide-react";
import type { ReactNode } from "react";

import type { AuditEntry, AuditObject } from "../api/client";
import type { AuditList } from "../auditList";
import { OpenableObjects, actorLink, sentenceLinks } from "../auditLinks";
import { actingRoleLabel, auditOutcome, auditSentence } from "../labels";
import { BindingName } from "./BindingName";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  ListFoot,
  ListStatus,
  Name,
  Pill,
  Row,
  SkeletonRows,
  Table,
  Time,
  dataLinkStyles,
  type Column,
  type PillTone,
} from "./ui";

// What, the sentence, takes the spare width: When and Who are as wide as
// what's in them, Who 170px at most for a long name (direction.md, Names).
const columns: Column[] = ["When", "Who", { label: "What", className: "w-full" }];

// Each column's cells. Stacked, under 640px of the table's width: When at
// 12px; Who 2px under it, on a 24px line, with the role after the name;
// What at 14px on 24px lines. A link's box is then its whole line, so two
// on wrapped lines never share a tap area: Inter's text box is 16px tall at
// 13.5px, 4px under the line's top, and 17px at 14px, 3px under it.

/** An entry's When cell. */
export function WhenCell({ children }: { children: ReactNode }) {
  return (
    <Cell className="align-top whitespace-nowrap text-fg-2 tabular-nums @max-[40rem]:text-xs">
      {children}
    </Cell>
  );
}

/**
 * An entry's Who cell: who, then the role they acted in, under the name,
 * or after it and " · " once the table is stacked. The name is a Name, two
 * lines at most (direction.md, Names), in a column of 170px, as What takes
 * the rest. Stacked, it's an inline box as wide as the name, up to the
 * row's width, so the role follows a short name on its line and a long
 * one's next line. What it holds, a link or plain text, is a block of 24px
 * lines, so a link's box is its lines, each the 24px tap area, with no
 * padding: an inline link needs 4px above and below its text to fill its
 * line, and a block's would reach into What's first line.
 */
export function WhoCell({ children, actingRole }: { children: ReactNode; actingRole: string }) {
  return (
    <Cell className="align-top @max-[40rem]:mt-0.5 @max-[40rem]:leading-6">
      <Name
        anywhere
        className="@min-[40rem]:min-w-37.5 @max-[40rem]:inline-block @max-[40rem]:max-w-full @max-[40rem]:align-top"
      >
        {children}
      </Name>
      {/* A screen reader hears the spaces, not the dot. */}
      <span className="hidden text-xs text-fg-3 @max-[40rem]:inline">
        {" "}
        <span aria-hidden>·</span>{" "}
      </span>
      <span className="block text-xs text-fg-3 @max-[40rem]:inline">{actingRole}</span>
    </Cell>
  );
}

/** An entry's What cell: its outcome's Pill, if it has one, then its sentence. */
export function WhatCell({
  outcome,
  children,
}: {
  outcome?: { tone: PillTone; label: string } | null;
  children: ReactNode;
}) {
  return (
    // A long name, such as a Key Vault secret's, breaks rather than widening the table.
    <Cell className="min-w-64 align-top [overflow-wrap:anywhere] @max-[40rem]:text-body @max-[40rem]:leading-6 @max-[40rem]:[&_a]:pt-[3px] @max-[40rem]:[&_a]:pb-1">
      {outcome && (
        <Pill tone={outcome.tone} dot className="mr-2 align-[1px]">
          {outcome.label}
        </Pill>
      )}
      {children}
    </Cell>
  );
}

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
    // A Rotation binding is named vault first, as BindingName draws it.
    const shown = part.binding ? (
      <BindingName key={i} binding={part.binding} form="inline" />
    ) : (
      part.name
    );
    if (link === undefined) return shown;
    return (
      // Its kind is in its name, after the words it shows, rather than in
      // hidden text, which Chromium sets apart with a space ("Vault writer ,
      // Key Vault connection") and places outside the table's scroll
      // container, widening a phone's page.
      <Link key={link.key} {...link.link} className={dataLinkStyles} aria-label={link.label}>
        {shown}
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
 * A page of audit entries, newest first, with a foot that loads older ones,
 * and a status line that counts what's shown. With filtered, it says
 * they match the filters, and an empty log offers Clear filters. With
 * orgSlug, the objects a sentence names link to their places, and Who to
 * the member's page, where the API says the reader may open them, except
 * own, the page's own object.
 */
export function AuditTable({
  list,
  label = "Audit log",
  filtered = false,
  onClearFilters,
  orgSlug,
  own,
}: {
  list: AuditList;
  /** The table's name, such as Audit log, or Activity of a Team. */
  label?: string;
  filtered?: boolean;
  onClearFilters?: () => void;
  /** The Organization whose objects to link. */
  orgSlug?: string;
  /** The page's own object, as an Activity's, which isn't linked. */
  own?: AuditObject;
}) {
  const { query } = list;
  const entries = list.items;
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
          list.foot.hasMore && "the newest, with older ones below",
        ]}
        loaded={list.status}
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
        // Stacked where it's narrower than 640px, as on a phone: When, then
        // Who with the role after the name, then What at the full width
        // (docs/design/proposals/audit-table-phone.md).
        <Table head={columns} label={label} stack>
          {loading && <SkeletonRows columns={columns.length} />}
          {entries?.map((e) => (
            <Row key={e.id}>
              <WhenCell>
                <Time at={e.at} />
              </WhenCell>
              <WhoCell actingRole={actingRoleLabel[e.actingRole]}>
                <Who entry={e} orgSlug={orgSlug} objects={objects} />
              </WhoCell>
              <WhatCell outcome={auditOutcome(e.action)}>
                <Sentence entry={e} orgSlug={orgSlug} objects={objects} own={own} />
              </WhatCell>
            </Row>
          ))}
        </Table>
      )}
      <ListFoot foot={list.foot} older />
      {/* Failing to load older entries keeps the ones already shown. */}
      <ErrorAlert error={query.error} />
    </>
  );
}
