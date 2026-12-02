import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Bell, Ellipsis, SearchX, UserMinus, UserPlus } from "lucide-react";
import { useEffect, useEffectEvent, useId, useRef, useState, type ReactNode } from "react";
import { flushSync } from "react-dom";

import {
  ApiError,
  type AccountSummary,
  type Team,
  type TeamMember,
  type TeamMemberList,
  type TeamRole,
} from "../../api/client";
import {
  addTeamMember,
  appRegistrationCountQuery,
  appRegistrationSummaryQuery,
  deleteTeam,
  expiringWithinDays,
  meQuery,
  orgQuery,
  patchListedTeam,
  patchListedTeamMember,
  removeListedTeamMember,
  removeTeamMember,
  setTeamMemberRole,
  teamMemberCountQuery,
  teamMemberListQuery,
  teamQuery,
} from "../../api/queries";
import { removeTeamMembers } from "../../bulkMembers";
import { TeamActivity } from "../../components/Activity";
import { BulkLines } from "../../components/BulkActions";
import { MemberSearch } from "../../components/MemberSearch";
import { TeamDigestCard } from "../../components/Digests";
import { useMemberBulkSelection } from "../../components/MemberBulkSelection";
import { MembershipRequestsCallout } from "../../components/MembershipRequestsCallout";
import { RequestToJoin } from "../../components/RequestToJoin";
import { TeamDefaultsPanel } from "../../components/TeamDefaults";
import { TeamNotifications } from "../../components/TeamNotifications";
import {
  CountValue,
  ExpiredCount,
  ExpiringCount,
  ExemptCount,
  PartiallyManagedCount,
  RotatingCount,
  SupersededCount,
  UnmanagedCount,
  expiredLabel,
  expiringLabel,
} from "../../components/TeamCounts";
import {
  Avatar,
  Button,
  Callout,
  Card,
  Cell,
  Dialog,
  DialogClose,
  DropdownMenu,
  DropdownMenuItem,
  EmptyState,
  ErrorAlert,
  Field,
  Highlight,
  Input,
  ListFoot,
  ListStatus,
  Loading,
  PageHeader,
  Pill,
  SearchBox,
  SelectCell,
  SelectionBar,
  Select,
  SkeletonRows,
  Table,
  Tabs,
  Time,
  buttonStyles,
  linkStyles,
  pageWidth,
  stickyActions,
  stickyActionsHead,
  useToast,
  type Column,
  cx,
} from "../../components/ui";
import { counted, teamRoleLabel } from "../../labels";
import { cutToMaxLength, matches } from "../../search";
import { activityFilters, validateTeamSearch, type TeamTab } from "../../teamSearch";
import { usePagedList, type PagedList } from "../../usePagedList";
import { useReplaceSearch } from "../../useUrlSearch";
import { trimmedSearch } from "../../useUrlSearchBox";
import { useSearchBox, type SearchBoxState } from "../../useSearchBox";
import { useUrlTab } from "../../useUrlTab";
import { useWidth } from "../../useWidth";
import { AppRegistrationList } from "./AppRegistrationsPage";
import { useOrgSlug } from "./useOrgSlug";

type TabValue = TeamTab;

/** A change to a Team member that may need a replacement Team owner. */
type MemberChange = "promote" | "demote" | "remove";

/**
 * Under 640px of the table's own width, the Team role, and an Organization
 * admin's last sign-in, go under the name, and the row keeps only its ⋯,
 * so the table never scrolls sideways (lists-at-scale.md §4.6, §6.2).
 */
const compactBelow = 640;

/**
 * The Team members table's columns. Only Organization admins see last
 * sign-ins (ADR-0012), and only those who manage the Team have actions.
 */
function memberColumns(showSignIns: boolean, compact: boolean, actions: boolean): Column[] {
  return [
    "Name",
    ...(compact ? [] : ["Team role", ...(showSignIns ? ["Last sign-in"] : [])]),
    ...(actions
      ? [{ label: "Actions", kind: "actions" as const, className: stickyActionsHead }]
      : []),
  ];
}

/**
 * A Team: its members, and the app registrations it claims (the master list
 * scoped to the Team). Team owners and Organization admins add, promote,
 * demote and remove members, and delete the Team; any Team member can
 * leave it, from the header (lists-at-scale.md §6.2). The members are a
 * paged list, Team owners first, searched by the API, with the search in
 * the URL, as ?q=…. Its Team members and Organization admins see its defaults for
 * its Rotation bindings, which its Team owners change, and its Activity.
 * Anyone else in the Organization sees only its Team owners (ADR-0012).
 */
