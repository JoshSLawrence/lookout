import { hashKey, useQuery } from "@tanstack/react-query";
import { Link, useSearch } from "@tanstack/react-router";
import { Bell, ChevronDown, Inbox, SearchX, SlidersHorizontal, X } from "lucide-react";
import { Fragment, useId, useRef, useState, type ReactNode, type RefObject } from "react";

import type {
  AppRegistration,
  AppRegistrationFilters,
  BulkActionName,
  BulkSelection,
  EntraTenant,
  Management,
} from "../../api/client";
import {
  appRegistrationCountQuery,
  appRegistrationsQuery,
  entraTenantsQuery,
  orgQuery,
  teamQuery,
} from "../../api/queries";
import {
  BindingsAttention,
  BindingsHint,
  Credentials,
  ExpiryPill,
  PopoverButton,
  RowPills,
} from "../../components/AppRegistrationParts";
import { hasBindingsHint } from "../../bindings";
import { claim, cleanUpExpired, matchesWhat, request, selectionWords } from "../../bulkActions";
import { BulkConfirmDialog, BulkLines } from "../../components/BulkActions";
import { ClaimActions } from "../../components/Claims";
import { TeamSearch } from "../../components/TeamSearch";
import {
  Button,
  Callout,
  Cell,
  DefinitionList,
  EmptyState,
  ErrorAlert,
  Expander,
  Field,
  Highlight,
  Input,
  ListFoot,
  ListStatus,
  Name,
  PageHeader,
  Pill,
  SearchBox,
  Select,
  SelectCell,
  SelectionBar,
  SkeletonRows,
  Table,
  buttonStyles,
  cx,
  dataLinkStyles,
  linkStyles,
  moreStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Definition,
  type Column,
  type SelectionAction,
} from "../../components/ui";
import { controlFocus, controlMotion, toneStyles } from "../../components/ui/styles";
import { isConnection, managementLabel, managements, writeAccessLabel } from "../../labels";
import { cutToMaxLength, matches } from "../../search";
import { draftFromMasterList } from "../../subscriptions";
import { useEntryOpen } from "../../useEntryOpen";
import { useManageableTeams } from "../../useManageableTeams";
import { usePagedList } from "../../usePagedList";
import { useSelection } from "../../useSelection";
import { useSearchBox, type SearchBoxState } from "../../useSearchBox";
import { useReplaceSearch } from "../../useUrlSearch";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useWidth } from "../../useWidth";
import {
  bindingStates,
  isFiltered,
  validateMasterListSearch,
  type MasterListSearch,
} from "./masterListSearch";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The master list: every app registration in the Organization's Entra
 * tenants. Its search, filters and sort live in the URL, so a filtered list
 * can be shared; the API searches, filters, sorts and pages it. The search
 * is the one search (lists-at-scale.md §6.6), of names and application
 * (client) IDs.
 */
export function AppRegistrationsPage() {
  const orgSlug = useOrgSlug();
  const search = validateMasterListSearch(useSearch({ strict: false }));
  const replaceSearch = useReplaceSearch();
  const setSearch = (next: MasterListSearch) => {
    void replaceSearch(validateMasterListSearch(next));
  };
  const clearFilters = () => {
    setSearch({ sort: search.sort, order: search.order });
  };
  const box = useSearchBox({
    search: search.name,
    onSearch: (name) => {
      setSearch({ ...search, name });
    },
  });
  const searchInput = useRef<HTMLInputElement>(null);

  const tenants = useQuery(entraTenantsQuery(orgSlug));
  // The name of the Team filtered by, which may have been deleted since.
  const team = useQuery({
    ...teamQuery(orgSlug, search.teamId ?? ""),
    enabled: search.teamId !== undefined,
    retry: false,
  });
  // The search has its own box, with its own ✕, so it isn't a chip.
  const active = activeFilters(search, tenants.data ?? [], team.data?.name).filter(
    (f) => f.key !== "name",
  );

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="App registrations"
        description="Every app registration in this Organization’s Entra tenants, as Lookout last synced them. Expand one to see its client secrets and certificates, or open it for its Entra owners and Notes."
        actions={
          <Link
            to="/o/$orgSlug/notifications"
            params={{ orgSlug }}
            search={draftFromMasterList(search)}
            className={buttonStyles("secondary", "md")}
          >
            <Bell aria-hidden size={15} className="shrink-0" />
            Subscribe to this filter
          </Link>
        }
      />

      <Filters
        orgSlug={orgSlug}
        search={search}
        tenants={tenants.data ?? []}
        teamName={team.data?.name}
        onChange={setSearch}
        box={box}
        searchInput={searchInput}
      />

      <AppRegistrationList
        orgSlug={orgSlug}
        filters={search}
        filtered={isFiltered(search)}
        className="mt-4"
        onClearFilters={clearFilters}
        searchBox={{ box, input: searchInput }}
        besideCount={
          active.length > 0 && (
            <>
              <ul aria-label="Active filters" className="flex flex-wrap gap-1.5">
                {active.map((f) => (
                  <li
                    key={f.key}
                    className="inline-flex h-6 items-center gap-1 rounded-pill bg-accent-soft pr-1 pl-2.5 text-xs font-medium text-accent-soft-fg"
                  >
                    {f.label}
                    <button
                      type="button"
                      aria-label={`Remove filter: ${f.label}`}
                      onClick={() => {
                        setSearch({ ...search, ...f.clear });
                      }}
                      className={cx(
                        "grid size-[18px] cursor-pointer place-items-center rounded-full hover:bg-current/15",
                        controlMotion,
                      )}
                    >
                      <X aria-hidden size={12} />
                    </button>
                  </li>
                ))}
              </ul>
              <button
                type="button"
                onClick={clearFilters}
                className={cx("cursor-pointer text-[13px]", linkStyles)}
              >
                Clear filters
              </button>
            </>
          )
        }
      />
    </main>
  );
}

/**
 * The page a list is on, when it's one Team's or one Entra tenant's: its
 * rows then leave out what the page is, the Team or the Entra tenant.
 */
export type ListWithin = "team" | "entra-tenant";

/**
 * Which columns the list has room for. Name, with its Pills and its Entra
 * tenant on the line under it (direction.md, Detail page layout), and the
 * actions always show. The rest go, least important first, as the list
 * narrows, and the expanded row shows them instead; on a phone the Team
 * goes under the name, after the Entra tenant, the next expiry with the
 * Pills, and the actions one over the other.
 */
