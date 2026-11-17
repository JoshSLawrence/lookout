import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import { Bell, Ellipsis, LogOut, UserMinus, UserPlus } from "lucide-react";
import { useId, useRef, useState, type ReactNode, type RefObject } from "react";
import { flushSync } from "react-dom";

import {
  ApiError,
  type AccountSummary,
  type Team,
  type TeamMember,
  type TeamRole,
} from "../../api/client";
import {
  addTeamMember,
  appRegistrationCountQuery,
  deleteTeam,
  meQuery,
  memberSearchMinLength,
  memberSearchQuery,
  orgQuery,
  removeTeamMember,
  setTeamMemberRole,
  teamMembersQuery,
  teamQuery,
  teamSubscriptionsQuery,
} from "../../api/queries";
import { TeamActivity } from "../../components/Activity";
import { TeamDigestCard, TeamDigestPanel } from "../../components/Digests";
import { MembershipRequestsCallout } from "../../components/MembershipRequestsCallout";
import { SubscriptionsPanel } from "../../components/Subscriptions";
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
  Input,
  Loading,
  PageHeader,
  Pill,
  Select,
  Skeleton,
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
} from "../../components/ui";
import { teamRoleLabel } from "../../labels";
import { validateTeamSearch, type TeamTab } from "../../teamSearch";
import { AppRegistrationList } from "./AppRegistrationsPage";
import { useDebounced } from "../../useDebounced";
import { useOrgSlug } from "./useOrgSlug";

/**
 * How long member search waits for typing to stop before searching. Each
 * Account may search only about 30 times a minute (ADR-0012).
 */
const MEMBER_SEARCH_DEBOUNCE_MS = 300;

type TabValue = TeamTab;

/** A change to a Team member that may need a replacement Team owner. */
type MemberChange = "demote" | "remove";

/** The Team members table's columns. Only Organization admins see last sign-ins (ADR-0012). */
function memberColumns(showSignIns: boolean): Column[] {
  return [
    "Name",
    "Team role",
    ...(showSignIns ? ["Last sign-in"] : []),
    { label: "Actions", kind: "actions", hidden: true, className: stickyActionsHead },
  ];
}

/**
 * A Team: its members, and the app registrations it claims (the master list
 * scoped to the Team). Team owners and Organization admins add, promote,
 * demote and remove members, and delete the Team; any Team member can
 * leave it. Its Team members and Organization admins see its Activity.
 * Anyone else in the Organization sees only its Team owners (ADR-0012).
 */
