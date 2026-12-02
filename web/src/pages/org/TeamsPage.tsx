import { hashKey, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Plus, SearchX, Users } from "lucide-react";
import { useId, useRef, useState, type Ref } from "react";

import type { BulkSelection, Team } from "../../api/client";
import { createTeam, teamCountQuery, teamListQuery } from "../../api/queries";
import { deleteTeams, selectionWords, teamsMatchWhat } from "../../bulkActions";
import { PopoverButton } from "../../components/AppRegistrationParts";
import { BulkConfirmDialog, BulkLines } from "../../components/BulkActions";
import { RequestToJoin } from "../../components/RequestToJoin";
import {
  Button,
  Callout,
  Cell,
  Dialog,
  DialogClose,
  EmptyState,
  ErrorAlert,
  Field,
  Highlight,
  Input,
  ListFoot,
  ListStatus,
  Name,
  PageHeader,
  Pill,
  SearchBox,
  SelectCell,
  SelectionBar,
  SkeletonRows,
  TabCount,
  Table,
  cx,
  dataLinkStyles,
  moreStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Column,
  type SelectionAction,
  type TableSelection,
} from "../../components/ui";
import { controlFocus, controlMotion } from "../../components/ui/styles";
import { counted, teamRoleLabel } from "../../labels";
import { closeMatchesAllowed, cutToMaxLength, matches } from "../../search";
import { usePagedList } from "../../usePagedList";
import { useReplaceSearch } from "../../useUrlSearch";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useSearchBox } from "../../useSearchBox";
import { useSelection, type Selection } from "../../useSelection";
import { useWidth } from "../../useWidth";
import { validateTeamsSearch, type TeamsSearch } from "./teamsSearch";
import { useOrgSlug } from "./useOrgSlug";

/**
 * Under 640px of the table's own width, the Team owners, members and your
 * role go under the name, on one line, so the table never scrolls sideways
 * (lists-at-scale.md §4.6, §6.3).
 */
const compactBelow = 640;

function columnsFor(compact: boolean): Column[] {
  return compact
    ? ["Team", { label: "Actions", kind: "actions", className: stickyActionsHead }]
    : [
        "Team",
        "Team owners",
        { label: "Members", kind: "num" },
        "Your role",
        { label: "Actions", kind: "actions", className: stickyActionsHead },
      ];
}

/** The rows last drawn, kept while a new search is out, to narrow at once in the browser. */
interface Drawn {
  /** Which list they're of: the toggle, the search and how many. */
  of: string;
  teams: Team[];
  mine: boolean;
}

/**
 * The Organization's Teams, a page at a time: the Account's own, or all of
 * them, searched by name (lists-at-scale.md §6.3). The search and the toggle
 * live in the URL, so a reload keeps them; the API searches, ranks and pages.
 * While it answers, the rows on screen narrow at once by the same rules.
 * Any member can create a Team.
 */