export function TeamPage() {
  const orgSlug = useOrgSlug();
  const { teamId } = useParams({ strict: false });
  if (teamId === undefined) throw new Error("TeamPage is only for /o/$orgSlug/teams/$teamId");
  const me = useQuery(meQuery);
  const team = useQuery(teamQuery(orgSlug, teamId));
  // Whatever changes it here, such as its members, is in the list Back
  // returns to: as it's loaded afresh, not from a cache that may be older
  // than the list's (lists-at-scale.md §4.5).
  const queryClient = useQueryClient();
  const loadedTeam = team.isFetchedAfterMount && !team.isRefetchError ? team.data : undefined;
  useEffect(() => {
    if (loadedTeam) patchListedTeam(queryClient, orgSlug, loadedTeam, { own: false });
  }, [queryClient, orgSlug, loadedTeam]);
  // Set when a dialog found the Team deleted: once the reload says so,
  // focus goes to the page's title, which then says the Team wasn't found.
  const titleOnceGone = useRef(false);
  useEffect(() => {
    if (!titleOnceGone.current || !team.isError) return;
    titleOnceGone.current = false;
    const title = document.querySelector<HTMLElement>("main h1");
    if (title) {
      title.tabIndex = -1;
      title.focus();
    }
  }, [team.isError]);
  const canManage = team.data?.canManage === true;
  const org = useQuery(orgQuery(orgSlug));
  const canSeeActivity =
    (team.data !== undefined && team.data.myRole !== null) || org.data?.role === "admin";
  // A Team's member list is for its own members and Organization admins,
  // who can manage every Team.
  const canSeeMembers = team.data !== undefined && (team.data.myRole !== null || canManage);
  const claimed = useQuery(appRegistrationCountQuery(orgSlug, { teamId }));
  // The open tab lives in the URL, so Back returns to it, and a link can
  // open one. The Activity's filters do too, so a link can open it filtered,
  // and so does the Members tab's search.
  const search = validateTeamSearch(useSearch({ strict: false }));
  const [tab, openTab] = useUrlTab(search.tab, "members");
  const replaceSearch = useReplaceSearch();
  // Only while its tab is open: once another is, the URL is that tab's.
  const box = useSearchBox({
    search: search.q,
    onSearch: (q) => {
      void replaceSearch(q === undefined ? {} : { q }, { keepScroll: true });
    },
    active: tab === "members",
  });
  const members = usePagedList(
    "team-members",
    (rows) => ({
      ...teamMemberListQuery(orgSlug, teamId, search.q === undefined ? {} : { q: search.q }, rows),
      enabled: canSeeMembers,
    }),
    {
      items: (p) => p.members,
      total: (p) => p.total,
      describe: (added, shown, total) =>
        `${counted(added, "more member")} shown. Showing ${shown.toLocaleString()} of ${(total ?? shown).toLocaleString()}.`,
      noun: { one: "member", many: "members" },
      id: (m) => m.account.id,
    },
  );
  // What's typed, as it's searched for.
  const typed = trimmedSearch(cutToMaxLength(box.text));
  // The whole Team, which a search is of: the list's own total without
  // one, so the tab opens with one request.
  const whole = useQuery({
    ...teamMemberCountQuery(orgSlug, teamId, {}),
    enabled: canSeeMembers && (search.q !== undefined || typed !== undefined),
  });
  const wholeCount = search.q === undefined ? members.foot.total : whole.data;
  // Leave Team…, from the header: your Team role, or null while it's
  // closed. It stays open while it's sent, though a reload says you've
  // left meanwhile and the button that opened it has gone.
  const [leaving, setLeaving] = useState<TeamRole | null>(null);
  // While it's open, it follows your Team role as the Team reloads, and
  // keeps the last one you had once a reload says you've left.
  const myRole = team.data?.myRole ?? null;
  if (leaving !== null && myRole !== null && myRole !== leaving) setLeaving(myRole);
  const leaveButton = useRef<HTMLButtonElement>(null);
  const filters = activityFilters(search);
  // A panel loads once it's first opened, then keeps its state.
  const [opened, setOpened] = useState<ReadonlySet<TabValue>>(() => new Set(["members", tab]));
  if (!opened.has(tab)) setOpened(new Set([...opened, tab]));
  // A linked tab this person can't see opens Members instead, in place of
  // the link's entry, once the Team and their role have loaded to say so.
  const refused =
    (tab === "activity" || tab === "defaults") &&
    team.data !== undefined &&
    org.data !== undefined &&
    !canSeeActivity;
  const refuse = useEffectEvent(() => {
    openTab("members", { replace: true });
  });
  useEffect(() => {
    if (refused) refuse();
  }, [refused]);
  const notificationsPanel = useRef<HTMLDivElement>(null);

  // The Team, and the Requests view's counts and lists: adding someone who
  // asked to join approves their request, and a Team role decides who may
  // decide them.
  const refresh = () =>
    Promise.all(
      ["teams", "requests"].map((key) =>
        queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, key] }),
      ),
    );
  // Changing a member's Team role, or removing them, or leaving, naming a
  // replacement if they're the last Team owner. The row is put in place, or
  // taken out, at once, however many pages are shown, before the list is
  // checked (lists-at-scale.md §4.5).
  const change = async (
    accountId: string,
    action: MemberChange,
    replacement: string | undefined,
  ) => {
    try {
      if (action === "remove") {
        await removeTeamMember(orgSlug, teamId, accountId, replacement);
        removeListedTeamMember(queryClient, orgSlug, teamId, accountId);
      } else {
        const changed = await setTeamMemberRole(
          orgSlug,
          teamId,
          accountId,
          action === "promote" ? "owner" : "member",
          action === "demote" ? replacement : undefined,
        );
        patchListedTeamMember(queryClient, orgSlug, teamId, changed);
      }
    } catch (error) {
      // A conflict, such as a Team owner count this page had stale, is
      // reloaded before the dialog says so, so it then asks for, or stops
      // asking for, a replacement as the Team now needs. So is a refusal:
      // you may no longer manage the Team, and once the dialog closes, the
      // page offers only what you may do.
      if (error instanceof ApiError && (error.status === 409 || error.status === 403)) {
        await refresh();
      }
      throw error;
    }
    await Promise.all([
      refresh(),
      // A role change asks whether you're an Organization admin, which may
      // have changed meanwhile, so it's reloaded too.
      action !== "remove" &&
        queryClient.invalidateQueries({ queryKey: orgQuery(orgSlug).queryKey, exact: true }),
    ]);
  };

  if (team.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  const notFound = team.error instanceof ApiError && team.error.status === 404;
  // A reload that fails for a moment leaves the page as it was, with a
  // settings form's unsaved changes, under why. A Team that's gone doesn't.
  if (team.data === undefined || notFound) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title={notFound ? "Team not found" : "Couldn’t load the Team"} />
        <ErrorAlert error={team.error} />
      </main>
    );
  }

  const t = team.data;
  const ownerCount = t.owners.length;
  // Those shown, whom Add a member doesn't offer; the API refuses anyone
  // else already on the Team, saying so.
  const onTeam = new Set((members.items ?? []).map((m) => m.account.id));
  const showSignIns = org.data?.role === "admin";
  const myAccount = me.data?.account;
  // Anyone on the Team may leave it; an Organization admin who isn't, can't.
  const canLeave = t.myRole !== null && myAccount !== undefined;
  const leaveTrigger = canLeave && (
    <Button
      ref={leaveButton}
      variant="danger"
      onClick={() => {
        setLeaving(t.myRole);
      }}
    >
      Leave Team…
    </Button>
  );
  const divider = <span aria-hidden className="h-5 w-px bg-border-strong max-[860px]:hidden" />;

  const panel = (value: TabValue, content: ReactNode) => (opened.has(value) ? content : null);

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={t.name}
        pills={
          t.myRole && (
            <Pill tone={t.myRole === "owner" ? "accent" : "neutral"}>
              {teamRoleLabel[t.myRole]}
            </Pill>
          )
        }
        description={
          <span className="[overflow-wrap:anywhere]">
            {ownersLine(t.owners.map((o) => o.displayName))}created <Time at={t.createdAt} />
          </span>
        }
        actions={
          // The order direction.md §3 sets: the primary, the red ghost, a
          // divider, the utilities, and the action that removes the Team
          // last, after its own divider. Without that, Leave Team… is the
          // last, as the action that removes something of yours.
          <>
            <RequestToJoin orgSlug={orgSlug} team={t} placement="header" />
            {canManage && (
              <AddMemberDialog orgSlug={orgSlug} team={t} onTeam={onTeam} onAdded={refresh} />
            )}
            {canManage && leaveTrigger && (
              <>
                {leaveTrigger}
                {divider}
              </>
            )}
            <Link
              to="/o/$orgSlug/notifications"
              params={{ orgSlug }}
              search={{ subscribe: true, teamIds: [teamId] }}
              aria-label={`Subscribe to ${t.name}’s app registrations`}
              className={buttonStyles("ghost")}
            >
              <Bell aria-hidden size={15} />
              Subscribe
            </Link>
            {canManage && (
              <>
                {divider}
                <DeleteTeamDialog orgSlug={orgSlug} team={t} />
              </>
            )}
            {!canManage && leaveTrigger && (
              <>
                {divider}
                {leaveTrigger}
              </>
            )}
          </>
        }
      />
      {leaving && myAccount && (
        <MemberChangeDialog
          account={myAccount}
          role={t.myRole ?? leaving}
          team={t}
          self
          orgAdmin={org.data?.role === "admin"}
          action="remove"
          lastOwner={t.myRole === "owner" && ownerCount === 1}
          orgSlug={orgSlug}
          onConfirm={(replacement) => change(myAccount.id, "remove", replacement)}
          onClose={() => {
            setLeaving(null);
          }}
          onGone={(teamGone) => {
            titleOnceGone.current = teamGone;
            void refresh();
          }}
          onCloseAutoFocus={(event) => {
            // Back to Leave Team…, or, once you've left and it's gone, to
            // the page's title, as the page has changed around you.
            event.preventDefault();
            if (leaveButton.current?.isConnected) leaveButton.current.focus();
            else focusPageTitle();
          }}
        />
      )}
      {team.error && (
        <div className="mb-5">
          <ErrorAlert error={team.error} />
        </div>
      )}

      <div className="grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        <Tabs
          label="Team"
          className="min-w-0"
          // A linked tab this person can't see opens Members instead.
          value={(tab === "activity" || tab === "defaults") && !canSeeActivity ? "members" : tab}
          onValueChange={(v) => {
            openTab(v as TabValue);
          }}
          tabs={[
            {
              value: "members",
              label: "Members",
              count: canSeeMembers ? wholeCount : t.memberCount,
              content: !canSeeMembers ? (
                <TeamOwners team={t} />
              ) : (
                <>
                  <MembershipRequestsCallout orgSlug={orgSlug} teamId={teamId} className="mb-3" />
                  <MembersPanel
                    team={t}
                    q={search.q}
                    box={box}
                    typed={typed}
                    paged={members}
                    wholeCount={wholeCount}
                    myId={myAccount?.id}
                    showSignIns={showSignIns}
                    orgAdmin={org.data?.role === "admin"}
                    ownerCount={ownerCount}
                    orgSlug={orgSlug}
                    changeMember={change}
                    onReload={(teamGone) => {
                      titleOnceGone.current = teamGone;
                      void refresh();
                    }}
                  />
                </>
              ),
            },
            {
              value: "app-registrations",
              label: "App registrations",
              count: claimed.data,
              content: panel(
                "app-registrations",
                <>
                  <AppRegistrationList
                    orgSlug={orgSlug}
                    filters={{ teamId }}
                    filtered={false}
                    within="team"
                    besideCount={
                      <Link
                        to="/o/$orgSlug/app-registrations"
                        params={{ orgSlug }}
                        search={{ teamId }}
                        className={linkStyles}
                      >
                        Open in the master list
                      </Link>
                    }
                    empty={
                      <EmptyState title="No app registrations yet">
                        The {t.name} Team hasn’t claimed any. Claim them from the master list.
                      </EmptyState>
                    }
                  />
                </>,
              ),
            },
            {
              value: "notifications",
              label: "Notifications",
              content: (
                <div ref={notificationsPanel} tabIndex={-1} className="outline-none">
                  {panel(
                    "notifications",
                    <TeamNotifications
                      key={teamId}
                      orgSlug={orgSlug}
                      teamId={teamId}
                      teamName={t.name}
                      // Who gets it is for the Team's own members and Organization admins.
                      showWho={canSeeActivity}
                      myId={me.data?.account.id}
                    />,
                  )}
                </div>
              ),
            },
            ...(canSeeActivity
              ? [
                  {
                    value: "defaults",
                    label: "Defaults",
                    content: panel(
                      "defaults",
                      <TeamDefaultsPanel orgSlug={orgSlug} teamId={teamId} teamName={t.name} />,
                    ),
                  },
                  {
                    value: "activity",
                    label: "Activity",
                    content: panel(
                      "activity",
                      <TeamActivity
                        orgSlug={orgSlug}
                        team={{ id: teamId, name: t.name }}
                        filters={filters}
                      />,
                    ),
                  },
                ]
              : []),
          ]}
        />

        <aside
          aria-label={`About ${t.name}`}
          className="flex flex-col gap-4 min-[1024px]:sticky min-[1024px]:top-16"
        >
          <AtAGlance orgSlug={orgSlug} team={t} />
          <TeamDigestCard
            orgSlug={orgSlug}
            teamId={teamId}
            onEdit={() => {
              flushSync(() => {
                openTab("notifications");
              });
              notificationsPanel.current?.focus();
            }}
          />
        </aside>
      </div>
    </main>
  );
}

