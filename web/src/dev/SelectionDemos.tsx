import { useState } from "react";

import type { BulkAction } from "../api/client";
import { bulkLine, progressAnnouncement, progressOf } from "../bulkActions";
import { BulkLineView } from "../components/BulkActions";
import {
  Cell,
  ListStatus,
  Pill,
  SelectCell,
  SelectionBar,
  Section,
  Table,
  type SelectionWords,
} from "../components/ui";

// Selection and bulk actions (bulk-actions.md §3 to §9): the box column,
// the selection bar in each state of §4.1, and a bulk action's line as it
// runs and as it ends.

const rows = ["Payroll API", "HR Portal", "Build Pipeline", "Data Export"];

/** The bar, as it says each state, over the status line it covers. */
const states: {
  label: string;
  words: SelectionWords | undefined;
  actions: string[];
  /** A phone's width, where more than two actions are the first, then More (§11.2). */
  narrow?: boolean;
}[] = [
  {
    label: "Nothing selected: the status line, in the same 40px row",
    words: undefined,
    actions: [],
  },
  {
    label: "Three ticked; the action applies to one of them, so it says so",
    words: { count: 3, before: "", after: " selected" },
    actions: ["Clean up expired on 1 of 3…"],
  },
  {
    label: "The heading's box: the rows shown, and the rest by number",
    words: {
      count: 25,
      before: "All ",
      after: " shown are selected.",
      link: "Select all 886 that match these filters",
    },
    actions: ["Clean up expired…"],
  },
  {
    label: "All that match, less two: the action has no count",
    words: { count: 884, before: "", after: " of 886 that match these filters are selected." },
    actions: ["Clean up expired…"],
  },
  {
    label: "Two actions: Claim, then the one that deletes, last",
    words: { count: 3, before: "", after: " selected" },
    actions: ["Claim 1 of 3…", "Clean up expired on 2 of 3…"],
  },
  {
    label: "Three actions: Claim, Request, then the one that deletes, last",
    words: { count: 3, before: "", after: " selected" },
    actions: ["Claim 1 of 3…", "Request 1 of 3…", "Clean up expired on 2 of 3…"],
  },
  {
    label: "Three actions at 390px: the first, then More, with the one that deletes last in it",
    words: { count: 3, before: "", after: " selected" },
    actions: ["Claim 1 of 3…", "Request 1 of 3…", "Clean up expired on 2 of 3…"],
    narrow: true,
  },
];

/** A bulk action of 886 rows, 290 skipped as prepared, at a point in its run. */
function sample(over: Partial<BulkAction>, counts: Partial<BulkAction["counts"]>): BulkAction {
  return {
    id: "b0b0b0b0-0000-4000-8000-000000000001",
    action: "app_registrations.clean_up_expired",
    status: "running",
    preparedAt: "2026-11-29T14:05:00Z",
    expiresAt: "2026-11-29T14:20:00Z",
    selection: { kind: "query" },
    counts: {
      total: 886,
      skipped: 290,
      waiting: 0,
      running: 0,
      done: 0,
      failed: 0,
      notStarted: 0,
      ...counts,
    },
    skipped: [],
    clientSecretsToDelete: 0,
    clientSecretsDeleted: 0,
    estimatedSeconds: 0,
    ...over,
  };
}

const lines: { label: string; b: BulkAction }[] = [
  { label: "Running", b: sample({}, { waiting: 184, done: 412 }) },
  {
    label: "Everything done",
    b: sample({ status: "finished", clientSecretsDeleted: 668 }, { done: 596 }),
  },
  {
    label: "Some failed",
    b: sample({ status: "finished", clientSecretsDeleted: 665 }, { done: 593, failed: 3 }),
  },
  { label: "Nothing done", b: sample({ status: "finished" }, { failed: 596 }) },
  { label: "Stopped", b: sample({ status: "stopped" }, { done: 412, notStarted: 184 }) },
  {
    label: "A bulk Claim, done: the next step of the owner's workflow",
    b: sample(
      {
        action: "app_registrations.claim",
        status: "finished",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
      },
      { total: 62, skipped: 0, done: 62 },
    ),
  },
  {
    label: "A bulk Request, running",
    b: sample(
      {
        action: "app_registrations.request",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
      },
      { total: 6, skipped: 0, waiting: 4, done: 2 },
    ),
  },
  {
    label: "A bulk Request, done, one the Team had asked for already",
    b: sample(
      {
        action: "app_registrations.request",
        status: "finished",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
        skipped: [
          {
            reason: "request_pending",
            asItRan: true,
            message: "The Payments Team already has a pending request for it.",
            count: 1,
          },
        ],
      },
      { total: 6, skipped: 1, done: 5 },
    ),
  },
  {
    label: "A Team owner's Claim, some skipped for ownership",
    b: sample(
      {
        action: "app_registrations.claim",
        status: "finished",
        teamId: "7e7e7e7e-0000-4000-8000-000000000001",
        teamName: "Payments",
        skipped: [
          {
            reason: "not_entra_owner",
            asItRan: false,
            message: "You aren't one of its Entra owners, as of the last sync. Request it instead.",
            count: 3,
          },
        ],
      },
      { total: 12, skipped: 3, done: 9 },
    ),
  },
  {
    label: "A bulk Approve, done, two decided by the time Lookout came to them",
    b: sample(
      {
        action: "requests.approve",
        status: "finished",
        selection: { kind: "query", requestQuery: { tab: "decide" }, except: 0 },
        skipped: [
          {
            reason: "not_pending",
            asItRan: true,
            message: "Already denied by Sam Rivera.",
            count: 2,
          },
        ],
      },
      { total: 40, skipped: 2, done: 38 },
    ),
  },
  {
    label: "A Delete of Teams, done, one deleted by someone else first",
    b: sample(
      {
        action: "teams.delete",
        status: "finished",
        selection: { kind: "query", teamQuery: { q: "legacy" }, except: 0 },
        skipped: [
          { reason: "already_deleted", asItRan: true, message: "Already deleted.", count: 1 },
        ],
      },
      { total: 4, skipped: 1, done: 3 },
    ),
  },
];