interface Layout {
  /** Whether the rows name their Entra tenant: not on the Entra tenant's own page. */
  tenant: boolean;
  /** Whether the rows name their Team anywhere: not on the Team's own page. */
  teamShown: boolean;
  /** Whether the Team has a column. */
  team: boolean;
  count: boolean;
  expiry: boolean;
  writeAccess: boolean;
}

function layoutFor(width: number, within: ListWithin | undefined): Layout {
  // Unmeasured, such as before the first layout, assume room for all.
  const w = width === 0 ? Number.POSITIVE_INFINITY : width;
  return {
    tenant: within !== "entra-tenant",
    teamShown: within !== "team",
    team: within !== "team" && w >= 940,
    count: w >= 940,
    expiry: w >= 640,
    writeAccess: w >= 640,
  };
}

function columnsFor(layout: Layout): Column[] {
  return [
    // On a phone the expander is under the row's box, in its column.
    ...(layout.expiry ? [{ label: "Expand", hidden: true, className: "w-6 pr-0 pl-0" }] : []),
    { label: "Name", className: "w-full" },
    ...(layout.team ? ["Team"] : []),
    // Two-word headings may wrap, to spare the width a one-line row needs.
    ...(layout.count
      ? [{ label: "Client secrets", kind: "num" as const, className: "whitespace-normal!" }]
      : []),
    ...(layout.expiry ? ["Next expiry"] : []),
    ...(layout.writeAccess ? [{ label: "Write access", className: "whitespace-normal!" }] : []),
    { label: "Actions", kind: "actions", className: stickyActionsHead },
  ];
}

/** The rows last drawn, kept while a new search is out, to narrow at once in the browser. */
interface Drawn {
  /** Which list they're of: its filters but for the search, and which rows. */
  of: string;
  /** Its filters but for the search. */
  besides: string;
  apps: AppRegistration[];
}

/** filters, but for the search and the order. */
function unsearched(filters: AppRegistrationFilters): AppRegistrationFilters {
  const rest = { ...filters };
  delete rest.name;
  delete rest.sort;
  delete rest.order;
  return rest;
}

/** filters, but for the search and the order, as a key. */
function besidesSearch(filters: AppRegistrationFilters): string {
  const rest = unsearched(filters);
  return JSON.stringify(rest, Object.keys(rest).sort());
}

/**
 * A page at a time of the master list, filtered: the master list itself,
 * a Team's view of the app registrations it claims, and an Entra tenant's.
 * Its rows can be selected, and acted on together (bulk-actions.md): the
 * selection bar takes the status line's place while any are, and the line
 * of a bulk action the person started is above it.
 *
 * With a searchBox, filters.name is its search (lists-at-scale.md §6.6):
 * each word is marked in the names; while a new search is out, the rows on
 * screen narrow at once by the same rules; and when nothing matches, the
 * closest are listed, under a Callout that says so.
 */