export function TeamsPage() {
  const orgSlug = useOrgSlug();
  const search = validateTeamsSearch(useSearch({ strict: false }));
  const replaceSearch = useReplaceSearch();
  const setSearch = (next: TeamsSearch) => {
    void replaceSearch(validateTeamsSearch(next as Record<string, unknown>));
  };

  // Without a choice in the URL, All Teams: the Overview lists the
  // Account's own, and an Organization admin manages Teams they aren't on.
  const mine = search.mine ?? false;
  const box = useSearchBox({
    search: search.q,
    onSearch: (q) => {
      setSearch({ ...search, q });
    },
  });
  // What's typed, as it's searched for.
  const typed = trimmedSearch(cutToMaxLength(box.text));
  const paged = usePagedList(
    "teams",
    (rows) => teamListQuery(orgSlug, { q: search.q, mine }, rows),
    {
      items: (p) => p.teams,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${counted(added, "more Team")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
      noun: { one: "Team", many: "Teams" },
      id: (t) => t.id,
    },
  );
  const list = paged.query;
  // The other side of the toggle, for its count.
  const other = useQuery(teamCountQuery(orgSlug, { q: search.q, mine: !mine }));
  // The whole list this side of the toggle, which a search is of.
  const whole = useQuery({
    ...teamCountQuery(orgSlug, { mine }),
    enabled: search.q !== undefined || typed !== undefined,
  });
  const total = paged.foot.total;
  const counts = { mine: mine ? total : other.data, all: mine ? other.data : total };
  const wholeCount = search.q === undefined ? total : whole.data;
  const closeMatches = list.data?.pages[0]?.closeMatches === true;

  // The rows on screen, kept as they change, for a new search to narrow.
  const shownKey = `${String(mine)} ${search.q ?? ""} ${String(paged.items?.length)} ${paged.items?.[0]?.id ?? ""} ${paged.items?.at(-1)?.id ?? ""}`;
  const [drawn, setDrawn] = useState<Drawn>();
  if (paged.items !== undefined && drawn?.of !== shownKey) {
    setDrawn({ of: shownKey, teams: paged.items, mine });
  }
  // A search is out: typed, and not yet in the URL, or in it and not yet answered.
  const searching =
    typed !== undefined && (typed !== search.q || (paged.items === undefined && !list.isError));
  // Meanwhile, the rows on screen narrow at once, by the same rules (§5.1).
  const narrowed =
    searching && drawn?.mine === mine
      ? drawn.teams.filter((t) => matches([t.name], typed))
      : undefined;
  const teams = narrowed ?? paged.items;
  const mark = narrowed ? typed : closeMatches ? undefined : search.q;

  const root = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const allTeams = useRef<HTMLButtonElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const columns = columnsFor(compact);
  const which = mine ? "Your Teams" : "All Teams";
  const quoted = search.q !== undefined && `“${search.q}”`;
  const closest = list.data?.pages[0]?.teams.length ?? 0;

  // Selection (bulk-actions.md §4, §5, slice 7): any change to the list's
  // query, its toggle, search or page size, starts afresh.
  const selection = useSelection({
    key: hashKey(teamListQuery(orgSlug, { q: search.q, mine }, paged.foot.rows).queryKey),
    rows: paged.items?.map((t) => t.id),
    total,
  });
  const [acting, setActing] = useState<BulkSelection>();
  const words =
    selection.empty || total === undefined
      ? undefined
      : selectionWords({
          selection: selection.state,
          selected: selection.selected,
          total,
          shown: paged.items?.length ?? 0,
          allShownTicked: selection.head === "all",
          what: teamsMatchWhat(search.q),
          plural: "Teams",
        });
  // Delete is there only if it applies to a selected row, as the Team's own
  // page offers Delete Team… only to those who manage it; with all that
  // match, the browser can't know, and the dialog counts (§3).
  const actions: SelectionAction[] = [deleteTeams].flatMap((a): SelectionAction[] => {
    let label = a.label;
    if (selection.state.kind === "ids") {
      const ticked = (paged.items ?? []).filter((t) => selection.isSelected(t.id));
      const applies = ticked.filter((t) => a.applies(t)).length;
      if (applies === 0) return [];
      if (applies < ticked.length) label = a.some(applies, ticked.length);
    }
    return [
      {
        label: `${label}…`,
        danger: a.danger,
        onClick: () => {
          setActing(
            selection.state.kind === "ids"
              ? { ids: [...selection.state.ids] }
              : {
                  teamQuery: { ...(search.q === undefined ? {} : { q: search.q }), mine },
                  except: [...selection.state.except],
                },
          );
        },
      },
    ];
  });
  const status = (covered: boolean) =>
    searching ? (
      <ListStatus count={wholeCount} noun="Team" searching covered={covered} className="" />
    ) : closeMatches ? (
      <ListStatus
        count={0}
        of={wholeCount}
        noun="Team"
        qualifiers={[
          which,
          quoted,
          closest === 1 ? "showing the closest" : `showing the ${String(closest)} closest`,
        ]}
        covered={covered}
        className=""
      />
    ) : (
      <ListStatus
        count={total}
        of={search.q === undefined ? undefined : wholeCount}
        noun="Team"
        qualifiers={[which, quoted]}
        loaded={paged.status}
        covered={covered}
        className=""
      />
    );
  const skeletonHead: Column[] = [{ label: "Select", hidden: true, className: "w-10" }, ...columns];

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Teams"
        description="A Team claims app registrations, gets their expiry emails and rotates their client secrets."
        actions={<CreateTeamDialog orgSlug={orgSlug} />}
      />
      <div className="flex flex-wrap items-center gap-2">
        <SearchBox
          box={box}
          label="Search Teams"
          placeholder="Search Teams…"
          searching={searching}
          inputRef={searchInput}
        />
        <div role="group" aria-label="Which Teams" className="flex gap-1.5">
          <ToggleChip
            pressed={mine}
            count={counts.mine}
            onClick={() => {
              setSearch({ ...search, mine: true });
            }}
            label="Your Teams"
          />
          <ToggleChip
            ref={allTeams}
            pressed={!mine}
            count={counts.all}
            onClick={() => {
              setSearch({ ...search, mine: false });
            }}
            label="All Teams"
          />
        </div>
      </div>
      <div ref={root} className="mt-4">
        <BulkLines orgSlug={orgSlug} of="teams" />
        <ErrorAlert error={list.error} />
        <SelectionBar
          status={status}
          words={words}
          label="Actions for the selected Teams"
          actions={actions}
          onSelectAll={selection.selectAllMatching}
          onClear={selection.clear}
        />
        {acting && (
          <BulkConfirmDialog
            orgSlug={orgSlug}
            action={deleteTeams.action}
            selection={acting}
            onClose={() => {
              setActing(undefined);
            }}
            onStarted={() => {
              selection.clear();
            }}
            afterStart={() =>
              root.current?.querySelector<HTMLElement>("thead input[type=checkbox]")
            }
          />
        )}
        {teams === undefined ? (
          !list.isError && (
            <>
              <p className="sr-only">Loading Teams…</p>
              <Table head={skeletonHead} label="Teams">
                <SkeletonRows columns={skeletonHead.length} />
              </Table>
            </>
          )
        ) : teams.length === 0 ? (
          !narrowed && (
            <NoTeams
              q={search.q}
              mine={mine}
              allMatch={counts.all}
              // On Your Teams, All Teams' count is the other side's.
              allCountFailed={mine && other.isError}
              onClearSearch={() => {
                // Its button goes with the message: focus goes back to the box, as from the ✕.
                box.clear();
                searchInput.current?.focus();
              }}
              onSearchAll={() => {
                // The same search, of every Team: focus goes to the toggle it set.
                setSearch({ ...search, mine: false });
                allTeams.current?.focus();
              }}
              onShowAll={() => {
                setSearch({ mine: false });
              }}
            />
          )
        ) : (
          <>
            {closeMatches && !narrowed && search.q !== undefined && (
              <Callout tone="info" className="mb-3">
                <p>Nothing matches “{search.q}” exactly. These are close.</p>
              </Callout>
            )}
            <TeamTable
              orgSlug={orgSlug}
              teams={teams}
              columns={columns}
              compact={compact}
              mark={mark}
              selection={selection}
            />
          </>
        )}
        {!narrowed && <ListFoot foot={paged.foot} />}
      </div>
    </main>
  );
}