export function Selections() {
  const [ticked, setTicked] = useState<ReadonlySet<string>>(
    new Set(["Payroll API", "Build Pipeline"]),
  );
  const head = ticked.size === 0 ? "none" : ticked.size === rows.length ? "all" : "some";
  return (
    <Section
      title="Selection and bulk actions"
      description="A table that pages, with a row action that means the same on every row, has a box column. While rows are ticked, the selection bar takes the status line’s place, with Clear and the actions, the one that deletes last, as a red ghost. A bulk action’s line counts its rows as it runs, and becomes its result."
    >
      {states.map((s) => (
        <div key={s.label} className={s.narrow ? "mb-4 max-w-[390px]" : "mb-4"}>
          <p className="mb-1.5 text-xs text-fg-3">{s.label}</p>
          <SelectionBar
            stick={false}
            status={(covered) => (
              <ListStatus
                count={886}
                of={5000}
                noun="app registration"
                qualifiers={["Expired, unmanaged"]}
                covered={covered}
                className=""
              />
            )}
            words={s.words}
            label={`Actions for the selected app registrations: ${s.label}`}
            actions={s.actions.map((label) => ({
              label,
              danger: label.startsWith("Clean up"),
              onClick: () => undefined,
            }))}
            onSelectAll={() => undefined}
            onClear={() => undefined}
          />
        </div>
      ))}
      <p className="mt-4 mb-2 text-sm text-fg-2">
        The box column: every row has a box, named for it; a selected row is --surface-2.
      </p>
      <Table
        label="Example app registrations, with selection"
        head={["Name", "Team", { label: "Client secrets", kind: "num" }]}
        selection={{
          head,
          label: `Select all ${String(rows.length)} shown`,
          onToggle: () => {
            setTicked(head === "all" ? new Set() : new Set(rows));
          },
        }}
      >
        {rows.map((r, i) => (
          <tr key={r} data-selected={ticked.has(r) || undefined}>
            <SelectCell
              checked={ticked.has(r)}
              label={`Select ${r}`}
              onChange={(on) => {
                const next = new Set(ticked);
                if (on) next.add(r);
                else next.delete(r);
                setTicked(next);
              }}
            />
            <Cell className="font-medium">{r}</Cell>
            <Cell>{i % 2 ? <span className="text-fg-3">Unclaimed</span> : "Payments"}</Cell>
            <Cell num>{i + 1}</Cell>
          </tr>
        ))}
      </Table>
      <p className="mt-6 mb-2 text-sm text-fg-2">
        A bulk action’s line, above the table: as it runs, then each way it ends.
      </p>
      <div className="flex flex-col gap-3">
        {lines.map(({ label, b }) => {
          const { done, of } = progressOf(b);
          return (
            <div key={label}>
              <p className="mb-1.5 flex items-center gap-2 text-xs text-fg-3">
                {label} <Pill>{b.status}</Pill>
              </p>
              <BulkLineView
                orgSlug="contoso"
                b={b}
                line={bulkLine(b, Date.parse("2026-11-29T14:06:00Z"))}
                announcement={progressAnnouncement(b)}
                progress={of === 0 ? 0 : done / of}
                onStop={() => undefined}
                onDismiss={() => undefined}
                onRequest={() => undefined}
              />
            </div>
          );
        })}
      </div>
    </Section>
  );
}