export function AppRegistrationList({
  orgSlug,
  filters,
  filtered,
  onClearFilters,
  searchBox,
  besideCount,
  empty,
  within,
  className,
}: {
  orgSlug: string;
  filters: AppRegistrationFilters;
  /** Whether to say the count is of those matching filters. */
  filtered: boolean;
  /** Offered when nothing matches the filters. */
  onClearFilters?: () => void;
  /** The search box whose search is filters.name, and its input, to give focus back to. */
  searchBox?: { box: SearchBoxState; input: RefObject<HTMLInputElement | null> };
  /** Beside the count, such as the active filters, whether or not it loads. */
  besideCount?: ReactNode;
  /** What to show when there are none at all, rather than "No app registrations yet". */
  empty?: ReactNode;
  /** The Team's or Entra tenant's page it's on, whose rows leave that out. */
  within?: ListWithin;
  className?: string;
}) {
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const paged = usePagedList(
    "app-registrations",
    (rows) => appRegistrationsQuery(orgSlug, filters, rows),
    {
      items: (p) => p.appRegistrations,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${added.toLocaleString()} more ${added === 1 ? "app registration" : "app registrations"} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
      noun: { one: "app registration", many: "app registrations" },
      id: (a) => a.id,
    },
  );
  const list = paged.query;
  const tenantsById = new Map((tenants.data ?? []).map((t) => [t.tenantId, t]));
  const total = paged.foot.total;
  const searched = filters.name;
  const closeMatches = list.data?.pages[0]?.closeMatches === true;
  // What's typed, as it's searched for.
  const typed = searchBox && trimmedSearch(cutToMaxLength(searchBox.box.text));
  // The rows on screen, kept as they change, for a new search to narrow.
  const besides = besidesSearch(filters);
  const shownKey = `${besides} ${searched ?? ""} ${String(paged.items?.length)} ${paged.items?.[0]?.id ?? ""} ${paged.items?.at(-1)?.id ?? ""}`;
  const [drawn, setDrawn] = useState<Drawn>();
  if (paged.items !== undefined && drawn?.of !== shownKey) {
    setDrawn({ of: shownKey, besides, apps: paged.items });
  }
  // A search is out: typed, and not yet in the URL, or in it and not yet answered.
  const searching =
    typed !== undefined && (typed !== searched || (paged.items === undefined && !list.isError));
  // Meanwhile, the rows on screen narrow at once, by the same rules (§5.1).
  const narrowed =
    searching && drawn?.besides === besides
      ? drawn.apps.filter((a) => matches([a.displayName, a.appId], typed))
      : undefined;
  const apps = narrowed ?? paged.items ?? [];
  const mark = narrowed ? typed : closeMatches ? undefined : searched;
  // The whole list a search is of, for "of 5,000" and "Searching 5,000…".
  const whole = useQuery({
    ...appRegistrationCountQuery(orgSlug, unsearched(filters)),
    enabled: searchBox !== undefined && (searched !== undefined || typed !== undefined),
  });
  const wholeCount = searched === undefined ? total : whole.data;
  // Filtered by more than the search.
  const filteredBesides = filtered && besides !== "{}";
  const quoted = searched !== undefined && `“${searched}”`;
  const closest = list.data?.pages[0]?.appRegistrations.length ?? 0;
  const root = useRef<HTMLDivElement>(null);
  const layout = layoutFor(useWidth(root), within);
  const columns = columnsFor(layout);

  // Selection (bulk-actions.md §4, §5): any change to the query, its page
  // size included, starts afresh.
  const selection = useSelection({
    key: hashKey(appRegistrationsQuery(orgSlug, filters, paged.foot.rows).queryKey),
    rows: (narrowed ?? paged.items)?.map((a) => a.id),
    total,
  });
  // Which Teams the person manages, for the count on the bar's buttons,
  // asked for once a row is ticked.
  const manageable = useManageableTeams(orgSlug, !selection.empty);
  const can = { manage: manageable.canManage, claim: manageable.first !== undefined };
  const [acting, setActing] = useState<BulkActionName>();
  const [sent, setSent] = useState<BulkSelection>();
  const words =
    selection.empty || total === undefined
      ? undefined
      : selectionWords({
          selection: selection.state,
          selected: selection.selected,
          total,
          shown: apps.length,
          allShownTicked: selection.head === "all",
          what: filtered ? matchesWhat(filters, {}) : "",
          plural: "app registrations",
        });
  // An action is there only if it applies to a selected row; with all
  // that match, the browser can't know, so it is, with no count (§3), but
  // for Claim and Request, which need a Team the person may claim or
  // request for.
  const actions = [claim, request, cleanUpExpired].flatMap((a): SelectionAction[] => {
    let label = a.label;
    if ((a === claim || a === request) && !can.claim) return [];
    if (selection.state.kind === "ids") {
      const ticked = apps.filter((app) => selection.isSelected(app.id));
      const applies = ticked.filter((app) => a.applies(app, can)).length;
      if (applies === 0) return [];
      if (applies < ticked.length) label = a.some(applies, ticked.length);
    }
    return [
      {
        label: `${label}…`,
        danger: a.danger,
        onClick: () => {
          setSent(
            selection.state.kind === "ids"
              ? { ids: [...selection.state.ids] }
              : { query: filters, except: [...selection.state.except] },
          );
          setActing(a.action);
        },
      },
    ];
  });
  const status = (covered: boolean) =>
    searching ? (
      <ListStatus
        count={wholeCount}
        noun="app registration"
        searching
        covered={covered}
        className=""
      >
        {besideCount}
      </ListStatus>
    ) : closeMatches ? (
      <ListStatus
        count={0}
        of={wholeCount}
        noun="app registration"
        qualifiers={[
          filteredBesides && "matching these filters",
          quoted,
          closest === 1 ? "showing the closest" : `showing the ${String(closest)} closest`,
        ]}
        covered={covered}
        className=""
      >
        {besideCount}
      </ListStatus>
    ) : (
      <ListStatus
        count={total}
        of={searched === undefined ? undefined : wholeCount}
        noun="app registration"
        qualifiers={[
          (searched === undefined ? filtered : filteredBesides) && "matching these filters",
          quoted,
        ]}
        loaded={paged.status}
        covered={covered}
        className=""
      >
        {besideCount}
      </ListStatus>
    );
  return (
    <div ref={root} className={className}>
      <ErrorAlert error={list.error} />
      <BulkLines orgSlug={orgSlug} />
      <SelectionBar
        status={status}
        words={words}
        label="Actions for the selected app registrations"
        actions={actions}
        onSelectAll={selection.selectAllMatching}
        onClear={selection.clear}
      />
      {acting && sent && (
        <BulkConfirmDialog
          orgSlug={orgSlug}
          action={acting}
          selection={sent}
          onClose={() => {
            setActing(undefined);
          }}
          onStarted={() => {
            selection.clear();
          }}
          afterStart={() => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]")}
        />
      )}
      {list.isPending && !narrowed && (
        <>
          <p className="sr-only">Loading app registrations…</p>
          <Table
            head={[{ label: "Select", hidden: true, className: "w-10" }, ...columns]}
            className="relative"
          >
            <SkeletonRows columns={columns.length + 1} />
          </Table>
        </>
      )}
      {list.data &&
        apps.length === 0 &&
        !narrowed &&
        (searched !== undefined && searchBox ? (
          <EmptyState
            icon={SearchX}
            title={`No app registration matches “${searched}”`}
            action={
              <div className="flex flex-wrap justify-center gap-2">
                <Button
                  variant="primary"
                  size="sm"
                  onClick={() => {
                    // Its button goes with the message: focus goes back to the box, as from the ✕.
                    searchBox.box.clear();
                    searchBox.input.current?.focus();
                  }}
                >
                  Clear search
                </Button>
                {filteredBesides && onClearFilters && (
                  <Button size="sm" onClick={onClearFilters}>
                    Clear filters
                  </Button>
                )}
              </div>
            }
          >
            {filteredBesides
              ? "The search looks at names and application (client) IDs, of the app registrations that match the filters."
              : "The search looks at names and application (client) IDs."}
          </EmptyState>
        ) : filtered ? (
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
            No app registration in this Organization’s Entra tenants matches them all.
          </EmptyState>
        ) : (
          (empty ?? <NoAppRegistrationsYet orgSlug={orgSlug} />)
        ))}
      {closeMatches && !narrowed && searched !== undefined && apps.length > 0 && (
        <Callout tone="info" className="mb-3">
          <p>Nothing matches “{searched}” exactly. These are close.</p>
        </Callout>
      )}
      {apps.length > 0 && (
        <Table
          head={columns}
          className="relative"
          selection={{
            head: selection.head,
            label: `Select all ${apps.length.toLocaleString()} shown`,
            onToggle: selection.toggleShown,
          }}
        >
          {apps.map((a) => (
            <Row
              key={a.id}
              orgSlug={orgSlug}
              app={a}
              tenant={tenantsById.get(a.entraTenantId)}
              layout={layout}
              mark={mark}
              selected={selection.isSelected(a.id)}
              onSelect={(on, shift) => {
                selection.toggle(a.id, on, shift);
              }}
            />
          ))}
        </Table>
      )}
      {!narrowed && <ListFoot foot={paged.foot} />}
    </div>
  );
}