/**
 * One side of the toggle: a filter chip, accent-filled while it's on, with
 * its count. Its name says the count after a comma, "All Teams, 3", as a
 * tab's does (TabCount).
 */
export function ToggleChip({
  ref,
  pressed,
  count,
  onClick,
  label,
}: {
  ref?: Ref<HTMLButtonElement>;
  pressed: boolean;
  count: number | undefined;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
      ref={ref}
      type="button"
      aria-pressed={pressed}
      aria-label={count === undefined ? undefined : `${label}, ${String(count)}`}
      onClick={onClick}
      className={cx(
        "inline-flex h-[30px] cursor-pointer items-center rounded-pill border px-3 text-[13px] whitespace-nowrap",
        controlMotion,
        controlFocus,
        pressed
          ? "border-transparent bg-accent-soft font-medium text-accent-soft-fg"
          : "border-border-strong bg-surface text-fg hover:bg-surface-2",
      )}
    >
      {label}
      {count !== undefined && <TabCount>{count}</TabCount>}
    </button>
  );
}

/** The list with no Team in it: nothing matches the search, none of your own, or none yet. */
function NoTeams({
  q,
  mine,
  allMatch,
  allCountFailed,
  onClearSearch,
  onSearchAll,
  onShowAll,
}: {
  q: string | undefined;
  mine: boolean;
  /** How many of All Teams match the search, once counted. */
  allMatch: number | undefined;
  /** Whether counting them failed. */
  allCountFailed: boolean;
  /** Clears the search, keeping the toggle as it is. */
  onClearSearch: () => void;
  /** Keeps the search, of All Teams. */
  onSearchAll: () => void;
  onShowAll: () => void;
}) {
  if (q !== undefined) {
    // On Your Teams, Search all Teams, where All Teams could show something:
    // a match, or close matches, which a count doesn't count; or where it
    // couldn't be counted. Never only to show another empty list.
    const closeAllowed = closeMatchesAllowed(q);
    const searchAll =
      mine && (closeAllowed || allCountFailed || (allMatch !== undefined && allMatch > 0));
    // Until that's known, no actions, so Clear search doesn't move when it comes.
    const settled = !mine || closeAllowed || allCountFailed || allMatch !== undefined;
    return (
      <EmptyState
        icon={SearchX}
        title={`No Team matches “${q}”`}
        action={
          settled ? (
            <div className="flex flex-wrap justify-center gap-2">
              <Button variant="primary" size="sm" onClick={onClearSearch}>
                Clear search
              </Button>
              {searchAll && (
                <Button size="sm" onClick={onSearchAll}>
                  Search all Teams
                </Button>
              )}
            </div>
          ) : undefined
        }
      >
        {mine ? "The search looks at the names of your Teams." : "The search looks at Team names."}
      </EmptyState>
    );
  }
  if (mine) {
    return (
      <EmptyState
        icon={Users}
        title="You aren’t on a Team"
        action={
          <Button variant="primary" size="sm" onClick={onShowAll}>
            Show all Teams
          </Button>
        }
      >
        Create a Team, or ask a Team owner to add you to theirs.
      </EmptyState>
    );
  }
  return (
    <EmptyState icon={Users} title="No Teams yet">
      Create a Team to claim app registrations. You become its first Team owner.
    </EmptyState>
  );
}