/** How many Team owners the page header names. The Members tab has them all. */
const namedOwners = 3;

/** The page header's Team owners, up to namedOwners of them, such as "Team owners: Avery Operator, Dana Invitee · ". */
function ownersLine(names: string[]): string {
  if (names.length === 0) return "";
  const rest = names.length - namedOwners;
  return `${names.length === 1 ? "Team owner" : "Team owners"}: ${names.slice(0, namedOwners).join(", ")}${rest > 0 ? ` and ${String(rest)} more` : ""} · `;
}

/**
 * What someone outside the Team sees in place of its members: its Team
 * owners, whom to ask about it (ADR-0012).
 */
function TeamOwners({ team }: { team: Team }) {
  return (
    <>
      <Callout tone="info">
        <p>
          Only this Team’s members and Organization admins can see who’s on it. Ask one of its Team
          owners to add you, or request to join.
        </p>
      </Callout>
      <Table head={["Team owner"]} label={`Team owners of ${team.name}`} className="mt-4">
        {team.owners.map((o) => (
          <tr key={o.id}>
            <Cell>
              <div className="flex items-center gap-2.5">
                <Avatar name={o.displayName} size="sm" />
                <span className="font-medium">{o.displayName}</span>
              </div>
            </Cell>
          </tr>
        ))}
      </Table>
    </>
  );
}