/** The master list before any Entra tenant has synced. */
function NoAppRegistrationsYet({ orgSlug }: { orgSlug: string }) {
  const org = useQuery(orgQuery(orgSlug));
  const isAdmin = org.data?.role === "admin";
  return (
    <EmptyState
      icon={Inbox}
      title="No app registrations yet"
      action={
        isAdmin && (
          <Link
            to="/o/$orgSlug/entra-tenants"
            params={{ orgSlug }}
            className={buttonStyles("primary", "sm")}
          >
            Go to Entra tenants
          </Link>
        )
      }
    >
      {isAdmin
        ? "Register an Entra tenant, and Lookout lists its app registrations here once it syncs them."
        : "Lookout lists app registrations here once an Organization admin registers an Entra tenant and it syncs."}
    </EmptyState>
  );
}

/**
 * The filters set, each after " · ", as a bulk action's result page says
 * what it was started from: " · Contoso · Expired, unmanaged".
 */
export function FiltersSaid({
  orgSlug,
  filters,
}: {
  orgSlug: string;
  filters: AppRegistrationFilters;
}) {
  const tenants = useQuery({
    ...entraTenantsQuery(orgSlug),
    enabled: filters.entraTenantId !== undefined,
  });
  const team = useQuery({
    ...teamQuery(orgSlug, filters.teamId ?? ""),
    enabled: filters.teamId !== undefined,
    retry: false,
  });
  const said = activeFilters(filters, tenants.data ?? [], team.data?.name);
  return <>{said.map((f) => ` · ${f.label}`).join("")}</>;
}

/** A filter that's set, as a chip: what it says, and what removing it sets. */
interface ActiveFilter {
  key: string;
  label: string;
  clear: Partial<MasterListSearch>;
}

/** The filters set in search, in the toolbar's order. */
function activeFilters(
  search: MasterListSearch,
  tenants: EntraTenant[],
  teamName: string | undefined,
) {
  const out: ActiveFilter[] = [];
  const add = (key: string, label: string, clear: Partial<MasterListSearch>) => {
    out.push({ key, label, clear });
  };
  const yesNo = (v: boolean | undefined, yes: string, no: string) => (v ? yes : no);
  if (search.name !== undefined) {
    add("name", `“${search.name}”`, { name: undefined });
  }
  if (search.entraTenantId !== undefined) {
    const tenant = tenants.find((t) => t.tenantId === search.entraTenantId);
    add("entraTenantId", tenant?.displayName ?? "An Entra tenant", { entraTenantId: undefined });
  }
  if (search.teamId !== undefined) {
    add("teamId", teamName ?? "A Team", { teamId: undefined });
  } else if (search.claimed !== undefined) {
    add("claimed", yesNo(search.claimed, "Claimed by any Team", "Unclaimed"), {
      claimed: undefined,
    });
  }
  if (search.managed !== undefined) {
    // Partially managed and Exempt are managed, by a Team's claim.
    add("managed", yesNo(search.managed, describeManagements(claimedManagements), "Unmanaged"), {
      managed: undefined,
    });
  }
  if (search.management !== undefined) {
    add("management", describeManagements(search.management), { management: undefined });
  }
  if (search.expiringWithinDays !== undefined) {
    add("expiringWithinDays", `Expiring within ${plural(search.expiringWithinDays, "day")}`, {
      expiringWithinDays: undefined,
    });
  }
  if (search.hasUnmanagedClientSecrets !== undefined) {
    add(
      "hasUnmanagedClientSecrets",
      yesNo(
        search.hasUnmanagedClientSecrets,
        "Has unmanaged client secrets",
        "No unmanaged client secrets",
      ),
      { hasUnmanagedClientSecrets: undefined },
    );
  }
  if (search.hasExemptClientSecrets !== undefined) {
    add(
      "hasExemptClientSecrets",
      yesNo(search.hasExemptClientSecrets, "Has exempt client secrets", "No exempt client secrets"),
      { hasExemptClientSecrets: undefined },
    );
  }
  if (search.hasClientSecretsWithoutExpiryWarnings !== undefined) {
    add(
      "hasClientSecretsWithoutExpiryWarnings",
      yesNo(
        search.hasClientSecretsWithoutExpiryWarnings,
        "Has client secrets without expiry warnings",
        "No client secrets without expiry warnings",
      ),
      { hasClientSecretsWithoutExpiryWarnings: undefined },
    );
  }
  if (search.minClientSecrets !== undefined) {
    add("minClientSecrets", `At least ${plural(search.minClientSecrets, "client secret")}`, {
      minClientSecrets: undefined,
    });
  }
  if (search.maxClientSecrets !== undefined) {
    add("maxClientSecrets", `At most ${plural(search.maxClientSecrets, "client secret")}`, {
      maxClientSecrets: undefined,
    });
  }
  if (search.hasExpiredClientSecrets !== undefined) {
    add(
      "hasExpiredClientSecrets",
      yesNo(
        search.hasExpiredClientSecrets,
        "Has expired client secrets",
        "No expired client secrets",
      ),
      { hasExpiredClientSecrets: undefined },
    );
  }
  if (search.hasExpiredUnmanagedClientSecrets !== undefined) {
    add(
      "hasExpiredUnmanagedClientSecrets",
      yesNo(
        search.hasExpiredUnmanagedClientSecrets,
        "Has expired unmanaged client secrets",
        "No expired unmanaged client secrets",
      ),
      { hasExpiredUnmanagedClientSecrets: undefined },
    );
  }
  if (search.unmanagedExpiringWithinDays !== undefined) {
    add(
      "unmanagedExpiringWithinDays",
      `Unmanaged expiring within ${plural(search.unmanagedExpiringWithinDays, "day")}`,
      { unmanagedExpiringWithinDays: undefined },
    );
  }
  if (search.hasOrphanedClientSecrets !== undefined) {
    add(
      "hasOrphanedClientSecrets",
      yesNo(
        search.hasOrphanedClientSecrets,
        "Has orphaned client secrets",
        "No orphaned client secrets",
      ),
      { hasOrphanedClientSecrets: undefined },
    );
  }
  if (search.hasOrphanedAttentionClientSecrets !== undefined) {
    add(
      "hasOrphanedAttentionClientSecrets",
      yesNo(
        search.hasOrphanedAttentionClientSecrets,
        "Has orphaned client secrets needing attention",
        "No orphaned client secrets needing attention",
      ),
      { hasOrphanedAttentionClientSecrets: undefined },
    );
  }
  if (search.hasSupersededClientSecrets !== undefined) {
    add(
      "hasSupersededClientSecrets",
      yesNo(
        search.hasSupersededClientSecrets,
        "Has superseded client secrets still working",
        "No superseded client secrets still working",
      ),
      { hasSupersededClientSecrets: undefined },
    );
  }
  if (search.rotatingWithinDays !== undefined) {
    add("rotatingWithinDays", `Rotating within ${plural(search.rotatingWithinDays, "day")}`, {
      rotatingWithinDays: undefined,
    });
  }
  if (search.bindingState !== undefined) {
    add("bindingState", bindingStateLabels[search.bindingState], { bindingState: undefined });
  }
  if (search.writeAccess !== undefined) {
    add("writeAccess", yesNo(search.writeAccess, "Lookout can rotate", "Lookout can’t rotate"), {
      writeAccess: undefined,
    });
  }
  return out;
}

