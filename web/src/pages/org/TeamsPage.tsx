import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Plus, Search, SearchX, Users } from "lucide-react";
import { useEffect, useId, useState } from "react";

import type { Team } from "../../api/client";
import { createTeam, teamCountQuery, teamListQuery } from "../../api/queries";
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
  Input,
  PageHeader,
  Pill,
  SkeletonRows,
  TabCount,
  Table,
  cx,
  dataLinkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  type Column,
} from "../../components/ui";
import { controlFocus, controlMotion } from "../../components/ui/styles";
import { teamRoleLabel } from "../../labels";
import { MAX_TEAM_QUERY_LENGTH, validateTeamsSearch, type TeamsSearch } from "./teamsSearch";
import { useOrgSlug } from "./useOrgSlug";

const head: Column[] = [
  "Team",
  "Team owners",
  { label: "Members", kind: "num" },
  "Your role",
  { label: "Actions", kind: "actions", hidden: true, className: stickyActionsHead },
];

/** How long the search waits for typing to pause. */
const SEARCH_DEBOUNCE_MS = 300;

/**
 * The Organization's Teams, searched by name: the Account's own, or all of
 * them. The search and the toggle live in the URL, so a reload keeps them;
 * the API filters and bounds the list. Any member can create a Team.
 */
export function TeamsPage() {
  const orgSlug = useOrgSlug();
  const search = validateTeamsSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const setSearch = (next: TeamsSearch) => {
    void navigate({
      to: "/o/$orgSlug/teams",
      params: { orgSlug },
      search: validateTeamsSearch(next as Record<string, unknown>),
      replace: true,
    });
  };

  // Without a choice in the URL: Your Teams when the Account is on one,
  // otherwise All Teams.
  const onAnyTeam = useQuery({
    ...teamCountQuery(orgSlug, { mine: true }),
    enabled: search.mine === undefined,
  });
  const mine =
    search.mine ??
    (onAnyTeam.isError ? false : onAnyTeam.data === undefined ? undefined : onAnyTeam.data > 0);
  const list = useQuery({
    ...teamListQuery(orgSlug, { q: search.q, mine }),
    enabled: mine !== undefined,
  });
  // The other side of the toggle, for its count.
  const other = useQuery({
    ...teamCountQuery(orgSlug, { q: search.q, mine: !mine }),
    enabled: mine !== undefined,
  });
  const total = list.data?.total;
  const counts = { mine: mine ? total : other.data, all: mine ? other.data : total };
  const showAll = () => {
    setSearch({ mine: false });
  };

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Teams"
        description="A Team claims app registrations, gets their expiry emails and rotates their client secrets."
        actions={<CreateTeamDialog orgSlug={orgSlug} />}
      />
      <Filters search={search} mine={mine} counts={counts} onChange={setSearch} />
      <ErrorAlert error={list.error} />
      <div className="mt-4 mb-2.5 flex min-h-6 items-center text-[13px] text-fg-2">
        {total !== undefined && (
          <p role="status">
            <b className="font-semibold text-fg">{total}</b>
            {total === 1 ? " Team" : " Teams"}
            {mine ? " · Your Teams" : " · All Teams"}
            {search.q !== undefined && ` · “${search.q}”`}
          </p>
        )}
      </div>
      {list.data === undefined ? (
        !list.isError && (
          <>
            <p className="sr-only">Loading Teams…</p>
            <Table head={head} label="Teams">
              <SkeletonRows columns={head.length} />
            </Table>
          </>
        )
      ) : list.data.teams.length === 0 ? (
        <NoTeams
          q={search.q}
          mine={mine === true}
          onClearSearch={() => {
            setSearch({ ...search, q: undefined });
          }}
          onShowAll={showAll}
        />
      ) : (
        <>
          <TeamTable orgSlug={orgSlug} teams={list.data.teams} />
          {list.data.total > list.data.teams.length && (
            <Callout tone="info" className="mt-3">
              <p>
                Showing {list.data.teams.length} of {list.data.total} Teams. Search by name to
                narrow the list.
              </p>
            </Callout>
          )}
        </>
      )}
    </main>
  );
}