/**
 * The Team in numbers, for the rail: one count of its claimed app
 * registrations, as Your Teams on the Overview shows it. Expired client
 * secrets are toned by their share of all the Team's client secrets, and
 * expiring ones by their share of its active ones. What Lookout rotates
 * itself is plain counts.
 */
function AtAGlance({ orgSlug, team }: { orgSlug: string; team: Team }) {
  const summary = useQuery(appRegistrationSummaryQuery(orgSlug, { teamId: team.id }));
  const s = summary.data;
  const failed = summary.isError;
  // Ruled rows have a rule above them: what Lookout rotates itself, which
  // needs nobody, stands apart from what does.
  const rows: { term: string; detail: ReactNode; ruled?: boolean }[] = [
    { term: "Members", detail: team.memberCount.toLocaleString() },
    {
      term: "Claimed app registrations",
      detail: <CountValue count={s?.appRegistrations.total} failed={failed} />,
    },
    {
      term: "Partially managed",
      detail: (
        <PartiallyManagedCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />
      ),
    },
    {
      term: expiredLabel,
      detail: <ExpiredCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />,
    },
    {
      term: expiringLabel,
      detail: <ExpiringCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />,
    },
    {
      term: "Unmanaged client secrets",
      detail: <UnmanagedCount summary={s} failed={failed} />,
    },
    {
      term: "Exempt client secrets",
      detail: <ExemptCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />,
    },
    {
      term: `Rotating in ${String(expiringWithinDays)} days`,
      detail: <RotatingCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />,
      ruled: true,
    },
    {
      term: "Superseded, still working",
      detail: <SupersededCount orgSlug={orgSlug} teamId={team.id} summary={s} failed={failed} />,
    },
    { term: "Created", detail: <Time at={team.createdAt} />, ruled: true },
  ];
  return (
    <Card region title="At a glance">
      <dl className="flex flex-col gap-2 text-sm">
        {rows.map((r) => (
          <div
            key={r.term}
            className={cx(
              "flex items-center justify-between gap-3",
              r.ruled && "mt-1 border-t border-border pt-3",
            )}
          >
            <dt className="text-fg-2">{r.term}</dt>
            <dd className="text-right font-semibold text-fg tabular-nums">{r.detail}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

/** A change to a Team member that a row asked for, and what asked for it, where focus goes back to. */
interface Changing {
  member: TeamMember;
  action: MemberChange;
  from: HTMLElement | null;
}

/** The rows last drawn, kept while a new search is out, to narrow at once in the browser. */
interface Drawn {
  /** Which list they're of: its cached pages, as the query has them, and the search. */
  pages: unknown;
  q: string | undefined;
  members: TeamMember[];
}

/**
 * The Members tab: a page of the Team's members at a time, Team owners
 * first, searched by name, email or username (lists-at-scale.md §6.2). The
 * API searches, ranks and pages; while it answers, the rows on screen
 * narrow at once by the same rules. Your own row is marked "You", and has
 * no Leave Team: that's in the header.
 */
function MembersPanel({
  team,
  q,
  box,
  typed,
  paged,
  wholeCount,
  myId,
  showSignIns,
  orgAdmin,
  ownerCount,
  orgSlug,
  changeMember,
  onReload,
}: {
  team: Team;
  /** The URL's search. */
  q: string | undefined;
  box: SearchBoxState;
  /** What's typed, as it's searched for. */
  typed: string | undefined;
  paged: PagedList<TeamMember, TeamMemberList>;
  /** How many members the Team has, once known. */
  wholeCount: number | undefined;
  myId: string | undefined;
  showSignIns: boolean;
  orgAdmin: boolean;
  ownerCount: number;
  orgSlug: string;
  /** Changes a member's Team role, or removes them, once their dialog is confirmed. */
  changeMember: (
    accountId: string,
    action: MemberChange,
    replacement: string | undefined,
  ) => Promise<void>;
  onReload: (teamGone: boolean) => void;
}) {
  const list = paged.query;
  const total = paged.foot.total;
  const closeMatches = list.data?.pages[0]?.closeMatches === true;

  // The rows on screen, kept as they change, for a new search to narrow:
  // whenever the cached pages do, as when a role change puts a row in
  // place, so the narrowed rows are never older than those drawn.
  const pages = list.data?.pages;
  const [drawn, setDrawn] = useState<Drawn>();
  if (
    paged.items !== undefined &&
    (drawn === undefined ||
      drawn.pages !== pages ||
      drawn.q !== q ||
      drawn.members.length !== paged.items.length)
  ) {
    setDrawn({ pages, q, members: paged.items });
  }
  // A search is out: typed, and not yet in the URL, or in it and not yet answered.
  const searching =
    typed !== undefined && (typed !== q || (paged.items === undefined && !list.isError));
  // Meanwhile, the rows on screen narrow at once, by the same rules (§5.1).
  const narrowed =
    searching && drawn
      ? drawn.members.filter((m) =>
          matches([m.account.displayName, m.account.email, m.account.username], typed),
        )
      : undefined;
  const members = narrowed ?? paged.items;
  const mark = narrowed ? typed : closeMatches ? undefined : q;

  // The change a row's dialog asks about. It's the panel's, not the row's,
  // so the dialog stays open while it's sent, though the row goes, as on
  // removing someone, or its actions do, as on making yourself a Team
  // member without being an Organization admin. It shows them as the rows
  // now have them, or as they were once their row has gone.
  const [changing, setChanging] = useState<Changing>();
  const current =
    (changing && paged.items?.find((m) => m.account.id === changing.member.account.id)) ??
    changing?.member;
  const changingSelf = current !== undefined && current.account.id === myId;

  const root = useRef<HTMLDivElement>(null);
  const searchInput = useRef<HTMLInputElement>(null);
  const width = useWidth(root);
  const compact = width > 0 && width < compactBelow;
  const columns = memberColumns(showSignIns, compact, team.canManage);
  const quoted = q !== undefined && `“${q}”`;
  const closest = list.data?.pages[0]?.members.length ?? 0;
  const label = `Members of ${team.name}`;

  // Selection (bulk-actions.md slice 8), for those who manage the Team, the
  // only ones a bulk Remove applies to: of the rows ticked or every member
  // that matches the search.
  const selectable = team.canManage;
  const bulk = useMemberBulkSelection<TeamMember>({
    orgSlug,
    queryKey: teamMemberListQuery(orgSlug, team.id, q === undefined ? {} : { q }, paged.foot.rows)
      .queryKey,
    rows: selectable ? members : [],
    id: (m) => m.account.id,
    total,
    q,
    plural: "members",
    actions: [
      {
        ...removeTeamMembers,
        applies: (m) => removeTeamMembers.applies({ self: m.account.id === myId }),
      },
    ],
    query: (except) => ({ memberQuery: q === undefined ? {} : { q }, except }),
    // A Team's members, by IDs or by its search, are of the Team.
    scope: { teamId: team.id },
    afterStart: () => root.current?.querySelector<HTMLElement>("thead input[type=checkbox]"),
  });
  const status = (covered: boolean) =>
    searching ? (
      <ListStatus count={wholeCount} noun="member" searching covered={covered} className="" />
    ) : closeMatches ? (
      <ListStatus
        count={0}
        of={wholeCount}
        noun="member"
        qualifiers={[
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
        noun="member"
        qualifiers={[quoted]}
        loaded={paged.status}
        covered={covered}
        className=""
      />
    );
  const skeletonHead = selectable
    ? [{ label: "Select", hidden: true, className: "w-10" }, ...columns]
    : columns;

  return (
    <>
      <BulkLines orgSlug={orgSlug} of="team_members" teamId={team.id} />
      <SearchBox
        box={box}
        label="Search this Team’s members"
        placeholder="Search this Team’s members…"
        searching={searching}
        inputRef={searchInput}
      />
      <div ref={root} className="mt-4">
        <ErrorAlert error={list.error} />
        {selectable ? (
          <SelectionBar
            status={status}
            words={bulk.words}
            label="Actions for the selected members"
            actions={bulk.barActions}
            onSelectAll={bulk.selection.selectAllMatching}
            onClear={bulk.selection.clear}
          />
        ) : (
          <div className="mb-2.5">{status(false)}</div>
        )}
        {bulk.dialog}
        {members === undefined ? (
          !list.isError && (
            <>
              <p className="sr-only">Loading members…</p>
              <Table head={skeletonHead} label={label}>
                <SkeletonRows columns={skeletonHead.length} />
              </Table>
            </>
          )
        ) : members.length === 0 ? (
          !narrowed &&
          q !== undefined && (
            <EmptyState
              icon={SearchX}
              title={`No member matches “${q}”`}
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
              The search looks at names, email addresses and usernames.
            </EmptyState>
          )
        ) : (
          <>
            {closeMatches && !narrowed && q !== undefined && (
              <Callout tone="info" className="mb-3">
                <p>Nothing matches “{q}” exactly. These are close.</p>
              </Callout>
            )}
            <Table
              head={columns}
              label={label}
              selection={
                selectable
                  ? {
                      head: bulk.selection.head,
                      label: `Select all ${members.length.toLocaleString()} shown`,
                      onToggle: bulk.selection.toggleShown,
                    }
                  : undefined
              }
            >
              {members.map((m) => (
                <MemberRow
                  key={m.account.id}
                  member={m}
                  selected={selectable ? bulk.selection.isSelected(m.account.id) : undefined}
                  onSelect={
                    selectable
                      ? (on, shift) => {
                          bulk.selection.toggle(m.account.id, on, shift);
                        }
                      : undefined
                  }
                  team={team}
                  showSignIn={showSignIns}
                  compact={compact}
                  mark={mark}
                  self={m.account.id === myId}
                  onAction={(action, from) => {
                    setChanging({ member: m, action, from });
                  }}
                />
              ))}
            </Table>
          </>
        )}
        {!narrowed && <ListFoot foot={paged.foot} />}
      </div>
      {changing && current && (
        <MemberChangeDialog
          // A fresh dialog for each member.
          key={changing.member.account.id}
          account={current.account}
          role={current.role}
          team={team}
          self={changingSelf}
          orgAdmin={orgAdmin}
          action={changing.action}
          lastOwner={current.role === "owner" && ownerCount === 1}
          orgSlug={orgSlug}
          onConfirm={(replacement) =>
            changeMember(changing.member.account.id, changing.action, replacement)
          }
          onClose={() => {
            setChanging(undefined);
          }}
          onGone={onReload}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            const target = changing.from;
            if (target?.isConnected) {
              target.focus();
            } else if (changingSelf && changing.action === "demote") {
              // You can't manage the Team now, so the page has changed
              // around you: start again at its title.
              focusPageTitle();
            } else {
              document.querySelector<HTMLElement>("[role=tabpanel]:not([hidden])")?.focus();
            }
          }}
        />
      )}
    </>
  );
}

/** Focuses the page's title, made focusable from script only. */
function focusPageTitle() {
  const title = document.querySelector<HTMLElement>("main h1");
  if (title) {
    title.tabIndex = -1;
    title.focus();
  }
}

/**
 * One Team member. Its one text action changes their Team role, once a
 * dialog has asked; the menu beside it removes them. Your own row has only
 * the role change, as Leave Team… is in the page's header. Under 640px
 * (compact), the role change is in the menu too, so the row keeps only its
 * ⋯, as a phone has no room for the button beside the name. The dialog is
 * the panel's (onAction).
 */
function MemberRow({
  member,
  selected = false,
  onSelect,
  team,
  showSignIn,
  compact,
  mark,
  self,
  onAction,
}: {
  member: TeamMember;
  /** Whether it's ticked, in a table with selection. */
  selected?: boolean;
  /** Ticks or unticks it, in a table with selection; shift, with Shift held, the rows between (bulk-actions.md §5). */
  onSelect?: (on: boolean, shift: boolean) => void;
  team: Team;
  /** Whether to show their last sign-in, which only Organization admins see. */
  showSignIn: boolean;
  /** Whether the Team role, and the last sign-in, go under the name. */
  compact: boolean;
  /** What to mark in the name and the line under it: the search, or nothing for close matches. */
  mark: string | undefined;
  self: boolean;
  /** Asks for a change, from the button or the menu that asked, where focus goes back to. */
  onAction: (action: MemberChange, from: HTMLElement | null) => void;
}) {
  const { account, role } = member;
  const name = account.displayName;
  const detail = account.email ?? account.username;
  const roleButton = useRef<HTMLButtonElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  const canRemove = team.canManage && !self;
  const roleChange: MemberChange = role === "member" ? "promote" : "demote";
  const roleLabel = role === "member" ? "Make Team owner" : "Make Team member";
  // Beside the name above 640px; in the menu below it.
  const roleButtonShown = team.canManage && !compact;
  const menu = canRemove || (team.canManage && compact);

  return (
    <tr data-selected={selected || undefined}>
      {onSelect && (
        <SelectCell checked={selected} label={`Select ${name}`} onChange={onSelect} top={compact} />
      )}
      <Cell className={cx(compact && "w-full")}>
        <div className="flex items-center gap-2.5">
          <Avatar name={name} size="sm" />
          <div className="min-w-0">
            <span className="block">
              <span className="font-medium [overflow-wrap:anywhere] [&_mark]:text-fg">
                <Highlight text={name} query={mark ?? ""} />
              </span>
              {self && (
                <>
                  {" "}
                  <Pill tone="outline">You</Pill>
                </>
              )}
            </span>
            {detail && (
              // A mark's text on this --fg-3 line is --fg-2, which reads on --surface-3.
              <span className="block text-xs text-fg-3 [overflow-wrap:anywhere] [&_mark]:text-fg-2">
                <Highlight text={detail} query={mark ?? ""} />
              </span>
            )}
            {compact && (
              <span className="block text-xs whitespace-normal text-fg-2">
                <span className="font-medium">{teamRoleLabel[role]}</span>
                {showSignIn && member.lastSignInAt && (
                  <>
                    {" · Last sign-in "}
                    <Time at={member.lastSignInAt} dateOnly />
                  </>
                )}
              </span>
            )}
          </div>
        </div>
      </Cell>
      {!compact && (
        <>
          <Cell>
            <Pill tone={role === "owner" ? "accent" : "neutral"}>{teamRoleLabel[role]}</Pill>
          </Cell>
          {showSignIn && (
            <Cell className="whitespace-nowrap text-fg-2">
              {member.lastSignInAt && <Time at={member.lastSignInAt} />}
            </Cell>
          )}
        </>
      )}
      {team.canManage && (
        <Cell actions className={stickyActions}>
          <div className="inline-flex items-center gap-1">
            {roleButtonShown && (
              <Button
                ref={roleButton}
                size="sm"
                variant="ghost"
                // Its name, "Make Team owner: <name>", starts with what it shows.
                aria-label={`${roleLabel}: ${name}`}
                onClick={() => {
                  onAction(roleChange, roleButton.current);
                }}
              >
                {roleLabel}
              </Button>
            )}
            {menu && (
              <DropdownMenu
                align="end"
                label={`More actions for ${name}`}
                trigger={
                  <Button
                    ref={menuButton}
                    size="sm"
                    variant="ghost"
                    icon={Ellipsis}
                    aria-label={`More actions for ${name}`}
                  />
                }
              >
                {compact && (
                  <DropdownMenuItem
                    onSelect={() => {
                      onAction(roleChange, menuButton.current);
                    }}
                  >
                    {roleLabel}…
                  </DropdownMenuItem>
                )}
                {canRemove && (
                  <DropdownMenuItem
                    danger
                    icon={UserMinus}
                    onSelect={() => {
                      onAction("remove", menuButton.current);
                    }}
                  >
                    Remove
                  </DropdownMenuItem>
                )}
              </DropdownMenu>
            )}
          </div>
        </Cell>
      )}
    </tr>
  );
}

/** What a Team member's change was sent with, as its dialog showed it. */
interface SentChange {
  orgAdmin: boolean;
  replacing: boolean;
  /** Who takes over, if it asked. */
  replacement: AccountSummary | undefined;
}

/**
 * Confirms changing a Team member's Team role, or removing them, or, for
 * your own membership, leaving the Team (lists-at-scale.md §6.2). When
 * they're the last Team owner, it also asks who takes over, as every Team
 * keeps one. A role change, and leaving, show a toast once they're done.
 */
function MemberChangeDialog({
  account,
  role,
  team,
  self,
  orgAdmin: liveOrgAdmin,
  action,
  lastOwner,
  orgSlug,
  onConfirm,
  onClose,
  onGone,
  onCloseAutoFocus,
}: {
  /** Whose membership it changes. */
  account: { id: string; displayName: string };
  /** Their Team role, before the change. */
  role: TeamRole;
  team: Team;
  self: boolean;
  /** Whether you're an Organization admin, who can undo your own Team role change. */
  orgAdmin: boolean;
  action: MemberChange;
  lastOwner: boolean;
  orgSlug: string;
  onConfirm: (replacement: string | undefined) => Promise<void>;
  onClose: () => void;
  /**
   * Reloads the Team, once the dialog has closed on someone who isn't on it
   * any more, or on a Team that's been deleted (teamGone).
   */
  onGone: (teamGone: boolean) => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  const formId = useId();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(true);
  const [replacement, setReplacement] = useState<AccountSummary>();
  const name = account.displayName;
  // Removing yourself is leaving, with its own words.
  const leaving = self && action === "remove";
  // Whether you're an Organization admin decides the words for your own row,
  // so it's reloaded as that opens, reusing a reload that's already out.
  useEffect(() => {
    if (!self) return;
    void queryClient.invalidateQueries(
      { queryKey: orgQuery(orgSlug).queryKey, exact: true },
      { cancelRefetch: false },
    );
  }, [queryClient, orgSlug, self]);
  // Who takes over is asked only when the last Team owner is demoted or removed.
  const live = { orgAdmin: liveOrgAdmin, replacing: lastOwner && action !== "promote" };
  const confirm = useMutation({
    // What it's sent with is what it showed, so its toast says what was sent.
    mutationFn: (sent: SentChange) => onConfirm(sent.replacement?.id),
    onSuccess: (_, sent) => {
      setOpen(false);
      if (action === "promote") {
        toast.show({
          title: self
            ? `You’re now a Team owner of the ${team.name} Team.`
            : `Made ${name} a Team owner of the ${team.name} Team.`,
        });
      } else if (action === "demote") {
        toast.show({
          title: self
            ? `You’re now a Team member of the ${team.name} Team.`
            : `Made ${name} a Team member of the ${team.name} Team.`,
          ...(sent.replacement && {
            description: `${sent.replacement.displayName} is a Team owner now.`,
          }),
        });
      } else if (leaving) {
        toast.show({
          title: `You left the ${team.name} Team.`,
          ...(sent.replacement && {
            description: `${sent.replacement.displayName} is a Team owner now.`,
          }),
        });
      }
    },
  });
  // While it's sent, and once it's done, it shows what it was sent with, so a
  // reload that lands meanwhile can't change its words, its verb's colour or
  // its replacement. After a failure it shows what's true now.
  const { orgAdmin, replacing } = confirm.isPending || confirm.isSuccess ? confirm.variables : live;
  const sending = confirm.isPending || confirm.isSuccess;
  const verbButton = useRef<HTMLButtonElement>(null);
  const alertId = useId();
  const lastOwnerRefused =
    confirm.error instanceof ApiError && confirm.error.code === "last_team_owner";
  const formElement = useRef<HTMLFormElement>(null);
  // A failure that leaves it asking who takes over, such as the server
  // saying they're now the last Team owner, disables the verb, which had
  // focus: focus goes to the search for who takes over instead.
  useEffect(() => {
    if (!confirm.isError || !replacing || replacement !== undefined) return;
    const active = document.activeElement;
    if (active !== document.body && active !== verbButton.current) return;
    formElement.current?.querySelector<HTMLInputElement>("[role=combobox]")?.focus();
  }, [confirm.isError, confirm.error, replacing, replacement]);

  const verb =
    action === "promote"
      ? self
        ? "Make yourself a Team owner"
        : `Make ${name} a Team owner`
      : action === "demote"
        ? self
          ? "Make yourself a Team member"
          : `Make ${name} a Team member`
        : self
          ? "Leave Team"
          : `Remove ${name}`;
  // A role change names the Team, which the verb leaves out. Leaving names
  // it under the title, as the one object it acts on.
  const title = leaving
    ? "Leave the Team"
    : action === "remove"
      ? `${verb}?`
      : `${verb} of ${team.name}?`;
  // Who stays a Team owner once you've left, as the dialog opened.
  const remaining = team.owners.filter((o) => o.id !== account.id).length;
  const consequence =
    action === "promote"
      ? self
        ? `As a Team owner, you’ll be listed as one of the ${team.name} Team’s Team owners and sent its Team owners’ emails, such as requests to join.`
        : `As a Team owner, ${name} can manage the ${team.name} Team’s members, claim and release app registrations for it, and configure their rotation.`
      : action === "demote"
        ? self
          ? orgAdmin
            ? `You’ll stay on the ${team.name} Team as a Team member, no longer listed as one of its Team owners or sent its Team owners’ emails, such as requests to join. As an Organization admin, you can still manage it.`
            : `You’ll stay on the ${team.name} Team as a Team member, no longer sent its Team owners’ emails, such as requests to join, and can no longer manage its members, claim or release app registrations for it, or configure their rotation. Another Team owner or an Organization admin can make you a Team owner again.`
          : `${name} stays on the ${team.name} Team as a Team member.`
        : leaving
          ? leaveConsequence(team.name, role, remaining, replacing, orgAdmin)
          : `${name} leaves the ${team.name} Team. You can add them back.`;

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Not while it's being sent: the dialog shows how that ends.
        if (!confirm.isPending) setOpen(o);
      }}
      onCloseAutoFocus={(event) => {
        // They've left the Team, or the Organization, or the Team is gone,
        // since the page loaded: the page is reloaded now the dialog that
        // said so has closed. Not before, as a reload without them would
        // take the dialog away with their row. Their row's button is about
        // to go, so focus goes to the Members tab instead.
        const gone =
          confirm.error instanceof ApiError && confirm.error.status === 404 ? confirm.error : null;
        if (gone) {
          event.preventDefault();
          document.querySelector<HTMLElement>("[role=tabpanel]:not([hidden])")?.focus();
        } else {
          onCloseAutoFocus(event);
        }
        onClose();
        if (gone) onGone(gone.code === "team_not_found");
      }}
      title={title}
      subject={leaving ? team.name : undefined}
      description={consequence}
      footer={
        <>
          <DialogClose>
            {/* Leaving's way out says what stays. */}
            <Button disabled={confirm.isPending}>{leaving ? "Stay on the Team" : "Cancel"}</Button>
          </DialogClose>
          <Button
            ref={verbButton}
            type="submit"
            form={formId}
            // A role change is undone with one press, so it's not a red verb,
            // unless it's your own demotion and you aren't an Organization
            // admin, who still manages the Team: then you can't undo it.
            variant={
              action === "remove" || (action === "demote" && self && !orgAdmin)
                ? "danger-solid"
                : "primary"
            }
            disabled={replacing && replacement === undefined}
            loading={confirm.isPending}
            // Focus stays on it while it's sent, and after a failure.
            keepFocus
          >
            {verb}
          </Button>
        </>
      }
    >
      <form
        ref={formElement}
        id={formId}
        aria-label={replacing ? "Replacement Team owner" : verb}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          // Enter in the form while it's sent sends nothing more.
          if (confirm.isPending) return;
          confirm.mutate({ ...live, replacement: live.replacing ? replacement : undefined });
        }}
      >
        {replacing && (
          <>
            <Callout tone="warning">
              <p>
                {self ? "You’re" : `${name} is`} this Team’s only Team owner. Choose who becomes
                Team owner in {self ? "your" : "their"} place. They join the Team if they aren’t on
                it.
                {leaving && " Or delete the Team instead, with Delete Team…."}
              </p>
            </Callout>
            <MemberSearch
              orgSlug={orgSlug}
              label="Replacement Team owner"
              exclude={new Set([account.id])}
              // While it's sent, and once it's done, who was sent, and no
              // other can be picked.
              value={sending ? confirm.variables.replacement : replacement}
              onChange={setReplacement}
              readOnly={sending}
              // Told why it's asking now, once focus has moved here.
              describedBy={lastOwnerRefused ? alertId : undefined}
            />
          </>
        )}
        {confirm.error && (
          <div id={alertId}>
            <ErrorAlert error={confirm.error} />
          </div>
        )}
      </form>
    </Dialog>
  );
}

/**
 * What leaving a Team means for you (lists-at-scale.md §6.2): what you stop
 * getting, how many Team owners remain if you're one, and how to come back.
 * An Organization admin still manages it, and adds themselves back.
 */
function leaveConsequence(
  teamName: string,
  role: TeamRole,
  remaining: number,
  replacing: boolean,
  orgAdmin: boolean,
): string {
  const back = orgAdmin
    ? "As an Organization admin, you can still manage it, and add yourself back."
    : "To come back, send a Membership request.";
  if (role === "member") {
    return orgAdmin
      ? `You’ll stop getting the ${teamName} Team’s email. ${back}`
      : `You’ll stop getting the ${teamName} Team’s email, and can’t manage its app registrations. ${back}`;
  }
  // The only Team owner names who takes over, in the dialog.
  const remain = replacing
    ? ""
    : ` ${remaining === 1 ? "1 Team owner remains" : `${remaining.toLocaleString()} Team owners remain`}.`;
  return `You’ll stop being a Team owner of the ${teamName} Team, and stop getting its email.${remain} ${back}`;
}

/** Add a member: the page's primary action, opening a dialog. */
function AddMemberDialog({
  orgSlug,
  team,
  onTeam,
  onAdded,
}: {
  orgSlug: string;
  team: Team;
  /** The IDs of the Team's members, whom it doesn't offer. */
  onTeam: ReadonlySet<string>;
  onAdded: () => Promise<unknown>;
}) {
  const formId = useId();
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [account, setAccount] = useState<AccountSummary>();
  const [role, setRole] = useState<TeamRole>("member");
  const add = useMutation({
    mutationFn: (a: AccountSummary) => addTeamMember(orgSlug, team.id, a.id, role),
    onSuccess: async (_, a) => {
      await onAdded();
      toast.show({
        title: `Added ${a.displayName} to the ${team.name} Team.`,
        description: `As ${teamRoleLabel[role]}.`,
      });
      setOpen(false);
      setAccount(undefined);
      setRole("member");
    },
  });

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o) add.reset();
        setOpen(o);
      }}
      trigger={
        <Button variant="primary" icon={UserPlus}>
          Add a member
        </Button>
      }
      title={`Add a member to the ${team.name} Team`}
      description="Anyone in this Organization can join its Teams. Invite people to the Organization first."
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="primary"
            disabled={account === undefined}
            loading={add.isPending}
            loadingLabel="Adding…"
          >
            Add to Team
          </Button>
        </>
      }
    >
      <form
        id={formId}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (account) add.mutate(account);
        }}
      >
        <MemberSearch
          orgSlug={orgSlug}
          label="Organization member"
          exclude={onTeam}
          value={account}
          onChange={setAccount}
        />
        <Field label="Team role">
          <Select
            value={role}
            onChange={(e) => {
              setRole(e.target.value as TeamRole);
            }}
          >
            <option value="member">{teamRoleLabel.member}</option>
            <option value="owner">{teamRoleLabel.owner}</option>
          </Select>
        </Field>
        <ErrorAlert error={add.error} />
      </form>
    </Dialog>
  );
}