/** What each Rotation binding state filter keeps, as its chip says it. */
const bindingStateLabels: Record<NonNullable<MasterListSearch["bindingState"]>, string> = {
  attention: "Bindings needing attention",
  broken: "Broken bindings",
  failing: "Failing bindings",
  paused: "Paused bindings",
};

function plural(n: number, unit: string): string {
  return `${String(n)} ${unit}${n === 1 ? "" : "s"}`;
}

/** The statuses managed=true keeps: a Team claims each, or Lookout runs it. */
const claimedManagements: readonly Management[] = ["managed", "partially_managed", "exempt"];

/**
 * Statuses, as a filter names them: "Managed or Exempt", "Managed,
 * Partially managed or Exempt".
 */
function describeManagements(ms: readonly Management[]): string {
  const labels = ms.map((m) => managementLabel[m]);
  const last = labels.pop();
  return labels.length === 0 ? (last ?? "") : `${labels.join(", ")} or ${String(last)}`;
}

/**
 * What the Management filter shows: one status, or, from a link, "other",
 * for what it has no choice of, which other names. managed=false is
 * Unmanaged; managed=true is Managed, Partially managed or Exempt.
 */
function managementChoice(search: MasterListSearch): { value: string; other?: string } {
  const ms = search.management;
  if (ms === undefined) {
    if (search.managed === undefined) return { value: "any" };
    if (!search.managed) return { value: "unmanaged" };
    return { value: "other", other: describeManagements(claimedManagements) };
  }
  const [only] = ms;
  if (ms.length === 1 && only !== undefined && search.managed === undefined) return { value: only };
  return { value: "other", other: describeManagements(ms) };
}

type YesNo = "any" | "yes" | "no";

function toYesNo(v: boolean | undefined): YesNo {
  return v === undefined ? "any" : v ? "yes" : "no";
}

function fromYesNo(v: string): boolean | undefined {
  return v === "yes" ? true : v === "no" ? false : undefined;
}

/**
 * A compact select in the toolbar, pill-shaped. It's accent-filled while
 * it filters, so the set ones stand out.
 */
function ChipSelect({
  label,
  value,
  active,
  onChange,
  children,
}: {
  label: string;
  value: string;
  active: boolean;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <span className="relative inline-flex">
      <select
        aria-label={label}
        value={value}
        onChange={(e) => {
          onChange(e.target.value);
        }}
        className={cx(
          // Only as wide as the chosen option, where the browser can.
          "h-[30px] max-w-56 cursor-pointer appearance-none truncate rounded-pill border pr-7 pl-3 text-[13px] [field-sizing:content]",
          controlMotion,
          controlFocus,
          active
            ? "border-transparent bg-accent-soft font-medium text-accent-soft-fg"
            : "border-border-strong bg-surface text-fg hover:bg-surface-2",
        )}
      >
        {children}
      </select>
      <ChevronDown
        aria-hidden
        size={14}
        className={cx(
          "pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2",
          active ? "text-accent-soft-fg" : "text-fg-3",
        )}
      />
    </span>
  );
}

function YesNoFilter({
  label,
  value,
  yes,
  no,
  onChange,
}: {
  label: string;
  value: boolean | undefined;
  yes: string;
  no: string;
  onChange: (v: boolean | undefined) => void;
}) {
  return (
    <Field label={label}>
      <Select
        value={toYesNo(value)}
        onChange={(e) => {
          onChange(fromYesNo(e.target.value));
        }}
      >
        <option value="any">Any</option>
        <option value="yes">{yes}</option>
        <option value="no">{no}</option>
      </Select>
    </Field>
  );
}

/** A number filter that applies once it's a valid whole number, or cleared. */
function NumberFilter({
  label,
  value,
  min,
  max,
  placeholder,
  onChange,
}: {
  label: string;
  value: number | undefined;
  min: number;
  max: number;
  placeholder?: string;
  onChange: (v: number | undefined) => void;
}) {
  return (
    <Field label={label}>
      <Input
        type="number"
        inputMode="numeric"
        min={min}
        max={max}
        value={value ?? ""}
        placeholder={placeholder}
        onChange={(e) => {
          const raw = e.target.value;
          const n = Number(raw);
          if (raw === "") onChange(undefined);
          else if (Number.isInteger(n) && n >= min && n <= max) onChange(n);
        }}
      />
    </Field>
  );
}

/** The filters behind More filters. */
const moreFilterKeys = [
  "hasUnmanagedClientSecrets",
  "hasExemptClientSecrets",
  "hasClientSecretsWithoutExpiryWarnings",
  "minClientSecrets",
  "maxClientSecrets",
  "hasExpiredClientSecrets",
  "hasExpiredUnmanagedClientSecrets",
  "unmanagedExpiringWithinDays",
  "hasOrphanedClientSecrets",
  "hasOrphanedAttentionClientSecrets",
  "hasSupersededClientSecrets",
  "rotatingWithinDays",
  "bindingState",
  "writeAccess",
] as const;

/** The Expiring within choices; one from a link that isn't among them is added. */
const expiryChoices = [7, 30, 90];

/**
 * The toolbar: the search, the four filters people use most, More filters
 * for the rest, and the sort on the right. The Team filter offers claimed
 * or not; a search under More filters finds one Team, since an
 * Organization can have more Teams than a list can hold. With a search and
 * no sort chosen, the list is best match first, which the sort says.
 */
