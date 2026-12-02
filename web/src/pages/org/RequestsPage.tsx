import { hashKey, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { Check, CheckCheck, Inbox, SearchX, Send, X } from "lucide-react";
import { Fragment, useId, useRef, useState, type ReactNode, type RefObject } from "react";

import type { BulkActionName, BulkSelection, RequestList, RequestListItem } from "../../api/client";
import {
  cancelClaimRequest,
  cancelMembershipRequest,
  decideClaimRequest,
  decideMembershipRequest,
  removeListedRequest,
  requestCountsQuery,
  requestKey,
  requestListQuery,
  teamQuery,
  type RequestFilters,
} from "../../api/queries";
import {
  approveRequests,
  cancelRequests,
  denyRequests,
  requestsMatchWhat,
  selectionWords,
} from "../../bulkActions";
import { BulkConfirmDialog, BulkLines } from "../../components/BulkActions";
import { JUSTIFICATION_MAX_LENGTH } from "../../components/Claims";
import {
  ActionGroup,
  Button,
  Callout,
  Cell,
  ConfirmDialog,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Expander,
  Field,
  Highlight,
  ListFoot,
  ListStatus,
  Name,
  PageHeader,
  SearchBox,
  Section,
  Pill,
  SelectCell,
  SelectionBar,
  SkeletonRows,
  Table,
  Tabs,
  Textarea,
  Time,
  buttonStyles,
  cx,
  dataLinkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
  type PillTone,
  type SelectionAction,
  type TableSelection,
} from "../../components/ui";
import { controlMotion } from "../../components/ui/styles";
import { claimRequestStatusLabel, counted } from "../../labels";
import {
  requestItem,
  requestKindLabel,
  requestKindPlural,
  requestName,
  requestSearchFields,
  requestText,
  requesterName,
  validateRequestsSearch,
  type RequestItem,
  type RequestKind,
  type RequestsSearch,
  type RequestsTab,
} from "../../requests";
import { cutToMaxLength, matches } from "../../search";
import { useEntryOpen } from "../../useEntryOpen";
import { usePagedList, type PagedList } from "../../usePagedList";
import { useReplaceSearch } from "../../useUrlSearch";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useSearchBox, type SearchBoxState } from "../../useSearchBox";
import { useUrlTab } from "../../useUrlTab";
import { useSelection, type Selection } from "../../useSelection";
import { useWidth } from "../../useWidth";
import { useOrgSlug } from "./useOrgSlug";

const kindTones: Record<RequestKind, PillTone> = { claim: "info", membership: "neutral" };

const outcomeTones: Record<RequestItem["request"]["status"], PillTone> = {
  pending: "warning",
  approved: "success",
  denied: "danger",
  cancelled: "neutral",
};

const expanderColumn: Column = { label: "Details", hidden: true, className: "w-9" };
const actionsColumn: Column = {
  label: "Actions",
  kind: "actions",
  className: stickyActionsHead,
};

/**
 * A table of requests: those to decide, your own, your Teams' others
 * (beside your own, on Yours), or the decided ones. Each is its own list,
 * as the API pages it.
 */
type Variant = RequestsTab | "teams";

/** Narrower than this, a table keeps only the Request column and what it can't do without. */
const NARROW_WIDTH = 640;

/**
 * The Request column takes the spare width, as it holds the name
 * (direction.md, Names): every other column is as wide as its content, and
 * Requested by 170px, its name two lines at most.
 */
const requestColumn: Column = { label: "Request", className: "w-full" };

const wideColumns: Record<Variant, Column[]> = {
  decide: [expanderColumn, requestColumn, "Requested by", "Submitted", actionsColumn],
  yours: [expanderColumn, requestColumn, "Status", "Submitted", actionsColumn],
  teams: [expanderColumn, requestColumn, "Requested by", "Submitted"],
  decided: ["Request", "Outcome", "Decided", "Reason"],
};

// On a phone, everything about a request, and its actions, stack in its
// Request cell, so a sticky actions column never covers what it acts on.
const narrowColumns: Record<Variant, Column[]> = {
  decide: [expanderColumn, "Request"],
  yours: [expanderColumn, "Request"],
  teams: [expanderColumn, "Request"],
  decided: ["Request", "Reason"],
};

const tableLabels: Record<Variant, string> = {
  decide: "Requests to decide",
  yours: "Your requests",
  teams: "Your Teams’ pending requests",
  decided: "Decided requests",
};

/** Each list's count in GET requests/counts. */
const countOf = {
  decide: "toDecide",
  yours: "yours",
  teams: "teams",
  decided: "decided",
} as const satisfies Record<Variant, string>;

/**
 * After a Request changes, take it out of the lists at once, however many
 * pages they show, then reload what shows Requests, Teams and claims: the
 * lists that page are checked, not loaded again whole (lists-at-scale.md
 * §4.5). Without a request, as after a refusal, only the reload.
 */
function useReloadRequests(orgSlug: string) {
  const queryClient = useQueryClient();
  return async (changed?: RequestItem) => {
    if (changed) removeListedRequest(queryClient, orgSlug, `${changed.kind}:${changed.request.id}`);
    await Promise.all(
      ["requests", "teams", "app-registrations"].map((key) =>
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, key] }),
      ),
    );
  };
}