export function TeamPage() {
  const orgSlug = useOrgSlug();
  const { teamId } = useParams({ strict: false });
  if (teamId === undefined) throw new Error("TeamPage is only for /o/$orgSlug/teams/$teamId");
  const me = useQuery(meQuery);
  const team = useQuery(teamQuery(orgSlug, teamId));
  const canManage = team.data?.canManage === true;
  const org = useQuery(orgQuery(orgSlug));
  const canSeeActivity =
    (team.data !== undefined && team.data.myRole !== null) || org.data?.role === "admin";
  // A Team's member list is for its own members and Organization admins,
  // who can manage every Team.
  const canSeeMembers = team.data !== undefined && (team.data.myRole !== null || canManage);
  const members = useQuery({ ...teamMembersQuery(orgSlug, teamId), enabled: canSeeMembers });
  const claimed = useQuery(appRegistrationCountQuery(orgSlug, { teamId }));
  // A Team's Subscriptions are for its Team owners and Organization admins.
  const subscriptions = useQuery({
    ...teamSubscriptionsQuery(orgSlug, teamId),
    enabled: canManage,
  });
  const queryClient = useQueryClient();
  // The tab the link asked for, if any, opens first.
  const { tab: linkedTab = "members" } = validateTeamSearch(useSearch({ strict: false }));
  const [tab, setTab] = useState<TabValue>(linkedTab);
  // A panel loads once it's first opened, then keeps its state.
  const [opened, setOpened] = useState<ReadonlySet<TabValue>>(
    () => new Set(["members", linkedTab]),
  );
  const digestPanel = useRef<HTMLDivElement>(null);

  const refresh = () => queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
  const setRole = useMutation({
    mutationFn: ({ accountId, role }: { accountId: string; role: TeamRole }) =>
      setTeamMemberRole(orgSlug, teamId, accountId, role),
    onSuccess: refresh,
  });
  // Demoting or removing a member, naming a replacement if they're the last
  // Team owner.
  const change = async (
    member: TeamMember,
    action: MemberChange,
    replacement: string | undefined,
  ) => {
    if (action === "demote") {
      await setTeamMemberRole(orgSlug, teamId, member.account.id, "member", replacement);
    } else {
      await removeTeamMember(orgSlug, teamId, member.account.id, replacement);
    }
    await refresh();
  };

  if (team.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  if (team.isError) {
    const notFound = team.error instanceof ApiError && team.error.status === 404;
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title={notFound ? "Team not found" : "Couldn’t load the Team"} />
        <ErrorAlert error={team.error} />
      </main>
    );
  }

  const t = team.data;
  const openTab = (value: TabValue) => {
    setTab(value);
    setOpened((o) => (o.has(value) ? o : new Set([...o, value])));
  };
  const ownerCount = t.owners.length;
  const onTeam = new Set((members.data ?? []).map((m) => m.account.id));
  const showSignIns = org.data?.role === "admin";
  const columns = memberColumns(showSignIns);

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
          canManage
            ? "You can manage this Team. Every Team keeps at least one Team owner."
            : "Only Team owners and Organization admins can manage this Team."
        }
        actions={
          <>
            {canManage && (
              <AddMemberDialog orgSlug={orgSlug} team={t} onTeam={onTeam} onAdded={refresh} />
            )}
            <Link
              to="/o/$orgSlug/subscriptions"
              params={{ orgSlug }}
              search={{ subscribe: true, teamIds: [teamId] }}
              aria-label={`Subscribe to ${t.name}’s app registrations`}
              className={buttonStyles("ghost")}
            >
              <Bell aria-hidden size={15} />
              Subscribe
            </Link>
          </>
        }
      />
      <ErrorAlert error={setRole.error} />

      <div className="grid items-start gap-6 min-[1024px]:grid-cols-[minmax(0,1fr)_300px]">
        <Tabs
          label="Team"
          className="min-w-0"
          // A linked tab this person can't see opens Members instead.
          value={
            (tab === "subscriptions" && !canManage) || (tab === "activity" && !canSeeActivity)
              ? "members"
              : tab
          }
          onValueChange={(v) => {
            openTab(v as TabValue);
          }}
          tabs={[
            {
              value: "members",
              label: "Members",
              count: canSeeMembers ? members.data?.length : t.memberCount,
              content: !canSeeMembers ? (
                <TeamOwners team={t} />
              ) : (
                <>
                  <MembershipRequestsCallout orgSlug={orgSlug} teamId={teamId} className="mb-3" />
                  <ErrorAlert error={members.error} />
                  {!members.isError && (
                    <Table head={columns} label={`Members of ${t.name}`}>
                      {members.data === undefined ? (
                        <SkeletonRows columns={columns.length} />
                      ) : (
                        members.data.map((m) => (
                          <MemberRow
                            key={m.account.id}
                            member={m}
                            team={t}
                            showSignIn={showSignIns}
                            self={m.account.id === me.data?.account.id}
                            lastOwner={m.role === "owner" && ownerCount === 1}
                            orgSlug={orgSlug}
                            busy={setRole.isPending}
                            onPromote={() => {
                              setRole.mutate({ accountId: m.account.id, role: "owner" });
                            }}
                            onDemote={() => {
                              setRole.mutate({ accountId: m.account.id, role: "member" });
                            }}
                            onChange={(action, replacement) => change(m, action, replacement)}
                          />
                        ))
                      )}
                    </Table>
                  )}
                  {canManage && <DeleteTeamCard orgSlug={orgSlug} team={t} />}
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
                  <p className="text-sm text-fg-2">
                    The app registrations {t.name} claims.{" "}
                    <Link
                      to="/o/$orgSlug/app-registrations"
                      params={{ orgSlug }}
                      search={{ teamId }}
                      className={linkStyles}
                    >
                      Filter them in the master list
                    </Link>
                  </p>
                  <AppRegistrationList
                    orgSlug={orgSlug}
                    filters={{ teamId }}
                    filtered={false}
                    empty={
                      <EmptyState title="No app registrations yet">
                        {t.name} hasn’t claimed any. Claim them from the master list.
                      </EmptyState>
                    }
                  />
                </>,
              ),
            },
            {
              value: "digest",
              label: "Digest",
              content: (
                <div ref={digestPanel} tabIndex={-1} className="outline-none">
                  {panel("digest", <TeamDigestPanel orgSlug={orgSlug} teamId={teamId} />)}
                </div>
              ),
            },
            ...(canManage
              ? [
                  {
                    value: "subscriptions",
                    label: "Subscriptions",
                    count: subscriptions.data?.length,
                    content: panel(
                      "subscriptions",
                      <>
                        <p className="text-sm text-fg-2">
                          A Team’s Subscriptions email every member of {t.name}, as they are when
                          each event happens. Each person still gets each event once.
                        </p>
                        <SubscriptionsPanel orgSlug={orgSlug} teamId={teamId} />
                      </>,
                    ),
                  },
                ]
              : []),
            ...(canSeeActivity
              ? [
                  {
                    value: "activity",
                    label: "Activity",
                    content: panel(
                      "activity",
                      <TeamActivity orgSlug={orgSlug} team={{ id: teamId, name: t.name }} />,
                    ),
                  },
                ]
              : []),
          ]}
        />

        <aside
          aria-label={`About ${t.name}`}
          className="flex flex-col gap-4 max-[1023px]:order-first min-[1024px]:sticky min-[1024px]:top-16"
        >
          <AtAGlance orgSlug={orgSlug} team={t} />
          <TeamDigestCard
            orgSlug={orgSlug}
            teamId={teamId}
            onEdit={() => {
              flushSync(() => {
                openTab("digest");
              });
              digestPanel.current?.focus();
            }}
          />
        </aside>
      </div>
    </main>
  );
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
          owners to add you.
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
 * Finds an Organization member by name, email or username, then picks one
 * of the results. Only Organization admins can list every member
 * (ADR-0012), so a Team owner searches instead.
 */