function Filters({
  orgSlug,
  search,
  tenants,
  teamName,
  onChange,
  box,
  searchInput,
}: {
  orgSlug: string;
  search: MasterListSearch;
  tenants: EntraTenant[];
  /** The name of the Team filtered by, once it's loaded. */
  teamName: string | undefined;
  onChange: (s: MasterListSearch) => void;
  /** The search box, whose search is search.name. */
  box: SearchBoxState;
  searchInput: RefObject<HTMLInputElement | null>;
}) {
  const moreId = useId();
  const set = (patch: Partial<MasterListSearch>) => {
    onChange({ ...search, ...patch });
  };
  // Open from the start when one of its filters is set, such as from a link.
  const [moreOpen, setMoreOpen] = useState(() =>
    moreFilterKeys.some((k) => search[k] !== undefined),
  );

  // With a search and no sort chosen, it's ranked (§5.3).
  const ranked =
    search.name !== undefined && search.sort === undefined && search.order === undefined;

  const team =
    search.teamId ??
    (search.claimed === false ? "unclaimed" : search.claimed === true ? "claimed" : "any");
  const expiring = search.expiringWithinDays;
  const management = managementChoice(search);

  return (
    <form
      role="search"
      aria-label="Filter app registrations"
      onSubmit={(e) => {
        e.preventDefault();
      }}
    >
      <div className="flex flex-wrap items-center gap-2">
        <SearchBox
          box={box}
          label="Search app registrations"
          placeholder="Search app registrations…"
          inputRef={searchInput}
          // The full width on a phone, with the filters under it; beside
          // them above, at most SearchBox's 320px.
          className="min-w-0 sm:flex-[1_1_200px]"
        />
        <ChipSelect
          label="Entra tenant"
          value={search.entraTenantId ?? ""}
          active={search.entraTenantId !== undefined}
          onChange={(v) => {
            set({ entraTenantId: v || undefined });
          }}
        >
          <option value="">Any Entra tenant</option>
          {tenants.map((t) => (
            <option key={t.tenantId} value={t.tenantId}>
              {t.displayName}
            </option>
          ))}
        </ChipSelect>
        <ChipSelect
          label="Team"
          value={team}
          active={team !== "any"}
          onChange={(v) => {
            set({
              teamId: v !== "any" && v !== "unclaimed" && v !== "claimed" ? v : undefined,
              claimed: v === "unclaimed" ? false : v === "claimed" ? true : undefined,
            });
          }}
        >
          <option value="any">Any Team</option>
          <option value="unclaimed">Unclaimed</option>
          <option value="claimed">Claimed by any Team</option>
          {search.teamId !== undefined && (
            <option value={search.teamId}>{teamName ?? "A Team"}</option>
          )}
        </ChipSelect>
        <ChipSelect
          label="Management"
          value={management.value}
          active={management.value !== "any"}
          onChange={(v) => {
            const m = managements.find((x) => x === v);
            set({ managed: undefined, management: m && [m] });
          }}
        >
          <option value="any">Any management</option>
          {managements.map((m) => (
            <option key={m} value={m}>
              {managementLabel[m]}
            </option>
          ))}
          {management.other !== undefined && <option value="other">{management.other}</option>}
        </ChipSelect>
        <ChipSelect
          label="Expiring within"
          value={expiring === undefined ? "" : String(expiring)}
          active={expiring !== undefined}
          onChange={(v) => {
            set({ expiringWithinDays: v ? Number(v) : undefined });
          }}
        >
          <option value="">Any expiry</option>
          {(expiring === undefined || expiryChoices.includes(expiring)
            ? expiryChoices
            : [...expiryChoices, expiring].sort((a, b) => a - b)
          ).map((days) => (
            <option key={days} value={days}>
              Expiring within {plural(days, "day")}
            </option>
          ))}
        </ChipSelect>
        <Button
          variant="ghost"
          size="sm"
          icon={SlidersHorizontal}
          aria-expanded={moreOpen}
          aria-controls={moreId}
          onClick={() => {
            setMoreOpen(!moreOpen);
          }}
        >
          More filters
        </Button>
        <label className="ml-auto flex items-center gap-1.5 text-xs font-medium text-fg-3">
          Sort
          <Select
            className="w-auto"
            selectClassName="h-[30px] max-w-60 text-[13px] [field-sizing:content]"
            value={ranked ? "best" : `${search.sort ?? "name"}:${search.order ?? "asc"}`}
            onChange={(e) => {
              if (e.target.value === "best") {
                set({ sort: undefined, order: undefined });
                return;
              }
              const [sort, order] = e.target.value.split(":");
              set({
                sort: sort as MasterListSearch["sort"],
                order: order as MasterListSearch["order"],
              });
            }}
          >
            {search.name !== undefined && <option value="best">Best match first</option>}
            <option value="name:asc">Name, A to Z</option>
            <option value="name:desc">Name, Z to A</option>
            <option value="nextExpiry:asc">Next expiry, soonest first</option>
            <option value="nextExpiry:desc">Next expiry, latest first</option>
            <option value="clientSecretCount:desc">Most client secrets first</option>
            <option value="clientSecretCount:asc">Fewest client secrets first</option>
          </Select>
        </label>
      </div>
      <div
        id={moreId}
        hidden={!moreOpen}
        className="mt-3 grid animate-fade-down grid-cols-[repeat(auto-fit,minmax(180px,1fr))] gap-x-3.5 gap-y-2.5 rounded-md border border-dashed border-border-strong bg-surface px-3.5 py-3"
      >
        <TeamSearch
          orgSlug={orgSlug}
          label="Claimed by"
          className="self-start"
          clearOnPick
          onChange={(t) => {
            set({ teamId: t.id, claimed: undefined });
          }}
        />
        <YesNoFilter
          label="Unmanaged client secrets"
          value={search.hasUnmanagedClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasUnmanagedClientSecrets) => {
            set({ hasUnmanagedClientSecrets });
          }}
        />
        <YesNoFilter
          label="Exempt client secrets"
          value={search.hasExemptClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasExemptClientSecrets) => {
            set({ hasExemptClientSecrets });
          }}
        />
        <YesNoFilter
          label="Client secrets without expiry warnings"
          value={search.hasClientSecretsWithoutExpiryWarnings}
          yes="Has some"
          no="Has none"
          onChange={(hasClientSecretsWithoutExpiryWarnings) => {
            set({ hasClientSecretsWithoutExpiryWarnings });
          }}
        />
        <NumberFilter
          label="Client secrets, at least"
          value={search.minClientSecrets}
          min={0}
          max={10000}
          placeholder="0"
          onChange={(minClientSecrets) => {
            set({ minClientSecrets });
          }}
        />
        <NumberFilter
          label="Client secrets, at most"
          value={search.maxClientSecrets}
          min={0}
          max={10000}
          placeholder="Any"
          onChange={(maxClientSecrets) => {
            set({ maxClientSecrets });
          }}
        />
        <YesNoFilter
          label="Expired client secrets"
          value={search.hasExpiredClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasExpiredClientSecrets) => {
            set({ hasExpiredClientSecrets });
          }}
        />
        <YesNoFilter
          label="Expired unmanaged client secrets"
          value={search.hasExpiredUnmanagedClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasExpiredUnmanagedClientSecrets) => {
            set({ hasExpiredUnmanagedClientSecrets });
          }}
        />
        <NumberFilter
          label="Unmanaged expiring within, days"
          value={search.unmanagedExpiringWithinDays}
          min={1}
          max={3650}
          placeholder="Any"
          onChange={(unmanagedExpiringWithinDays) => {
            set({ unmanagedExpiringWithinDays });
          }}
        />
        <YesNoFilter
          label="Orphaned client secrets"
          value={search.hasOrphanedClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasOrphanedClientSecrets) => {
            set({ hasOrphanedClientSecrets });
          }}
        />
        <YesNoFilter
          label="Orphaned client secrets needing attention"
          value={search.hasOrphanedAttentionClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasOrphanedAttentionClientSecrets) => {
            set({ hasOrphanedAttentionClientSecrets });
          }}
        />
        <YesNoFilter
          label="Superseded client secrets still working"
          value={search.hasSupersededClientSecrets}
          yes="Has some"
          no="Has none"
          onChange={(hasSupersededClientSecrets) => {
            set({ hasSupersededClientSecrets });
          }}
        />
        <NumberFilter
          label="Rotating within, days"
          value={search.rotatingWithinDays}
          min={1}
          max={3650}
          placeholder="Any"
          onChange={(rotatingWithinDays) => {
            set({ rotatingWithinDays });
          }}
        />
        <Field label="Rotation bindings">
          <Select
            value={search.bindingState ?? ""}
            onChange={(e) => {
              set({ bindingState: bindingStates.find((s) => s === e.target.value) });
            }}
          >
            <option value="">Any</option>
            <option value="attention">Needing attention</option>
            <option value="broken">Broken</option>
            <option value="failing">Failing</option>
            <option value="paused">Paused</option>
          </Select>
        </Field>
        <YesNoFilter
          label="Write access"
          value={search.writeAccess}
          yes="Lookout can rotate"
          no="Lookout can’t rotate"
          onChange={(writeAccess) => {
            set({ writeAccess });
          }}
        />
      </div>
    </form>
  );
}