/** How many Team owners a row names before "+N" (lists-at-scale.md D8). */
const OWNERS_SHOWN = 2;

/**
 * A Team's owners on one line: the first two by name, then "+N", which shows
 * the rest in a popover named "12 more Team owners of Payments Platform".
 */
function Owners({ team }: { team: Team }) {
  const shown = team.owners.slice(0, OWNERS_SHOWN);
  const rest = team.owners.slice(OWNERS_SHOWN);
  const more = `${counted(rest.length, "more Team owner")} of ${team.name}`;
  return (
    <>
      {shown.map((o) => o.displayName).join(", ")}
      {rest.length > 0 && (
        <>
          {" "}
          <PopoverButton
            label={more}
            popoverLabel={more}
            className={cx("text-fg-2 hover:text-fg", moreStyles)}
            content={rest.map((o) => (
              <span key={o.id}>{o.displayName}</span>
            ))}
          >
            +{rest.length}
          </PopoverButton>
        </>
      )}
    </>
  );
}

/**
 * What a compact row says under the Team's name: its owner's name when it
 * has one, else how many; its members; your role when you have one.
 */
function CompactLine({ team }: { team: Team }) {
  const owners =
    team.owners.length === 1
      ? team.owners[0]?.displayName
      : team.owners.length > 1
        ? counted(team.owners.length, "Team owner")
        : undefined;
  return (
    <span className="block text-xs whitespace-normal text-fg-2">
      {[owners, counted(team.memberCount, "member")].filter(Boolean).join(" · ")}
      {team.myRole && (
        <>
          {" · "}
          <span className="font-medium">{teamRoleLabel[team.myRole]}</span>
        </>
      )}
    </span>
  );
}