function MemberPicker({
  orgSlug,
  label,
  exclude,
  value,
  onChange,
}: {
  orgSlug: string;
  /** The label of the list of results to pick from. */
  label: string;
  /** Members not to offer, such as those already on the Team. */
  exclude: ReadonlySet<string>;
  value: AccountSummary | undefined;
  onChange: (account: AccountSummary | undefined) => void;
}) {
  const [query, setQuery] = useState("");
  // One search once typing stops, not one per keystroke: each Account may
  // search only about 30 times a minute. memberSearchQuery sends nothing
  // until there are enough characters.
  const settled = useDebounced(query.trim(), MEMBER_SEARCH_DEBOUNCE_MS);
  const ready = settled.length >= memberSearchMinLength;
  const search = useQuery({
    ...memberSearchQuery(orgSlug, settled),
    placeholderData: keepPreviousData,
  });
  const limited =
    search.error instanceof ApiError && search.error.status === 429 ? search.error : undefined;
  const found = ready ? (search.data ?? []).filter((a) => !exclude.has(a.id)) : [];
  // The member already chosen stays listed while the search changes.
  const options = value && !found.some((a) => a.id === value.id) ? [value, ...found] : found;
  const prompt = !ready
    ? "Search to list members…"
    : search.isPending
      ? "Searching…"
      : found.length === 0
        ? "No members match"
        : "Choose a member…";

  return (
    <>
      <Field
        label="Search members"
        help={`Type at least ${String(memberSearchMinLength)} characters of a name, email or username.`}
      >
        <Input
          type="search"
          value={query}
          autoComplete="off"
          spellCheck={false}
          onChange={(e) => {
            setQuery(e.target.value);
          }}
        />
      </Field>
      <Field label={label}>
        <Select
          required
          value={value?.id ?? ""}
          disabled={options.length === 0}
          onChange={(e) => {
            onChange(options.find((a) => a.id === e.target.value));
          }}
        >
          <option value="">{prompt}</option>
          {options.map((a) => (
            <option key={a.id} value={a.id}>
              {a.email ? `${a.displayName} (${a.email})` : a.displayName}
            </option>
          ))}
        </Select>
      </Field>
      {limited ? (
        <Callout tone="warning">
          <p>{rateLimitedMessage(limited.retryAfter)}</p>
        </Callout>
      ) : (
        <ErrorAlert error={search.error} />
      )}
    </>
  );
}