/** The filters and search as the API takes them, leaving out those not set. */
function filtersOf({ kind, teamId, q }: RequestsSearch): RequestFilters {
  return {
    ...(kind === undefined ? {} : { kind }),
    ...(teamId === undefined ? {} : { teamId }),
    ...(q === undefined ? {} : { q }),
  };
}

/**
 * The Requests view, for every Organization member: the pending Claim
 * requests and Membership requests they may decide, the ones they or
 * their Teams submitted, and the decided ones. The API lists both kinds
 * together, a tab at a time, a page at a time, and counts each tab; it
 * says which ones the Account may approve, deny or cancel. The tab, the
 * filters and the search live in the URL, so the Team page can link
 * straight to the requests to join one Team (lists-at-scale.md §6.4).
 */
export function RequestsPage() {
  const orgSlug = useOrgSlug();
  const search = validateRequestsSearch(useSearch({ strict: false }));
  // The open tab lives in the URL, and a tab opens an entry; the filters
  // and the search are the page's, and stay as each tab opens.
  const [tab, openTab] = useUrlTab(search.tab, "decide", {
    kind: search.kind,
    teamId: search.teamId,
    q: search.q,
  });
  const replaceSearch = useReplaceSearch();
  // A filter changes the entry it's on, and leaves the page where it is.
  const setFilters = (next: Pick<RequestsSearch, "kind" | "teamId">) => {
    void replaceSearch((prev) => ({ ...prev, kind: next.kind, teamId: next.teamId }), {
      keepScroll: true,
    });
  };
  const box = useSearchBox({
    search: search.q,
    onSearch: (q) => {
      void replaceSearch((prev) => ({ ...prev, q }), { keepScroll: true });
    },
  });
  const searchInput = useRef<HTMLInputElement>(null);
  // What's typed, as it's searched for.
  const typed = trimmedSearch(cutToMaxLength(box.text));
  const filters = filtersOf(search);
  const unsearched = filtersOf({ ...search, q: undefined });

  // Each tab's count, for the filters and the search; the header's, for
  // none; and, while there's a search, each tab's for the filters alone,
  // which a search is of. With nothing set, they're one request.
  const counts = useQuery(requestCountsQuery(orgSlug, filters));
  const all = useQuery(requestCountsQuery(orgSlug));
  const whole = useQuery({
    ...requestCountsQuery(orgSlug, unsearched),
    enabled: search.q !== undefined || typed !== undefined,
  });
  const toDecide = all.data?.toDecide ?? 0;
  // The Team a link filters by, named as it's called now.
  const team = useQuery({
    ...teamQuery(orgSlug, search.teamId ?? ""),
    enabled: search.teamId !== undefined,
  });
  const teamName = search.teamId === undefined ? undefined : (team.data?.name ?? "A Team");
  // One dialog for the page rather than one per row, so it outlasts the
  // row it decides, which leaves the table once decided.
  const [deciding, setDeciding] = useState<{ item: RequestItem; decision: Decision } | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const onDecide = (item: RequestItem, decision: Decision) => {
    setDeciding({ item, decision });
    setDialogOpen(true);
  };
  // A panel loads once it's first opened, then keeps its state.
  const [opened, setOpened] = useState<ReadonlySet<RequestsTab>>(() => new Set([tab]));
  if (!opened.has(tab)) setOpened(new Set([...opened, tab]));

  const panel = (t: RequestsTab) =>
    opened.has(t) && (
      <RequestsPanel
        orgSlug={orgSlug}
        tab={t}
        search={search}
        filters={filters}
        typed={typed}
        box={box}
        searchInput={searchInput}
        teamName={teamName}
        wholeCount={search.q === undefined ? undefined : whole.data?.[countOf[t]]}
        searchingCount={(search.q === undefined ? counts.data : whole.data)?.[countOf[t]]}
        onClearFilters={() => {
          setFilters({});
        }}
        onDecide={onDecide}
      />
    );
  const tabCount = (t: RequestsTab) =>
    counts.data === undefined ? {} : { count: counts.data[countOf[t]] };

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Requests"
        pills={
          toDecide > 0 && (
            <Pill tone="warning" dot>
              {toDecide.toLocaleString()} to decide
            </Pill>
          )
        }
        description="Claim requests for app registrations a Team isn’t an Entra owner of, and Membership requests from people who want to join a Team. You see what you can decide, what you submitted, and what’s been decided."
      />
      <SearchBox
        box={box}
        label="Search requests"
        placeholder="Search requests…"
        searching={typed !== undefined && typed !== search.q}
        inputRef={searchInput}
        className="mb-3"
      />
      <Filters
        search={search}
        teamName={teamName}
        onChange={(next) => {
          setFilters({ kind: next.kind, teamId: next.teamId });
        }}
      />
      <ErrorAlert error={counts.error} />
      <BulkLines orgSlug={orgSlug} of="requests" />
      <Tabs
        label="Requests"
        value={tab}
        onValueChange={(v) => {
          openTab(v as RequestsTab);
        }}
        tabs={[
          { value: "decide", label: "To decide", ...tabCount("decide"), content: panel("decide") },
          { value: "yours", label: "Yours", ...tabCount("yours"), content: panel("yours") },
          { value: "decided", label: "Decided", ...tabCount("decided"), content: panel("decided") },
        ]}
      />
      {deciding && (
        <DecideDialog
          // A fresh reason and error for each request and decision.
          key={`${deciding.item.request.id}:${deciding.decision}`}
          orgSlug={orgSlug}
          item={deciding.item}
          decision={deciding.decision}
          open={dialogOpen}
          onOpenChange={setDialogOpen}
        />
      )}
    </main>
  );
}