/**
 * Whether Lookout can rotate its client secrets: a plain Yes when it can,
 * and a warning No pill when it can't. When there's more to say, such as
 * "No: Lookout isn’t an Entra owner", the short answer is a button that
 * shows it, and its accessible name says it, so the column stays narrow.
 */
function WriteAccess({ app, tenant }: { app: AppRegistration; tenant: EntraTenant | undefined }) {
  const label = writeAccessLabel(app, tenant);
  const short = app.writeAccess ? "Yes" : "No";
  if (label === short) {
    return app.writeAccess ? (
      <span className="text-fg-2">{label}</span>
    ) : (
      <Pill tone="warning">{label}</Pill>
    );
  }
  return (
    <PopoverButton
      label={label}
      popoverLabel={`Write access of ${app.displayName}`}
      className={
        app.writeAccess
          ? cx("text-fg-2 hover:text-fg", moreStyles)
          : cx(
              "inline-flex h-[22px] items-center rounded-pill px-2 text-[11.5px] font-medium",
              toneStyles.warning,
              moreStyles,
            )
      }
      content={<p>{label}</p>}
    >
      {short}
    </PopoverButton>
  );
}

/**
 * One app registration, with how many Rotation bindings it has under its
 * name, and its credentials when expanded.
 */
function Row({
  orgSlug,
  app,
  tenant,
  layout,
  mark,
  selected,
  onSelect,
}: {
  orgSlug: string;
  app: AppRegistration;
  tenant: EntraTenant | undefined;
  layout: Layout;
  /** What to mark in its name: the search, or nothing for close matches. */
  mark: string | undefined;
  selected: boolean;
  onSelect: (on: boolean, shift: boolean) => void;
}) {
  // Kept with the history entry, so Back opens it again.
  const [open, setOpen] = useEntryOpen(`app-registration ${app.id}`);
  const detailId = useId();
  const phone = !layout.expiry;
  const attention = <BindingsAttention app={app} />;
  const expander = (
    <Expander
      expanded={open}
      onToggle={() => {
        setOpen(!open);
      }}
      label={`the client secrets of ${app.displayName}`}
      controls={open ? detailId : undefined}
    />
  );
  // What the row has no column for, the expanded row shows. The Entra
  // tenant goes under the name instead, so the same name in two tenants
  // reads as two rows, and on a phone the Team goes after it.
  const moved: Definition[] = [
    ...(layout.team || phone || !layout.teamShown
      ? []
      : [{ term: "Team", detail: <TeamLink orgSlug={orgSlug} app={app} /> }]),
    ...(layout.count ? [] : [{ term: "Client secrets", detail: app.clientSecretCount }]),
    ...(layout.writeAccess
      ? []
      : [{ term: "Write access", detail: <WriteAccess app={app} tenant={tenant} /> }]),
  ];
  return (
    <Fragment>
      <tr className="whitespace-nowrap" data-selected={selected || undefined}>
        {/* The box column's 40px come from the name's (bulk-actions.md
            §11.2). Beside the box, the expander needs no padding of its
            own, and the name less; on a phone, where each row is a block of
            lines, the expander goes under the box, in its column, so the
            name keeps the room for its row's counts on the smallest phone.
            There the name needs no left padding, as the box's column
            already leaves 12px beside it, and keeps its right padding,
            clear of the actions beside it. */}
        <SelectCell
          checked={selected}
          label={`Select ${app.displayName}`}
          onChange={onSelect}
          top={phone}
        >
          {phone ? expander : undefined}
        </SelectCell>
        {!phone && <Cell className="w-6 pr-0 pl-0">{expander}</Cell>}
        {/* The name column takes the room the others leave. The name is
            two lines at most, then cut, with the whole of it in its tooltip
            and on its page (direction.md, Names); a name with no spaces
            breaks inside the column rather than widening it. On the line
            under it, its Pills, which never shorten, then in 12px its Entra
            tenant and its Rotation bindings. On a phone, "Entra tenant ·
            Team" is under the name, then its Rotation bindings, then the
            next expiry with the Pills, each on a line of its own. */}
        {/* data-cell names it for the e2e tests, wherever the box and the
            expander put it, whether or not the name is cut. */}
        <Cell
          data-cell="name"
          className={cx("max-w-0", phone ? "min-w-34 pr-2.5 pl-0" : "min-w-52 pr-1.5 pl-1.5")}
        >
          <Name anywhere>
            <Link
              to="/o/$orgSlug/app-registrations/$appRegistrationId"
              params={{ orgSlug, appRegistrationId: app.id }}
              className={cx("font-medium", dataLinkStyles)}
            >
              <Highlight text={app.displayName} query={mark ?? ""} />
            </Link>
          </Name>
          {phone ? (
            <>
              {/* "Entra tenant · Team": two Names, so a long tenant can't
                  hide the Team, a link focus would land on unseen. The
                  tenant is one line, cut, as its page's header has it
                  whole; the Team, or Unclaimed, follows it on its line, or
                  takes the next, two lines at most. */}
              {(layout.tenant || layout.teamShown) && (
                <div className="mt-0.5 flex flex-wrap items-baseline gap-x-1 text-xs text-fg-3">
                  {layout.tenant && (
                    <Name lines={1} anywhere>
                      <TenantName tenant={tenant} dot={layout.teamShown} />
                    </Name>
                  )}
                  {layout.teamShown && (
                    <Name anywhere>
                      <TeamLink orgSlug={orgSlug} app={app} />
                    </Name>
                  )}
                </div>
              )}
              {hasBindingsHint(app) && (
                <div className="mt-0.5">
                  <BindingsHint orgSlug={orgSlug} app={app} />
                </div>
              )}
              <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                <ExpiryPill endAt={app.nextExpiryAt} />
                <RowPills app={app} />
                {attention}
              </div>
            </>
          ) : (
            // Each part of the line is an item of its own, so they pack as
            // words would. The Entra tenant is one line, cut, as its page's
            // header has it whole, so a long one costs the row one line at
            // most; the "·" after it lets the Rotation bindings start the
            // next.
            <div className="mt-0.5 flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
              <RowPills app={app} />
              {attention}
              {layout.tenant && (
                <Name lines={1} anywhere className="text-xs text-fg-3">
                  <TenantName tenant={tenant} dot={hasBindingsHint(app)} />
                </Name>
              )}
              <BindingsHint orgSlug={orgSlug} app={app} items />
            </div>
          )}
        </Cell>
        {layout.team && (
          <Cell>
            {/* Two lines at most, in a column 170px wide, as the name's
                takes the rest. Unclaimed isn't a name, and is never cut. */}
            {app.teamId ? (
              <Name anywhere className="min-w-37.5">
                <TeamLink orgSlug={orgSlug} app={app} />
              </Name>
            ) : (
              <TeamLink orgSlug={orgSlug} app={app} />
            )}
          </Cell>
        )}
        {layout.count && <Cell num>{app.clientSecretCount}</Cell>}
        {layout.expiry && (
          <Cell>
            <ExpiryPill endAt={app.nextExpiryAt} />
          </Cell>
        )}
        {layout.writeAccess && (
          <Cell>
            <WriteAccess app={app} tenant={tenant} />
          </Cell>
        )}
        {/* On a phone the actions go one over the other, the note wraps,
            and the row's outer edges are narrower, so the name and what's
            under it fit beside them on the smallest phone: the actions stay
            put while a table scrolls, and would cover them. */}
        <Cell actions className={cx("pl-0.5", phone && "pr-1.5 align-top", stickyActions)}>
          {isConnection(app) ? (
            <span
              className={cx(
                "text-xs text-fg-3",
                phone && "inline-block max-w-16 whitespace-normal",
              )}
            >
              Can’t be claimed
            </span>
          ) : (
            <ClaimActions orgSlug={orgSlug} app={app} size="sm" stacked={phone} />
          )}
        </Cell>
      </tr>
      {open && (
        <tr id={detailId}>
          <td
            colSpan={columnsFor(layout).length + 1}
            className={cx("bg-surface-2 py-3 pr-4", phone ? "pl-12" : "pl-[88px]")}
          >
            {/* Zero wide to the table's layout, and as wide as the cell
                once laid out, so wide credentials scroll inside their own
                container rather than widen the table. */}
            <div className="w-0 min-w-full">
              {moved.length > 0 && <DefinitionList items={moved} className="mb-3" />}
              <Credentials app={app} />
            </div>
          </td>
        </tr>
      )}
    </Fragment>
  );
}

/**
 * The Entra tenant's name, in a Name, which gives it a title while it's cut.
 * With dot, a "·" after it, which the title leaves out: what follows it is
 * an item of its own. Cut, the "·" goes with what's cut.
 */
function TenantName({ tenant, dot = false }: { tenant: EntraTenant | undefined; dot?: boolean }) {
  return (
    <span
      data-after={dot ? "\u00a0·" : undefined}
      className={dot ? "after:content-[attr(data-after)]" : undefined}
    >
      {tenant?.displayName ?? "—"}
    </span>
  );
}

/**
 * The Team that claims the app registration, or Unclaimed. It's never cut
 * but in a Name, which gives it a title while it is.
 */
function TeamLink({
  orgSlug,
  app,
  className,
}: {
  orgSlug: string;
  app: AppRegistration;
  className?: string;
}) {
  return app.teamId ? (
    <Link
      to="/o/$orgSlug/teams/$teamId"
      params={{ orgSlug, teamId: app.teamId }}
      className={cx(className, dataLinkStyles)}
    >
      {app.teamName ?? "A Team"}
    </Link>
  ) : (
    <span className="whitespace-nowrap text-fg-3">Unclaimed</span>
  );
}
