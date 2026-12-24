import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { SearchX } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import {
  loadFailed,
  type AppRegistrationFilters,
  type BulkAction,
  type BulkActionItem,
  type BulkActionItemState,
  type BulkSelection,
} from "../../api/client";
import {
  bulkActionItems,
  bulkActionItemsQuery,
  bulkActionQuery,
  myBulkActionsQuery,
  stopBulkAction,
  teamQuery,
} from "../../api/queries";
import {
  bulkActionTitles,
  bulkResultPage,
  onRequests,
  onTeams,
  pollEvery,
  rowNoun,
} from "../../bulkActions";
import { differsSaid, onBindings } from "../../bulkBindings";
import { onInvitations, onMembers } from "../../bulkMembers";
import { BulkConfirmDialog } from "../../components/BulkActions";
import {
  Button,
  Cell,
  EmptyState,
  ErrorAlert,
  ListFoot,
  ListStatus,
  Loading,
  Name,
  PageHeader,
  Pill,
  SkeletonRows,
  Table,
  Time,
  cx,
  dataLinkStyles,
  pageWidth,
  type PillTone,
} from "../../components/ui";
import { usePagedList } from "../../usePagedList";
import { useReplaceSearch } from "../../useUrlSearch";
import { useWidth } from "../../useWidth";
import { requestKindPlural } from "../../requests";
import { FiltersSaid } from "./AppRegistrationsPage";
import { outcomeFilters, validateBulkActionSearch, type OutcomeFilter } from "./bulkActionSearch";
import { ToggleChip } from "./TeamsPage";
import { useOrgSlug } from "./useOrgSlug";

/** Each row's outcome, as a Pill: its word, and its tone (§9.3). */
const outcomePills: Record<BulkActionItemState, { label: string; tone: PillTone; dot: boolean }> = {
  done: { label: "Done", tone: "success", dot: true },
  skipped: { label: "Skipped", tone: "neutral", dot: false },
  failed: { label: "Failed", tone: "danger", dot: true },
  waiting: { label: "Waiting", tone: "info", dot: true },
  running: { label: "Running", tone: "info", dot: true },
  not_started: { label: "Not started", tone: "outline", dot: false },
};

/** What the rows say when there are none, for each chip: "yet" only while rows may still be done. */
function emptyWords(outcome: OutcomeFilter | undefined, b: BulkAction): string {
  switch (outcome) {
    case undefined:
      return "It has no rows.";
    case "done":
      return b.status === "running" || b.status === "prepared"
        ? "None of its rows is done yet."
        : "None of its rows was done.";
    case "skipped":
      return "None of its rows was skipped.";
    case "failed":
      return "None of its rows failed.";
  }
}

/** The bulk action's own state, as its header's Pill. */
const statusPills: Record<BulkAction["status"], { label: string; tone: PillTone; dot: boolean }> = {
  prepared: { label: "Prepared", tone: "outline", dot: false },
  running: { label: "Running", tone: "info", dot: true },
  finished: { label: "Finished", tone: "success", dot: false },
  stopped: { label: "Stopped", tone: "neutral", dot: false },
};

/** The crumb: the action, as the page's title. */
export function BulkActionCrumb(): string {
  const { orgSlug = "", bulkActionId = "" } = useParams({ strict: false });
  const b = useQuery({ ...bulkActionQuery(orgSlug, bulkActionId), enabled: false });
  return b.data ? bulkActionTitles[b.data.action] : "Bulk action";
}

/**
 * A bulk action's result page (bulk-actions.md §9.3): what it did, every
 * row with what was done or why not, a page at a time, filtered by
 * outcome. It's reached from its line above the list, and from the audit
 * log. While it runs it can be stopped; once any failed, they can be tried
 * again on their own.
 */