/** One of the view's lists, a page at a time, as the API lists it. */
function useRequestList(
  orgSlug: string,
  list: Variant,
  filters: RequestFilters,
): PagedList<RequestListItem, RequestList> {
  return usePagedList("requests", (rows) => requestListQuery(orgSlug, list, filters, rows), {
    items: (p) => p.requests,
    total: (p) => p.total,
    describe: (added, shown, total) =>
      `${counted(added, "more request")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
    noun: { one: "request", many: "requests" },
    id: requestKey,
    // Each tab, and Your Teams' section, keeps how many it showed apart.
    part: list,
  });
}

/** The rows last drawn, kept while a new search is out, to narrow at once in the browser. */
interface Drawn {
  /** Which list they're of: its cached pages, as the query has them, and the search. */
  pages: unknown;
  q: string | undefined;
  items: RequestListItem[];
}

/**
 * A list's rows, as they're to be drawn: while a search is out, typed and
 * not yet answered, the rows last drawn, narrowed at once by the same rules
 * as the server's (lists-at-scale.md §5.1); otherwise the list's own.
 */
function useShownRequests(
  paged: PagedList<RequestListItem, RequestList>,
  q: string | undefined,
  typed: string | undefined,
) {
  const pages = paged.query.data?.pages;
  const [drawn, setDrawn] = useState<Drawn>();
  if (
    paged.items !== undefined &&
    (drawn === undefined ||
      drawn.pages !== pages ||
      drawn.q !== q ||
      drawn.items.length !== paged.items.length)
  ) {
    setDrawn({ pages, q, items: paged.items });
  }
  const searching =
    typed !== undefined && (typed !== q || (paged.items === undefined && !paged.query.isError));
  const narrowed =
    searching && drawn
      ? drawn.items.filter((r) => matches(requestSearchFields(requestItem(r)), typed))
      : undefined;
  const closeMatches = paged.query.data?.pages[0]?.closeMatches === true;
  return {
    searching,
    narrowed: narrowed !== undefined,
    items: narrowed ?? paged.items,
    mark: narrowed ? typed : closeMatches ? undefined : q,
    closeMatches,
  };
}

/**
 * One tab: its status line, which counts the whole tab, the table, a page
 * at a time, and its foot. Yours has your Teams' other pending requests
 * beside your own, as a list of their own.
 */
function RequestsPanel({
  orgSlug,
  tab,
  search,
  filters,
  typed,
  box,
  searchInput,
  teamName,
  wholeCount,
  searchingCount,
  onClearFilters,
  onDecide,
}: {
  orgSlug: string;
  tab: RequestsTab;
  search: RequestsSearch;
  filters: RequestFilters;
  /** What's typed, as it's searched for. */
  typed: string | undefined;
  box: SearchBoxState;
  searchInput: RefObject<HTMLInputElement | null>;
  teamName: string | undefined;
  /** With a search, how many are on the tab without it, once known. */
  wholeCount: number | undefined;
  /** What the status line counts while a search is out. */
  searchingCount: number | undefined;
  onClearFilters: () => void;
  onDecide: (item: RequestItem, decision: Decision) => void;
}) {
  const q = search.q;
  const paged = useRequestList(orgSlug, tab, filters);
  const shown = useShownRequests(paged, q, typed);
  const list = paged.query;
  const total = paged.foot.total;
  const quoted = q !== undefined && `“${q}”`;
  const qualifiers = [search.kind !== undefined && requestKindPlural[search.kind], teamName];
  const closest = list.data?.pages[0]?.requests.length ?? 0;
  const filtered = search.kind !== undefined || search.teamId !== undefined;
  const items = shown.items;
  const root = useRef<HTMLDivElement>(null);

  // Selection (bulk-actions.md §4, §5, slice 6), on To decide and Yours:
  // any change to the tab's query, its page size included, starts afresh.
  const selectable = tab === "decide" || tab === "yours";
  const selection = useSelection({
    key: hashKey(requestListQuery(orgSlug, tab, filters, paged.foot.rows).queryKey),
    rows: selectable ? items?.map(requestKey) : [],
    total,
  });
  const [acting, setActing] = useState<{ action: BulkActionName; selection: BulkSelection }>();
  const words =
    !selectable || selection.empty || total === undefined
      ? undefined
      : selectionWords({
          selection: selection.state,
          selected: selection.selected,
          total,
          shown: items?.length ?? 0,
          allShownTicked: selection.head === "all",
          what: requestsMatchWhat(search),
          plural: "requests",
        });
  // An action is there only if it applies to a selected row; with all
  // that match, every row on the tab is one the person may decide, or
  // cancel, as the tab is those (§3).
  const actions = (tab === "decide" ? [approveRequests, denyRequests] : [cancelRequests]).flatMap(
    (a): SelectionAction[] => {
      let label = a.label;
      if (selection.state.kind === "ids") {
        const ticked = (items ?? []).filter((r) => selection.isSelected(requestKey(r)));
        const applies = ticked.filter((r) => a.applies(requestItem(r))).length;
        if (applies === 0) return [];
        if (applies < ticked.length) label = a.some(applies, ticked.length);
      }
      return [
        {
          label: `${label}…`,
          danger: a.danger,
          onClick: () => {
            // A request's key is its kind and ID; the API takes the ID.
            const id = (key: string) => key.slice(key.indexOf(":") + 1);
            setActing({
              action: a.action,
              selection:
                selection.state.kind === "ids"
                  ? { ids: [...selection.state.ids].map(id) }
                  : {
                      requestQuery: { tab, ...filters },
                      except: [...selection.state.except].map(id),
                    },
            });
          },
        },
      ];
    },
  );
  const status = (covered: boolean) =>
    shown.searching ? (
      <ListStatus count={searchingCount} noun="request" searching covered={covered} className="" />
    ) : shown.closeMatches ? (
      <ListStatus
        count={0}
        of={wholeCount}
        noun="request"
        qualifiers={[
          ...qualifiers,
          quoted,
          closest === 1 ? "showing the closest" : `showing the ${String(closest)} closest`,
        ]}
        covered={covered}
        className=""
      />
    ) : (
      <ListStatus
        count={total}
        of={q === undefined ? undefined : wholeCount}
        noun="request"
        qualifiers={[...qualifiers, quoted]}
        loaded={paged.status}
        covered={covered}
        className=""
      />
    );
  const head = selectable
    ? [{ label: "Select", hidden: true, className: "w-10" }, ...wideColumns[tab]]
    : wideColumns[tab];

  return (
    <div ref={root}>
      <ErrorAlert error={list.error} />
      {selectable ? (
        <SelectionBar
          status={status}
          words={words}
          label="Actions for the selected requests"
          actions={actions}
          onSelectAll={selection.selectAllMatching}
          onClear={selection.clear}
        />
      ) : (
        <div className="mb-2.5">{status(false)}</div>
      )}
      {acting && (
        <BulkConfirmDialog
          orgSlug={orgSlug}
          action={acting.action}
          selection={acting.selection}
          onClose={() => {
            setActing(undefined);
          }}
          onStarted={() => {
            selection.clear();
          }}
          afterStart={() => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]")}
        />
      )}
      {items === undefined ? (
        !list.isError && (
          <>
            <p className="sr-only">Loading requests…</p>
            <Table head={head}>
              <SkeletonRows columns={head.length} />
            </Table>
          </>
        )
      ) : items.length === 0 ? (
        !shown.narrowed &&
        (q !== undefined ? (
          <EmptyState
            icon={SearchX}
            title={`No request matches “${q}”`}
            action={
              <Button
                variant="primary"
                size="sm"
                onClick={() => {
                  // Its button goes with the message: focus goes back to the box, as from the ✕.
                  box.clear();
                  searchInput.current?.focus();
                }}
              >
                Clear search
              </Button>
            }
          >
            The search looks at who asked, the Team and the app registration.
          </EmptyState>
        ) : filtered ? (
          <EmptyState
            icon={SearchX}
            title="No requests match these filters"
            action={
              <Button variant="primary" size="sm" onClick={onClearFilters}>
                Clear filters
              </Button>
            }
          >
            Clear them to see every request on this tab.
          </EmptyState>
        ) : (
          <NothingYet orgSlug={orgSlug} tab={tab} />
        ))
      ) : (
        <>
          {shown.closeMatches && !shown.narrowed && q !== undefined && (
            <Callout tone="info" className="mb-3">
              <p>Nothing matches “{q}” exactly. These are close.</p>
            </Callout>
          )}
          <RequestsTable
            orgSlug={orgSlug}
            variant={tab}
            requests={items}
            mark={shown.mark}
            onDecide={onDecide}
            selection={selectable ? selection : undefined}
          />
        </>
      )}
      {!shown.narrowed && <ListFoot foot={paged.foot} />}
      {/* Beside your own, your Teams' other pending requests, which only
          their submitters can cancel. */}
      {tab === "yours" && (
        <TeamsRequests
          orgSlug={orgSlug}
          filters={filters}
          q={q}
          typed={typed}
          onDecide={onDecide}
        />
      )}
    </div>
  );
}

/**
 * Under Yours, your Teams' other pending requests, which you may see but
 * neither decide nor cancel: a list of their own, paged the same way, and
 * only there when it has any.
 */
function TeamsRequests({
  orgSlug,
  filters,
  q,
  typed,
  onDecide,
}: {
  orgSlug: string;
  filters: RequestFilters;
  q: string | undefined;
  typed: string | undefined;
  onDecide: (item: RequestItem, decision: Decision) => void;
}) {
  const paged = useRequestList(orgSlug, "teams", filters);
  const shown = useShownRequests(paged, q, typed);
  if (shown.items === undefined || shown.items.length === 0) return null;
  return (
    <Section
      title="Your Teams’ pending requests"
      description="Requests your Teams’ other members submitted, waiting for a decision. Only whoever submitted one can cancel it."
    >
      <ErrorAlert error={paged.query.error} />
      {shown.closeMatches && !shown.narrowed && q !== undefined && (
        <Callout tone="info" className="mb-3">
          <p>Nothing matches “{q}” exactly. These are close.</p>
        </Callout>
      )}
      <RequestsTable
        orgSlug={orgSlug}
        variant="teams"
        requests={shown.items}
        mark={shown.mark}
        onDecide={onDecide}
      />
      {!shown.narrowed && <ListFoot foot={paged.foot} />}
    </Section>
  );
}

/**
 * The kind filter, as a row of chips, All, Claim requests and Membership
 * requests, and the Team filter, when a link set one, as a chip that
 * removes it.
 */
function Filters({
  search,
  teamName,
  onChange,
}: {
  search: RequestsSearch;
  teamName: string | undefined;
  onChange: (search: RequestsSearch) => void;
}) {
  const options: { kind: RequestKind | undefined; label: string }[] = [
    { kind: undefined, label: "All" },
    { kind: "claim", label: requestKindPlural.claim },
    { kind: "membership", label: requestKindPlural.membership },
  ];
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-2">
      <div role="group" aria-label="Kind" className="flex flex-wrap gap-1.5">
        {options.map((o) => {
          const selected = search.kind === o.kind;
          return (
            <button
              key={o.label}
              type="button"
              aria-pressed={selected}
              onClick={() => {
                onChange({ ...search, kind: o.kind });
              }}
              className={cx(
                "inline-flex h-7 cursor-pointer items-center gap-1 rounded-pill border px-2.5 text-[12.5px] font-medium select-none",
                controlMotion,
                selected
                  ? "border-accent-soft bg-accent-soft text-accent-soft-fg"
                  : "border-border-strong bg-surface text-fg-2 hover:bg-surface-2 hover:text-fg",
              )}
            >
              {/* The tick says it's chosen, beside the colour. */}
              {selected && <Check aria-hidden size={13} className="-ml-0.5 shrink-0" />}
              {o.label}
            </button>
          );
        })}
      </div>
      {search.teamId !== undefined && teamName !== undefined && (
        <ul aria-label="Active filters" className="flex flex-wrap gap-1.5">
          <li className="inline-flex h-6 items-center gap-1 rounded-pill bg-accent-soft pr-1 pl-2.5 text-xs font-medium text-accent-soft-fg">
            Team: {teamName}
            <button
              type="button"
              aria-label={`Remove filter: Team: ${teamName}`}
              onClick={() => {
                onChange({ ...search, teamId: undefined });
              }}
              className={cx(
                "grid size-[18px] cursor-pointer place-items-center rounded-full hover:bg-current/15",
                controlMotion,
              )}
            >
              <X aria-hidden size={12} />
            </button>
          </li>
        </ul>
      )}
    </div>
  );
}

/** A tab with nothing on it, and no filter to blame. */
function NothingYet({ orgSlug, tab }: { orgSlug: string; tab: RequestsTab }) {
  if (tab === "decide") {
    return (
      <EmptyState icon={CheckCheck} title="Nothing to decide">
        When a request waits for your decision, it shows here.
      </EmptyState>
    );
  }
  if (tab === "yours") {
    return (
      <EmptyState
        icon={Send}
        title="You haven’t asked for anything"
        action={
          <Link
            to="/o/$orgSlug/teams"
            params={{ orgSlug }}
            className={buttonStyles("primary", "sm")}
          >
            Browse Teams
          </Link>
        }
      >
        What you submit, to join a Team or for your Team to claim an app registration, waits here
        for a decision.
      </EmptyState>
    );
  }
  return (
    <EmptyState icon={Inbox} title="Nothing decided yet">
      Approved, denied and cancelled requests show here.
    </EmptyState>
  );
}

type Decision = "approve" | "deny";

/**
 * One table of requests. Pending ones expand to show what the requester
 * wrote; those to decide have Approve and Deny, each opening a dialog for
 * an optional reason, and your own have Cancel. On a phone it keeps only
 * the Request column, with the rest of each request, and its actions,
 * under the request itself.
 */
function RequestsTable({
  orgSlug,
  variant,
  requests,
  mark,
  onDecide,
  selection,
}: {
  orgSlug: string;
  variant: Variant;
  requests: RequestListItem[];
  /** What to mark in each row, as what was searched for. */
  mark: string | undefined;
  /** Opens the dialog that approves or denies it. */
  onDecide: (item: RequestItem, decision: Decision) => void;
  /** The tab's selection, on To decide and Yours: each row then starts with its box (bulk-actions.md §5). */
  selection?: Selection;
}) {
  const toast = useToast();
  const reload = useReloadRequests(orgSlug);
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as in a hidden tab, assume room for every column.
  const narrow = width > 0 && width < NARROW_WIDTH;
  const head = (narrow ? narrowColumns : wideColumns)[variant];
  const cancel = useMutation({
    mutationFn: (item: RequestItem): Promise<unknown> =>
      item.kind === "claim"
        ? cancelClaimRequest(orgSlug, item.request.id)
        : cancelMembershipRequest(orgSlug, item.request.id),
    onSuccess: async (_, item) => {
      toast.show({ title: `Cancelled ${requestName(item)}.` });
      await reload(item);
    },
    onError: () => reload(),
  });
  const actions = (item: RequestItem): ReactNode => {
    if (variant === "decide") {
      return (
        <ActionGroup>
          <Button
            variant="primary"
            size="sm"
            icon={Check}
            aria-label={`Approve ${requestName(item)}`}
            onClick={() => {
              onDecide(item, "approve");
            }}
          >
            Approve
          </Button>
          <Button
            variant="danger"
            size="sm"
            icon={X}
            aria-label={`Deny ${requestName(item)}`}
            onClick={() => {
              onDecide(item, "deny");
            }}
          >
            Deny
          </Button>
        </ActionGroup>
      );
    }
    if (variant === "yours" && item.request.canCancel) {
      return (
        <ConfirmDialog
          size="sm"
          label="Cancel"
          triggerLabel={`Cancel ${requestName(item)}`}
          confirmLabel="Cancel request"
          dismissLabel="Keep request"
          title={`Cancel ${requestName(item)}?`}
          description={
            item.kind === "claim"
              ? "Organization admins won’t decide it any more. The Team can request the app registration again later."
              : "The Team’s owners won’t decide it any more. You can ask to join again later."
          }
          disabled={cancel.isPending}
          onConfirm={() => {
            cancel.mutate(item);
          }}
        />
      );
    }
    return null;
  };
  return (
    <div ref={root}>
      <ErrorAlert error={cancel.error} />
      <Table
        head={head}
        label={tableLabels[variant]}
        className={cx(cancel.error && "mt-3")}
        selection={
          selection &&
          ({
            head: selection.head,
            label: `Select all ${requests.length.toLocaleString()} shown`,
            onToggle: selection.toggleShown,
          } satisfies TableSelection)
        }
      >
        {requests.map((listed) => {
          const item = requestItem(listed);
          return variant === "decided" ? (
            <DecidedRow
              key={requestKey(listed)}
              orgSlug={orgSlug}
              item={item}
              narrow={narrow}
              mark={mark}
            />
          ) : (
            <PendingRow
              key={requestKey(listed)}
              orgSlug={orgSlug}
              item={item}
              variant={variant}
              narrow={narrow}
              mark={mark}
              columns={head.length + (selection ? 1 : 0)}
              actions={actions(item)}
              selected={selection?.isSelected(requestKey(listed))}
              onSelect={
                selection &&
                ((on, shift) => {
                  selection.toggle(requestKey(listed), on, shift);
                })
              }
            />
          );
        })}
      </Table>
    </div>
  );
}

/**
 * What a Request asks, which leads every row: the app registration or
 * person, a Name of two lines at most, and under it, on one line, its kind's
 * Pill and the Team, one line, cut, as the Team's page has it whole
 * (direction.md, Names). On a phone, what the row has no column for goes
 * under them.
 */
function RequestCell({
  orgSlug,
  item,
  mark,
  narrow = false,
  children,
}: {
  orgSlug: string;
  item: RequestItem;
  /** What to mark, as what was searched for. */
  mark: string | undefined;
  /** Whether the table is under 640px wide, as on a phone. */
  narrow?: boolean;
  children?: ReactNode;
}) {
  const team = item.request.team;
  const teamName = <Highlight text={team.name} query={mark ?? ""} />;
  const teamText =
    team.id === null ? (
      <span>{teamName}</span>
    ) : (
      <Link
        to="/o/$orgSlug/teams/$teamId"
        params={{ orgSlug, teamId: team.id }}
        className={dataLinkStyles}
      >
        {teamName}
      </Link>
    );
  return (
    // At least 176px, or 136px under 640px, where Decided's Reason needs
    // 128px of a 320px phone's, so the table can't squeeze it to a few
    // characters; and breaking anywhere, so a name with no spaces can't
    // widen it.
    <Cell className={narrow ? "min-w-34" : "min-w-44"}>
      <Name anywhere>
        {item.kind === "claim" ? (
          <Link
            to="/o/$orgSlug/app-registrations/$appRegistrationId"
            params={{ orgSlug, appRegistrationId: item.request.appRegistration.id }}
            className={cx("font-medium", dataLinkStyles)}
          >
            <Highlight text={item.request.appRegistration.displayName} query={mark ?? ""} />
          </Link>
        ) : (
          <span className="font-medium">
            <Highlight text={capitalize(requesterName(item))} query={mark ?? ""} />
          </span>
        )}
      </Name>
      {/* The Team follows the Pill on its line when it fits whole, and
          otherwise takes the next, cut. The line is as wide as the cell
          and adds nothing to the column's width: a Team's whole name, on
          one line, would otherwise widen it. */}
      <span className="mt-0.5 flex w-0 min-w-full flex-wrap items-center gap-x-2 gap-y-0.5">
        <Pill tone={kindTones[item.kind]}>{requestKindLabel[item.kind]}</Pill>
        <span className="flex min-w-0 items-baseline gap-1 text-xs text-fg-2">
          <span aria-hidden>→</span>
          <span className="sr-only">{item.kind === "claim" ? "for " : "to join "}</span>
          <Name lines={1} anywhere>
            {teamText}
          </Name>
        </span>
      </span>
      {children}
    </Cell>
  );
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/**
 * Who asked, "by Blake Owner", under a decided claim's Request cell: two
 * lines at most, as every name on Requests is, breaking anywhere so a name
 * with no spaces can't widen the table. A no-break space after "by", as
 * after who decided, so "by" isn't a line of its own.
 */
function RequestedBy({ item, mark }: { item: RequestItem; mark: string | undefined }) {
  return (
    <Name anywhere className="mt-1 text-xs text-fg-2">
      by{"\u00a0"}
      <Highlight text={requesterName(item)} query={mark ?? ""} />
    </Name>
  );
}

/** Who asked and when, as one line, for a phone's Request cell. */
function Submitted({ item, mark }: { item: RequestItem; mark: string | undefined }) {
  return (
    // A name with no spaces breaks rather than widening the table.
    <span className="mt-1 block text-xs text-fg-2 [overflow-wrap:anywhere]">
      <Highlight text={capitalize(requesterName(item))} query={mark ?? ""} /> ·{" "}
      <Time at={item.request.createdAt} />
    </span>
  );
}

/** A pending Request, which expands to show what the requester wrote. */
function PendingRow({
  orgSlug,
  item,
  variant,
  narrow,
  mark,
  columns,
  actions,
  selected = false,
  onSelect,
}: {
  orgSlug: string;
  item: RequestItem;
  variant: "decide" | "yours" | "teams";
  narrow: boolean;
  mark: string | undefined;
  /** How many columns the table has, for the expanded row to span. */
  columns: number;
  actions: ReactNode;
  /** Whether it's ticked, in a table with selection. */
  selected?: boolean;
  /** Ticks or unticks it, in a table with selection; shift, with Shift held, the rows between. */
  onSelect?: (on: boolean, shift: boolean) => void;
}) {
  // Kept with the history entry, so Back opens it again.
  const [open, setOpen] = useEntryOpen(`request ${item.request.id}`);
  const detailId = useId();
  const text = requestText(item);
  const pending = (
    <Pill tone="warning" dot>
      Request pending
    </Pill>
  );
  return (
    <Fragment>
      <tr data-selected={selected || undefined}>
        {onSelect && (
          <SelectCell
            checked={selected}
            label={`Select ${requestName(item)}`}
            onChange={onSelect}
            top={narrow}
          />
        )}
        <Cell className={cx("w-9 pr-0", narrow && "align-top")}>
          <Expander
            expanded={open}
            onToggle={() => {
              setOpen(!open);
            }}
            label={`the ${item.kind === "claim" ? "justification" : "message"} of ${requestName(item)}`}
            controls={open ? detailId : undefined}
          />
        </Cell>
        {narrow ? (
          <RequestCell orgSlug={orgSlug} item={item} mark={mark} narrow>
            {variant === "yours" && <span className="mt-1.5 block">{pending}</span>}
            <Submitted item={item} mark={mark} />
            {actions && <div className="mt-2">{actions}</div>}
          </RequestCell>
        ) : (
          <>
            <RequestCell orgSlug={orgSlug} item={item} mark={mark} />
            {variant === "yours" ? (
              <Cell>{pending}</Cell>
            ) : (
              <Cell>
                {/* 170px, two lines at most, as the Request column takes the rest. */}
                <Name anywhere className="min-w-37.5">
                  <Highlight text={capitalize(requesterName(item))} query={mark ?? ""} />
                </Name>
              </Cell>
            )}
            <Cell className="whitespace-nowrap text-fg-2 tabular-nums">
              <Time at={item.request.createdAt} />
            </Cell>
            {variant !== "teams" && (
              <Cell actions className={stickyActions}>
                {actions}
              </Cell>
            )}
          </>
        )}
      </tr>
      {open && (
        <tr id={detailId}>
          <td colSpan={columns} className="bg-surface-2 py-3 pr-4 pl-12">
            {/* Who asked, whole, as the row cuts it at two lines
                (direction.md, Names), then what they wrote. Not on Yours,
                where it's always you. */}
            <dl className="max-w-[70ch] [overflow-wrap:anywhere]">
              {variant !== "yours" && (
                <>
                  <dt className="mb-1 text-xs font-medium text-fg-3">Requested by</dt>
                  <dd className="mb-3">{capitalize(requesterName(item))}</dd>
                </>
              )}
              <dt className="text-xs font-medium text-fg-3">
                {item.kind === "claim" ? "Justification" : "Message"}
              </dt>
              <dd className="mt-1 whitespace-pre-wrap">
                {text ?? <span className="text-fg-2">They didn’t write a message.</span>}
              </dd>
            </dl>
          </td>
        </tr>
      )}
    </Fragment>
  );
}

/** An approved, denied or cancelled Request. */
function DecidedRow({
  orgSlug,
  item,
  narrow,
  mark,
}: {
  orgSlug: string;
  item: RequestItem;
  narrow: boolean;
  mark: string | undefined;
}) {
  const r = item.request;
  const outcome = (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <Pill tone={outcomeTones[r.status]} dot>
        {claimRequestStatusLabel[r.status]}
      </Pill>
      {r.automatic && <Pill tone="outline">Automatic</Pill>}
    </span>
  );
  // The time on one line; who decided under it, two lines at most and
  // breaking anywhere, so a long name can't widen the table.
  const decided = (
    <>
      {r.decidedAt && (
        <span className="block whitespace-nowrap">
          <Time at={r.decidedAt} />
        </span>
      )}
      {r.decidedBy && (
        // 170px at least where it's a column, as Requested by. A no-break
        // space after "by", so a name with no spaces starts on its line
        // and has both lines, rather than "by" a line of its own.
        <Name anywhere className={narrow ? undefined : "min-w-37.5 text-xs"}>
          by{"\u00a0"}
          {r.decidedBy.displayName}
        </Name>
      )}
    </>
  );
  // Who asked for a claim, as a pending row says it, so a search that
  // matched their name shows it. A Membership request's Request cell names
  // them already.
  const requester = item.kind === "claim" && <RequestedBy item={item} mark={mark} />;
  return (
    <tr>
      {narrow ? (
        <RequestCell orgSlug={orgSlug} item={item} mark={mark} narrow>
          {requester}
          <span className="mt-1.5 block">{outcome}</span>
          {/* Who decided is a Name that breaks anywhere. */}
          <span className="mt-1 block text-xs text-fg-2">{decided}</span>
        </RequestCell>
      ) : (
        <>
          <RequestCell orgSlug={orgSlug} item={item} mark={mark}>
            {requester}
          </RequestCell>
          <Cell>{outcome}</Cell>
          <Cell className="text-fg-2 tabular-nums">{decided}</Cell>
        </>
      )}
      <Cell className={cx("text-fg-2", narrow ? "min-w-32 align-top" : "min-w-48")}>
        {r.reason ?? "—"}
      </Cell>
    </tr>
  );
}

/** What approving or denying does, in one paragraph. */
function consequence(item: RequestItem, decision: Decision): string {
  const reason = "with your reason if you give one";
  if (item.kind === "claim") {
    const team = item.request.team.name;
    const app = item.request.appRegistration.displayName;
    return decision === "approve"
      ? `The ${team} Team claims ${app}, and every other Team’s pending request for it is denied. Each requesting Team’s owners are emailed the outcome, ${reason}.`
      : `The ${team} Team’s owners are emailed that it was denied, ${reason}.`;
  }
  const name = capitalize(requesterName(item));
  return decision === "approve"
    ? `${name} becomes a Team member of the ${item.request.team.name} Team: they can edit the Team’s Notes and receive its notification emails. They’re emailed, ${reason}.`
    : `${name} is emailed that it was denied, ${reason}.`;
}

/** The toast once a Request is decided. */
function decidedTitle(item: RequestItem, decision: Decision): string {
  if (decision === "deny") return `Denied ${requestName(item)}.`;
  return item.kind === "claim"
    ? `Approved: the ${item.request.team.name} Team claims ${item.request.appRegistration.displayName}.`
    : `Approved: ${capitalize(requesterName(item))} joined the ${item.request.team.name} Team.`;
}

/**
 * Approves or denies a Request: it quotes what the requester wrote, and
 * takes an optional reason, which the requester, or the requesting Team's
 * owners, are emailed.
 */
function DecideDialog({
  orgSlug,
  item,
  decision,
  open,
  onOpenChange,
}: {
  orgSlug: string;
  item: RequestItem;
  decision: Decision;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const formId = useId();
  const toast = useToast();
  const reload = useReloadRequests(orgSlug);
  const [reason, setReason] = useState("");
  const decidedFocus = useRef<HTMLElement | null>(null);
  const decide = useMutation({
    mutationFn: (): Promise<unknown> =>
      item.kind === "claim"
        ? decideClaimRequest(orgSlug, item.request.id, decision, reason)
        : decideMembershipRequest(orgSlug, item.request.id, decision, reason),
    onSuccess: async () => {
      toast.show({ title: decidedTitle(item, decision) });
      // The row and its buttons leave the table, so focus goes to the
      // open tab's panel rather than nowhere.
      decidedFocus.current = document.querySelector<HTMLElement>("[role=tabpanel]:not([hidden])");
      setReason("");
      onOpenChange(false);
      await reload(item);
    },
    // It may have been decided or cancelled meanwhile, or the Account may
    // no longer decide it: the lists show what's true now.
    onError: () => reload(),
  });
  const text = requestText(item);
  const approve = decision === "approve";
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) {
          decide.reset();
          setReason("");
        }
        onOpenChange(o);
      }}
      onCloseAutoFocus={(event) => {
        const target = decidedFocus.current;
        decidedFocus.current = null;
        if (target?.isConnected) {
          event.preventDefault();
          target.focus({ preventScroll: true });
        }
      }}
      title={`${approve ? "Approve" : "Deny"} ${requestName(item)}?`}
      description={consequence(item, decision)}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant={approve ? "primary" : "danger-solid"}
            loading={decide.isPending}
            loadingLabel={approve ? "Approving…" : "Denying…"}
          >
            {approve ? "Approve" : "Deny"}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          decide.mutate();
        }}
      >
        <figure>
          <figcaption className="text-xs font-medium text-fg-2">
            {item.kind === "claim" ? "Justification" : "Message"} from {requesterName(item)}
          </figcaption>
          {text ? (
            <blockquote className="mt-1 max-h-48 overflow-y-auto border-l-2 border-border-strong pl-3 whitespace-pre-wrap text-fg-2 [overflow-wrap:anywhere]">
              {text}
            </blockquote>
          ) : (
            <p className="mt-1 text-fg-2">They didn’t write a message.</p>
          )}
        </figure>
        <Field label="Reason (optional)">
          <Textarea
            rows={3}
            maxLength={JUSTIFICATION_MAX_LENGTH}
            value={reason}
            onChange={(e) => {
              setReason(e.target.value);
            }}
          />
        </Field>
        <ErrorAlert error={decide.error} />
      </form>
    </Dialog>
  );
}