/** Deleting the Team, once its name is typed to confirm: the page header's last action. */
function DeleteTeamDialog({ orgSlug, team }: { orgSlug: string; team: Team }) {
  const formId = useId();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const remove = useMutation({
    mutationFn: () => deleteTeam(orgSlug, team.id, typed),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: ["orgs", orgSlug, "teams", team.id] });
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      await navigate({ to: "/o/$orgSlug/teams", params: { orgSlug } });
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        // Not while deleting, whose answer, such as an error, it shows.
        if (remove.isPending) return;
        setOpen(o);
        if (!o) {
          setTyped("");
          remove.reset();
        }
      }}
      trigger={<Button variant="danger">Delete Team…</Button>}
      title={`Delete the ${team.name} Team?`}
      description="This ends every membership of the Team, releases every app registration it claims and cancels its pending requests. It can’t be undone."
      footer={
        <>
          <DialogClose>
            <Button disabled={remove.isPending}>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="danger-solid"
            disabled={typed !== team.name}
            loading={remove.isPending}
            loadingLabel="Deleting…"
          >
            Delete Team
          </Button>
        </>
      }
    >
      <form
        id={formId}
        aria-label={`Delete the ${team.name} Team`}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (typed === team.name && !remove.isPending) remove.mutate();
        }}
      >
        <Field
          label="Team name"
          help={
            <>
              Type <strong className="font-semibold text-fg">{team.name}</strong> to confirm.
            </>
          }
        >
          <Input
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value);
            }}
            autoComplete="off"
            spellCheck={false}
          />
        </Field>
        <ErrorAlert error={remove.error} />
      </form>
    </Dialog>
  );
}