function TeamTable({
  orgSlug,
  teams,
  columns,
  compact,
  mark,
  selection,
}: {
  orgSlug: string;
  teams: Team[];
  columns: Column[];
  compact: boolean;
  /** What to mark in each name: the search, or nothing for close matches. */
  mark: string | undefined;
  /** The list's selection: each row starts with its box (bulk-actions.md §5). */
  selection: Selection;
}) {
  return (
    <Table
      head={columns}
      label="Teams"
      selection={
        {
          head: selection.head,
          label: `Select all ${teams.length.toLocaleString()} shown`,
          onToggle: selection.toggleShown,
        } satisfies TableSelection
      }
    >
      {teams.map((team) => (
        <tr key={team.id} data-selected={selection.isSelected(team.id) || undefined}>
          <SelectCell
            checked={selection.isSelected(team.id)}
            label={`Select ${team.name}`}
            onChange={(on, shift) => {
              selection.toggle(team.id, on, shift);
            }}
            top={compact}
          />
          <Cell className={cx(compact && "w-full")}>
            {/* A name column that can run short of room (direction.md, Names). */}
            <Name className="min-w-48" anywhere>
              <Link
                to="/o/$orgSlug/teams/$teamId"
                params={{ orgSlug, teamId: team.id }}
                className={cx("font-medium", dataLinkStyles)}
              >
                <Highlight text={team.name} query={mark ?? ""} />
              </Link>
            </Name>
            {compact && <CompactLine team={team} />}
          </Cell>
          {!compact && (
            <>
              <Cell className="text-fg-2">
                <Owners team={team} />
              </Cell>
              <Cell num>{team.memberCount.toLocaleString()}</Cell>
              <Cell>
                {team.myRole ? (
                  <Pill tone={team.myRole === "owner" ? "accent" : "neutral"}>
                    {teamRoleLabel[team.myRole]}
                  </Pill>
                ) : (
                  <span className="text-fg-3">—</span>
                )}
              </Cell>
            </>
          )}
          <Cell actions className={stickyActions}>
            <RequestToJoin orgSlug={orgSlug} team={team} placement="row" />
          </Cell>
        </tr>
      ))}
    </Table>
  );
}

/** Create a Team: a header button that opens a dialog asking for its name. */
function CreateTeamDialog({ orgSlug }: { orgSlug: string }) {
  const formId = useId();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");

  const create = useMutation({
    mutationFn: () => createTeam(orgSlug, name),
    onSuccess: async (team) => {
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      setOpen(false);
      setName("");
      await navigate({ to: "/o/$orgSlug/teams/$teamId", params: { orgSlug, teamId: team.id } });
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) create.reset();
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={Plus}>
          Create a Team
        </Button>
      }
      title="Create a Team"
      description="You become its first Team owner, and can then add other members of this Organization."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={name.trim() === ""}
            loading={create.isPending}
            loadingLabel="Creating…"
          >
            Create Team
          </Button>
        </>
      }
    >
      <form
        id={formId}
        onSubmit={(e) => {
          e.preventDefault();
          create.mutate();
        }}
      >
        <Field label="Team name" help="Unique in this Organization, ignoring case.">
          <Input
            required
            maxLength={100}
            value={name}
            onChange={(e) => {
              setName(e.target.value);
            }}
            placeholder="Payments"
            autoComplete="off"
          />
        </Field>
        <ErrorAlert error={create.error} />
      </form>
    </Dialog>
  );
}