/**
 * Above the list: the name search, which waits for typing to pause before
 * it changes the URL, and the Your Teams / All Teams toggle, each side with
 * how many Teams it has.
 */
function Filters({
  search,
  mine,
  counts,
  onChange,
}: {
  search: TeamsSearch;
  /** Which side of the toggle is on, or undefined until the page knows the default. */
  mine: boolean | undefined;
  counts: { mine: number | undefined; all: number | undefined };
  onChange: (s: TeamsSearch) => void;
}) {
  const [q, setQ] = useState(search.q ?? "");
  const [lastQ, setLastQ] = useState(search.q);
  if (search.q !== lastQ) {
    // The URL changed under the box, such as on Back: follow it.
    setLastQ(search.q);
    setQ(search.q ?? "");
  }
  useEffect(() => {
    if (q.trim() === (search.q ?? "")) return;
    const timer = setTimeout(() => {
      onChange({ ...search, q: q.trim() || undefined });
    }, SEARCH_DEBOUNCE_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [q, search, onChange]);

  return (
    <form
      role="search"
      aria-label="Filter Teams"
      className="flex flex-wrap items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault();
      }}
    >
      <div className="relative min-w-0 flex-[1_1_200px] sm:max-w-[280px]">
        <Search
          aria-hidden
          size={15}
          className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-fg-3"
        />
        <Input
          type="search"
          aria-label="Team name contains"
          placeholder="Team name contains…"
          value={q}
          maxLength={MAX_TEAM_QUERY_LENGTH}
          onChange={(e) => {
            setQ(e.target.value);
          }}
          className="pl-8"
        />
      </div>
      <div role="group" aria-label="Which Teams" className="flex gap-1.5">
        <ToggleChip
          pressed={mine === true}
          count={counts.mine}
          onClick={() => {
            onChange({ ...search, mine: true });
          }}
          label="Your Teams"
        />
        <ToggleChip
          pressed={mine === false}
          count={counts.all}
          onClick={() => {
            onChange({ ...search, mine: false });
          }}
          label="All Teams"
        />
      </div>
    </form>
  );
}

/**
 * One side of the toggle: a filter chip, accent-filled while it's on, with
 * its count. Its name says the count after a comma, "All Teams, 3", as a
 * tab's does (TabCount).
 */
function ToggleChip({
  pressed,
  count,
  onClick,
  label,
}: {
  pressed: boolean;
  count: number | undefined;
  onClick: () => void;
  label: string;
}) {
  return (
    <button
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
  onClearSearch,
  onShowAll,
}: {
  q: string | undefined;
  mine: boolean;
  /** Clears the search, keeping the toggle as it is. */
  onClearSearch: () => void;
  onShowAll: () => void;
}) {
  if (q !== undefined) {
    return (
      <EmptyState
        icon={SearchX}
        title="Nothing matches"
        action={
          <Button variant="primary" size="sm" onClick={onClearSearch}>
            Clear filters
          </Button>
        }
      >
        {mine
          ? `None of your Teams has a name containing “${q}”.`
          : `No Team in this Organization has a name containing “${q}”.`}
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

function TeamTable({ orgSlug, teams }: { orgSlug: string; teams: Team[] }) {
  return (
    <Table head={head} label="Teams">
      {teams.map((team) => (
        <tr key={team.id}>
          <Cell>
            <Link
              to="/o/$orgSlug/teams/$teamId"
              params={{ orgSlug, teamId: team.id }}
              className={cx("font-medium", dataLinkStyles)}
            >
              {team.name}
            </Link>
          </Cell>
          <Cell className="text-fg-2">{team.owners.map((o) => o.displayName).join(", ")}</Cell>
          <Cell num>{team.memberCount}</Cell>
          <Cell>
            {team.myRole ? (
              <Pill tone={team.myRole === "owner" ? "accent" : "neutral"}>
                {teamRoleLabel[team.myRole]}
              </Pill>
            ) : (
              <span className="text-fg-3">—</span>
            )}
          </Cell>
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