export function BulkActionPage() {
  const orgSlug = useOrgSlug();
  const { bulkActionId } = useParams({ strict: false });
  if (bulkActionId === undefined) {
    throw new Error(
      "BulkActionPage is only for /o/$orgSlug/bulk-actions/$bulkActionId, and those under Requests, Teams, Defaults, Members and a Team",
    );
  }
  const one = useQuery({
    ...bulkActionQuery(orgSlug, bulkActionId),
    refetchInterval: (q) => pollEvery(q.state.data),
    retry: false,
  });
  if (one.isPending) return <Loading />;
  // A poll that fails for a moment leaves the page as it was.
  if (loadFailed(one) || one.data === undefined) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Bulk action" />
        <ErrorAlert error={one.error} />
      </main>
    );
  }
  // Keyed by the bulk action, so another one, such as after Try the failed
  // again, starts with none of this one's state.
  return <Result key={one.data.id} orgSlug={orgSlug} b={one.data} error={one.error} />;
}

function Result({
  orgSlug,
  b,
  error,
}: {
  orgSlug: string;
  b: BulkAction;
  /** Why the last poll failed, while what last loaded is shown. */
  error: Error | null;
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const search = validateBulkActionSearch(useSearch({ strict: false }));
  const replaceSearch = useReplaceSearch();
  const status = statusPills[b.status];
  const stop = useMutation({
    mutationFn: () => stopBulkAction(orgSlug, b.id),
    onSuccess: (res) => {
      queryClient.setQueryData(bulkActionQuery(orgSlug, res.id).queryKey, res);
      void queryClient.invalidateQueries({ queryKey: myBulkActionsQuery(orgSlug).queryKey });
    },
  });
  // Try the failed ones again: a new bulk action of those rows only (§8.5).
  const [retry, setRetry] = useState<BulkSelection>();
  const failedIds = useMutation({
    mutationFn: async () => {
      const ids: string[] = [];
      let cursor: string | undefined;
      do {
        const p = await bulkActionItems(orgSlug, b.id, { outcome: "failed", cursor });
        ids.push(...p.items.map((i) => i.objectId));
        cursor = p.nextCursor;
      } while (cursor);
      return ids;
    },
    onSuccess: (ids) => {
      // A Team's Remove's rows are the Team's members: the Team goes with them.
      setRetry(
        b.action === "team_members.remove" && b.teamId !== undefined
          ? { teamId: b.teamId, ids }
          : { ids },
      );
    },
  });
  const tryAgain = useRef<HTMLButtonElement>(null);
  const failed = b.counts.failed;

  // The rows reload as they change, at most every 10 seconds, and once it ends.
  const settled = b.counts.done + b.counts.failed + b.counts.skipped + b.counts.notStarted;
  const last = useRef({ settled, at: 0 });
  useEffect(() => {
    if (last.current.settled === settled) return;
    const now = Date.now();
    if (b.status === "running" && now - last.current.at < 10_000) return;
    last.current = { settled, at: now };
    void queryClient.invalidateQueries({
      queryKey: ["orgs", orgSlug, "bulk-actions", "items", b.id],
    });
  }, [settled, b.status, b.id, orgSlug, queryClient]);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={bulkActionTitles[b.action]}
        pills={
          <Pill tone={status.tone} dot={status.dot}>
            {status.label}
          </Pill>
        }
        description={<StartedBy orgSlug={orgSlug} b={b} />}
        actions={
          b.status === "running" ? (
            <Button
              onClick={() => {
                stop.mutate();
              }}
              loading={stop.isPending}
              loadingLabel="Stopping…"
            >
              Stop
            </Button>
          ) : failed > 0 ? (
            <Button
              ref={tryAgain}
              onClick={() => {
                failedIds.mutate();
              }}
              loading={failedIds.isPending}
              loadingLabel="Loading the failed ones…"
            >
              Try the {failed.toLocaleString()} failed again
            </Button>
          ) : undefined
        }
      />
      {/* A poll that keeps failing: what's shown is what last loaded. */}
      <ErrorAlert error={error} />
      <ErrorAlert error={stop.error ?? failedIds.error} />
      {retry && (
        <BulkConfirmDialog
          orgSlug={orgSlug}
          action={b.action}
          selection={retry}
          // The values it updated, whatever its list was filtered to.
          startingValues={b.values}
          onClose={() => {
            setRetry(undefined);
          }}
          onStarted={(started) => {
            // Where its list is, as this one's.
            void navigate(bulkResultPage(orgSlug, started));
          }}
        />
      )}
      <div role="group" aria-label="Which rows" className="flex flex-wrap gap-1.5">
        <ToggleChip
          pressed={search.outcome === undefined}
          count={b.counts.total}
          label="All"
          onClick={() => {
            void replaceSearch({});
          }}
        />
        {outcomeFilters.map((o) => (
          <ToggleChip
            key={o}
            pressed={search.outcome === o}
            count={countOf(b, o)}
            label={outcomePills[o].label}
            onClick={() => {
              void replaceSearch({ outcome: o });
            }}
          />
        ))}
      </div>
      <Rows orgSlug={orgSlug} b={b} outcome={search.outcome} className="mt-4" />
    </main>
  );
}