/** What member search says once it's searched too often, given Retry-After. */
function rateLimitedMessage(retryAfter: number | undefined): string {
  const wait =
    retryAfter === undefined
      ? "Wait a moment"
      : `Wait ${String(retryAfter)} ${retryAfter === 1 ? "second" : "seconds"}`;
  return `You’ve searched a lot in a short time. ${wait}, then change the search to try again. Typing more of a name finds people in fewer searches.`;
}

/** A count for At a glance, with a placeholder while it loads. */
function GlanceCount({ count, failed }: { count: number | undefined; failed: boolean }) {
  if (count !== undefined) return <>{count.toLocaleString()}</>;
  if (failed) {
    return (
      <>
        <span aria-hidden>–</span>
        <span className="sr-only">Couldn’t count them</span>
      </>
    );
  }
  return (
    <>
      <span className="inline-flex align-middle">
        <Skeleton className="h-3.5 w-6" />
      </span>
      <span className="sr-only">Loading…</span>
    </>
  );
}

/** The Team in numbers, for the rail. */
function AtAGlance({ orgSlug, team }: { orgSlug: string; team: Team }) {
  const claimed = useQuery(appRegistrationCountQuery(orgSlug, { teamId: team.id }));
  const expiring = useQuery(
    appRegistrationCountQuery(orgSlug, { teamId: team.id, expiringWithinDays: 30 }),
  );
  const unmanaged = useQuery(
    appRegistrationCountQuery(orgSlug, { teamId: team.id, hasUnmanagedClientSecrets: true }),
  );
  const rows: { term: string; detail: ReactNode }[] = [
    { term: "Members", detail: team.memberCount.toLocaleString() },
    {
      term: "Claimed app registrations",
      detail: <GlanceCount count={claimed.data} failed={claimed.isError} />,
    },
    {
      term: "Expiring within 30 days",
      detail:
        expiring.data !== undefined && expiring.data > 0 ? (
          <Pill tone="warning" dot>
            {expiring.data.toLocaleString()}
          </Pill>
        ) : (
          <GlanceCount count={expiring.data} failed={expiring.isError} />
        ),
    },
    {
      term: "With unmanaged client secrets",
      detail: <GlanceCount count={unmanaged.data} failed={unmanaged.isError} />,
    },
    { term: "Created", detail: <Time at={team.createdAt} /> },
  ];
  return (
    <Card region title="At a glance">
      <dl className="flex flex-col gap-2 text-sm">
        {rows.map((r) => (
          <div key={r.term} className="flex items-center justify-between gap-3">
            <dt className="text-fg-2">{r.term}</dt>
            <dd className="text-right font-semibold text-fg tabular-nums">{r.detail}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

/**
 * One Team member. Its one text action changes their Team role; the menu
 * beside it removes them, or, on your own row, leaves the Team.
 */
function MemberRow({
  member,
  team,
  showSignIn,
  self,
  lastOwner,
  orgSlug,
  busy,
  onPromote,
  onDemote,
  onChange,
}: {
  member: TeamMember;
  team: Team;
  /** Whether to show their last sign-in, which only Organization admins see. */
  showSignIn: boolean;
  self: boolean;
  /** Whether they're its only Team owner, so a change needs a replacement. */
  lastOwner: boolean;
  /** The Organization to search for a replacement Team owner in. */
  orgSlug: string;
  busy: boolean;
  onPromote: () => void;
  onDemote: () => void;
  onChange: (action: MemberChange, replacement: string | undefined) => Promise<void>;
}) {
  const { account, role } = member;
  const name = account.displayName;
  const [changing, setChanging] = useState<MemberChange | null>(null);
  const roleButton = useRef<HTMLButtonElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  // Where focus goes once the dialog closes: what opened it, if it's still
  // there, or else the Members panel.
  const returnFocus = useRef<RefObject<HTMLButtonElement | null>>(roleButton);
  const canRemove = team.canManage || self;
  const removeLabel = self ? "Leave Team" : "Remove";

  const roleAction = team.canManage && (
    <Button
      ref={roleButton}
      size="sm"
      variant="ghost"
      // The hidden part of its name stays inside it, not off the side of the page.
      className="relative"
      disabled={busy}
      onClick={() => {
        if (role === "member") {
          onPromote();
        } else if (lastOwner) {
          returnFocus.current = roleButton;
          setChanging("demote");
        } else {
          onDemote();
        }
      }}
    >
      {/* Its name, "Make Team owner: <name>", starts with what it shows. One
          span, so the button's gap doesn't split it. */}
      <span>
        {role === "member" ? "Make Team owner" : "Make Team member"}
        <span className="sr-only">: {name}</span>
      </span>
    </Button>
  );

  return (
    <tr>
      <Cell>
        <div className="flex items-center gap-2.5">
          <Avatar name={name} size="sm" />
          <div className="min-w-0">
            <span className="block font-medium">{name}</span>
            {(account.email ?? account.username) && (
              <span className="block text-xs text-fg-3">{account.email ?? account.username}</span>
            )}
          </div>
        </div>
      </Cell>
      <Cell>
        <Pill tone={role === "owner" ? "accent" : "neutral"}>{teamRoleLabel[role]}</Pill>
      </Cell>
      {showSignIn && (
        <Cell className="whitespace-nowrap text-fg-2">
          {member.lastSignInAt && <Time at={member.lastSignInAt} />}
        </Cell>
      )}
      <Cell actions className={stickyActions}>
        <div className="inline-flex items-center gap-1">
          {roleAction}
          {canRemove &&
            (roleAction ? (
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
                <DropdownMenuItem
                  danger
                  icon={self ? LogOut : UserMinus}
                  onSelect={() => {
                    returnFocus.current = menuButton;
                    setChanging("remove");
                  }}
                >
                  {removeLabel}
                </DropdownMenuItem>
              </DropdownMenu>
            ) : (
              <Button
                ref={menuButton}
                size="sm"
                variant="danger"
                onClick={() => {
                  returnFocus.current = menuButton;
                  setChanging("remove");
                }}
              >
                {removeLabel}
              </Button>
            ))}
        </div>
        {changing && (
          <MemberChangeDialog
            member={member}
            team={team}
            self={self}
            action={changing}
            lastOwner={lastOwner}
            orgSlug={orgSlug}
            onConfirm={(replacement) => onChange(changing, replacement)}
            onClose={() => {
              setChanging(null);
            }}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              const target = returnFocus.current.current;
              if (target?.isConnected) {
                target.focus();
              } else {
                document.querySelector<HTMLElement>("[role=tabpanel]:not([hidden])")?.focus();
              }
            }}
          />
        )}
      </Cell>
    </tr>
  );
}

/**
 * Confirms demoting or removing a Team member. When they're the last Team
 * owner, it also asks who takes over, as every Team keeps one.
 */
function MemberChangeDialog({
  member,
  team,
  self,
  action,
  lastOwner,
  orgSlug,
  onConfirm,
  onClose,
  onCloseAutoFocus,
}: {
  member: TeamMember;
  team: Team;
  self: boolean;
  action: MemberChange;
  lastOwner: boolean;
  orgSlug: string;
  onConfirm: (replacement: string | undefined) => Promise<void>;
  onClose: () => void;
  onCloseAutoFocus: (event: Event) => void;
}) {
  const formId = useId();
  const [open, setOpen] = useState(true);
  const [replacement, setReplacement] = useState<AccountSummary>();
  const name = member.account.displayName;
  const confirm = useMutation({
    mutationFn: () => onConfirm(lastOwner ? replacement?.id : undefined),
    onSuccess: () => {
      setOpen(false);
    },
  });

  const verb =
    action === "demote"
      ? `Make ${name} a Team member`
      : self
        ? "Leave this Team"
        : `Remove ${name}`;
  const consequence =
    action === "demote"
      ? `${name} stays on ${team.name} as a Team member.`
      : self
        ? `You leave ${team.name}. A Team owner can add you back.`
        : `${name} leaves ${team.name}. You can add them back.`;

  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      onCloseAutoFocus={(event) => {
        onCloseAutoFocus(event);
        onClose();
      }}
      title={`${verb}?`}
      description={consequence}
      footer={
        <>
          <DialogClose>
            <Button>Cancel</Button>
          </DialogClose>
          <Button
            type="submit"
            form={formId}
            variant="danger-solid"
            disabled={lastOwner && replacement === undefined}
            loading={confirm.isPending}
          >
            {verb}
          </Button>
        </>
      }
    >
      <form
        id={formId}
        aria-label={lastOwner ? "Replacement Team owner" : verb}
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          confirm.mutate();
        }}
      >
        {lastOwner && (
          <>
            <Callout tone="warning">
              <p>
                {self ? "You’re" : `${name} is`} this Team’s only Team owner. Choose who becomes
                Team owner in {self ? "your" : "their"} place. They join the Team if they aren’t on
                it.
              </p>
            </Callout>
            <MemberPicker
              orgSlug={orgSlug}
              label="Replacement Team owner"
              exclude={new Set([member.account.id])}
              value={replacement}
              onChange={setReplacement}
            />
          </>
        )}
        <ErrorAlert error={confirm.error} />
      </form>
    </Dialog>
  );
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
        title: `Added ${a.displayName} to ${team.name}`,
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
      title={`Add a member to ${team.name}`}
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
        <MemberPicker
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

/** The danger zone: deleting the Team, once its name is typed to confirm. */
function DeleteTeamCard({ orgSlug, team }: { orgSlug: string; team: Team }) {
  const formId = useId();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const remove = useMutation({
    mutationFn: () => deleteTeam(orgSlug, team.id, typed),
    onSuccess: async () => {
      queryClient.removeQueries({ queryKey: ["orgs", orgSlug, "teams", team.id] });
      await queryClient.invalidateQueries({ queryKey: ["orgs", orgSlug, "teams"] });
      await navigate({ to: "/o/$orgSlug/teams", params: { orgSlug } });
    },
  });
  const consequence =
    "This ends every membership of the Team, releases every app registration it claims and cancels its pending Claim requests. It can’t be undone.";

  return (
    <Card region title="Delete this Team" tone="danger" className="mt-7">
      <p className="text-sm text-fg-2">{consequence}</p>
      <Dialog
        onOpenChange={(o) => {
          if (!o) {
            setTyped("");
            remove.reset();
          }
        }}
        trigger={
          <Button variant="danger" className="mt-3 border-border-strong!">
            Delete this Team…
          </Button>
        }
        title={`Delete ${team.name}?`}
        description={consequence}
        footer={
          <>
            <DialogClose>
              <Button>Cancel</Button>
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
          aria-label={`Delete ${team.name}`}
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (typed === team.name) remove.mutate();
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
    </Card>
  );
}