/** How many rows have outcome, by the bulk action's own counts. */
function countOf(b: BulkAction, outcome: OutcomeFilter | undefined): number {
  return outcome === undefined ? b.counts.total : b.counts[outcome];
}

/**
 * Who started it, when, and from which list: "Started by Avery Operator,
 * 29 Nov 2026, 14:05 · from App registrations · Expired, unmanaged", or
 * "· from Requests · To decide · Claim requests · “payroll”", or "· from
 * Teams · Your Teams · “legacy”", or "· from the Payments Team’s members ·
 * “pat”", or "· from Rotation bindings that differ · Lifetime differs".
 */
function StartedBy({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const query: AppRegistrationFilters = b.selection.query ?? {};
  const at = b.startedAt ?? b.preparedAt;
  return (
    <>
      {b.startedAt ? "Started" : "Prepared"} by {b.preparedByName ?? "someone no longer here"},{" "}
      <Time at={at} />
      {!onMembers(b.action) && b.teamName !== undefined && ` · for the ${b.teamName} Team`}
      {" · from "}
      {onRequests(b.action) ? (
        <FromRequests orgSlug={orgSlug} b={b} />
      ) : onTeams(b.action) ? (
        <FromTeams orgSlug={orgSlug} b={b} />
      ) : onMembers(b.action) ? (
        <FromMembers orgSlug={orgSlug} b={b} />
      ) : onBindings(b.action) ? (
        <FromBindings orgSlug={orgSlug} b={b} />
      ) : (
        <>
          <Link
            to="/o/$orgSlug/app-registrations"
            params={{ orgSlug }}
            search={query}
            className={dataLinkStyles}
          >
            App registrations
          </Link>
          <FiltersSaid orgSlug={orgSlug} filters={query} />
        </>
      )}
      {b.selection.kind === "ids" &&
        b.selection.ids !== undefined &&
        ` · ${b.selection.ids.toLocaleString()} ticked`}
    </>
  );
}

/** The Requests view's tab and filters an action on requests came from, linked: " · To decide · Claim requests · Payments · “payroll”". */
function FromRequests({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const query = b.selection.requestQuery ?? {};
  const team = useQuery({
    ...teamQuery(orgSlug, query.teamId ?? ""),
    enabled: query.teamId !== undefined,
    retry: false,
  });
  // The tab is the action's own: To decide for an Approve or a Deny, Yours for a Cancel.
  const yours = b.action === "requests.cancel";
  const said = [
    yours ? "Yours" : "To decide",
    query.kind && requestKindPlural[query.kind],
    query.teamId !== undefined && (team.data?.name ?? "A Team"),
    query.q !== undefined && `“${query.q}”`,
  ].filter((s): s is string => typeof s === "string");
  return (
    <>
      <Link
        to="/o/$orgSlug/requests"
        params={{ orgSlug }}
        search={{
          ...(yours ? { tab: "yours" as const } : {}),
          ...(query.kind === undefined ? {} : { kind: query.kind }),
          ...(query.teamId === undefined ? {} : { teamId: query.teamId }),
          ...(query.q === undefined ? {} : { q: query.q }),
        }}
        className={dataLinkStyles}
      >
        Requests
      </Link>
      {said.map((s) => ` · ${s}`).join("")}
    </>
  );
}

/** The Teams list's toggle and search an action on Teams came from, linked: " · Your Teams · “legacy”". */
function FromTeams({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const query = b.selection.teamQuery ?? {};
  const said = [
    b.selection.kind === "query" && (query.mine === true ? "Your Teams" : "All Teams"),
    query.q !== undefined && `“${query.q}”`,
  ].filter((x): x is string => typeof x === "string");
  return (
    <>
      <Link
        to="/o/$orgSlug/teams"
        params={{ orgSlug }}
        search={{
          ...(query.mine === true ? { mine: true } : {}),
          ...(query.q === undefined ? {} : { q: query.q }),
        }}
        className={dataLinkStyles}
      >
        Teams
      </Link>
      {said.map((x) => ` · ${x}`).join("")}
    </>
  );
}

/**
 * The list of people or of Invitations a Remove, a Revoke or a Resend came
 * from, linked with its search: "the Payments Team’s members", "Members"
 * or "Invitations", then " · “pat”".
 */
function FromMembers({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const q = b.selection.memberQuery?.q ?? b.selection.invitationQuery?.q;
  const searched = q === undefined ? {} : { q };
  const said = q === undefined ? "" : ` · “${q}”`;
  if (b.action === "team_members.remove") {
    const team = b.teamName ?? "a deleted";
    return (
      <>
        {b.teamId === undefined ? (
          `the ${team} Team’s members`
        ) : (
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: b.teamId }}
            search={searched}
            className={dataLinkStyles}
          >
            the {team} Team’s members
          </Link>
        )}
        {said}
      </>
    );
  }
  const invitations = onInvitations(b.action);
  return (
    <>
      <Link
        to="/o/$orgSlug/members"
        params={{ orgSlug }}
        search={invitations ? { tab: "invitations", ...searched } : searched}
        className={dataLinkStyles}
      >
        {invitations ? "Invitations" : "Members"}
      </Link>
      {said}
    </>
  );
}

/** The list of Rotation bindings that differ an update came from, linked, with its filters: " · Lifetime differs · Payments · “etl”". */
function FromBindings({ orgSlug, b }: { orgSlug: string; b: BulkAction }) {
  const query = b.selection.bindingQuery ?? {};
  const team = useQuery({
    ...teamQuery(orgSlug, query.teamId ?? ""),
    enabled: query.teamId !== undefined,
    retry: false,
  });
  const said = [
    b.selection.kind === "query" && differsSaid(query.differs ?? "any"),
    query.teamId !== undefined && (team.data?.name ?? "A Team"),
    query.q !== undefined && `“${query.q}”`,
  ].filter((x): x is string => typeof x === "string");
  return (
    <>
      <Link
        to="/o/$orgSlug/defaults/rotation-bindings"
        params={{ orgSlug }}
        search={query}
        className={dataLinkStyles}
      >
        Rotation bindings that differ
      </Link>
      {said.map((x) => ` · ${x}`).join("")}
    </>
  );
}

/** The rows, a page at a time, in the list's order, with the lists' foot. */
function Rows({
  orgSlug,
  b,
  outcome,
  className,
}: {
  orgSlug: string;
  b: BulkAction;
  outcome: OutcomeFilter | undefined;
  className?: string;
}) {
  const total = countOf(b, outcome);
  const paged = usePagedList(
    "bulk-action-items",
    (rows) => bulkActionItemsQuery(orgSlug, b.id, outcome, rows),
    {
      items: (p) => p.items,
      total: () => total,
      id: (i) => i.objectId,
    },
  );
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  const narrow = width > 0 && width < 640;
  const items = paged.items ?? [];
  const noun = rowNoun(b.action);
  const first = noun.charAt(0).toUpperCase() + noun.slice(1);
  const head = narrow ? [first] : [first, "Outcome", "What happened"];
  return (
    <div ref={root} className={className}>
      <ErrorAlert error={paged.query.error} />
      <ListStatus
        count={b.counts.total}
        noun={noun}
        qualifiers={[
          b.counts.done > 0 && `${b.counts.done.toLocaleString()} done`,
          b.counts.skipped > 0 && `${b.counts.skipped.toLocaleString()} skipped`,
          b.counts.failed > 0 && `${b.counts.failed.toLocaleString()} failed`,
          b.counts.waiting + b.counts.running > 0 &&
            `${(b.counts.waiting + b.counts.running).toLocaleString()} still to do`,
          b.counts.notStarted > 0 && `${b.counts.notStarted.toLocaleString()} not started`,
        ]}
      />
      {paged.query.isPending && (
        <Table head={head} label="Each row of the bulk action">
          <SkeletonRows columns={head.length} />
        </Table>
      )}
      {paged.query.data && items.length === 0 && (
        <EmptyState icon={SearchX} title="No rows here">
          {emptyWords(outcome, b)}
        </EmptyState>
      )}
      {items.length > 0 && (
        <Table head={head} label="Each row of the bulk action">
          {items.map((i) => (
            <ItemRow
              key={i.position}
              orgSlug={orgSlug}
              item={i}
              narrow={narrow}
              team={onTeams(b.action)}
              // A Rotation binding deleted since has no page, nor its app registration here.
              linked={
                !onMembers(b.action) && (!onBindings(b.action) || i.appRegistrationId !== undefined)
              }
            />
          ))}
        </Table>
      )}
      <ListFoot foot={paged.foot} />
    </div>
  );
}

/**
 * One row: its name, a link to its page, its outcome, and what was done or
 * why not. A member or an Invitation is named, unlinked: one removed has no
 * page any more, and an Invitation has none of its own.
 */
function ItemRow({
  orgSlug,
  item,
  narrow,
  team,
  linked,
}: {
  orgSlug: string;
  item: BulkActionItem;
  narrow: boolean;
  /** Whether its row is a Team's, which links to the Team's page only while it may still be there. */
  team: boolean;
  /** Whether its name may link to its page: not a member's or an Invitation's. */
  linked: boolean;
}) {
  const pill = outcomePills[item.state];
  // An app registration's Entra tenant, in 12px under its name, as the
  // master list has it, one line, cut: it tells apart two of one name. Its
  // cell is max-w-0, as the master list's name cell is, so a long tenant is
  // cut rather than widening the table.
  const tenant = item.entraTenantName !== undefined && (
    <Name lines={1} anywhere className="mt-0.5 text-xs text-fg-3">
      {item.entraTenantName}
    </Name>
  );
  const outcome = (
    <Pill tone={pill.tone} dot={pill.dot}>
      {pill.label}
    </Pill>
  );
  const why = item.message && (
    <span className={cx("text-[12.5px]", item.state === "failed" ? "text-danger" : "text-fg-2")}>
      {item.message}
    </span>
  );
  // A request has no page of its own: its row names its app registration
  // and Team, or who asked to join which, as it was. Nor has a Team the
  // action deleted, or that was deleted first: its name is as it was; nor a
  // member removed, or an Invitation (linked).
  const gone = team && (item.state === "done" || item.reason === "already_deleted");
  const name =
    !linked || item.objectKind !== undefined || gone ? (
      <span className="font-medium [overflow-wrap:anywhere]">{item.name}</span>
    ) : team ? (
      <Link
        to="/o/$orgSlug/teams/$teamId"
        params={{ orgSlug, teamId: item.objectId }}
        className={cx("font-medium [overflow-wrap:anywhere]", dataLinkStyles)}
      >
        {item.name}
      </Link>
    ) : item.appRegistrationId !== undefined ? (
      <Link
        to="/o/$orgSlug/app-registrations/$appRegistrationId/bindings/$bindingId"
        params={{ orgSlug, appRegistrationId: item.appRegistrationId, bindingId: item.objectId }}
        className={cx("font-medium [overflow-wrap:anywhere]", dataLinkStyles)}
      >
        {item.name}
      </Link>
    ) : (
      <Link
        to="/o/$orgSlug/app-registrations/$appRegistrationId"
        params={{ orgSlug, appRegistrationId: item.objectId }}
        className={cx("font-medium [overflow-wrap:anywhere]", dataLinkStyles)}
      >
        {item.name}
      </Link>
    );
  if (narrow) {
    return (
      <tr>
        <Cell className="max-w-0">
          {name}
          {tenant}
          <span className="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-1">
            {outcome}
            {why}
          </span>
        </Cell>
      </tr>
    );
  }
  return (
    <tr>
      <Cell className="w-[30%] max-w-0 align-top">
        {name}
        {tenant}
      </Cell>
      <Cell className="align-top whitespace-nowrap">{outcome}</Cell>
      <Cell className="align-top">{why}</Cell>
    </tr>
  );
}
