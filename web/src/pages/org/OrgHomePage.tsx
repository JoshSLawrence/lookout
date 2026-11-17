import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link, type LinkProps } from "@tanstack/react-router";
import { Users } from "lucide-react";
import type { ReactNode } from "react";

import type { ClaimRequest, MembershipRequest, Team } from "../../api/client";
import {
  appRegistrationCountQuery,
  claimRequestsQuery,
  membershipRequestsQuery,
  orgQuery,
  yourTeamsQuery,
} from "../../api/queries";
import {
  Cell,
  EmptyState,
  ErrorAlert,
  PageHeader,
  Pill,
  Section,
  Skeleton,
  SkeletonRows,
  Table,
  Tooltip,
  buttonStyles,
  cx,
  linkStyles,
  pageWidth,
  type Column,
} from "../../components/ui";
import { teamRoleLabel } from "../../labels";
import { toDecideCount } from "../../requests";
import { useOrgSlug } from "./useOrgSlug";

// The Requests lists load at most this many of each kind at once.
const requestsLimit = 100;

/**
 * An Organization's overview, for every member. Your Teams: each of the
 * Account's Teams with its app registrations in numbers. Organization: how
 * many app registrations it has, how many are unmanaged or have a client
 * secret expiring soon, and the Requests waiting, each linking to the list
 * behind it. Members see their Teams first; Organization admins, whose
 * mandate is the Organization, see it first.
 */
export function OrgHomePage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const teams = useQuery(yourTeamsQuery(orgSlug));
  if (!org.data) return null;

  const isAdmin = org.data.role === "admin";
  // Whether the Account is a Team owner, once its Teams have loaded. If
  // they don't, its Requests count is its own.
  const ownsATeam = teams.data
    ? teams.data.teams.some((t) => t.myRole === "owner")
    : teams.isError
      ? false
      : undefined;
  const yourTeams = <YourTeams key="teams" orgSlug={orgSlug} isAdmin={isAdmin} teams={teams} />;
  const organization = (
    <Organization key="org" orgSlug={orgSlug} isAdmin={isAdmin} ownsATeam={ownsATeam} />
  );

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={org.data.name}
        description="What needs attention in your Teams and across this Organization’s Entra tenants. Open a count for the list behind it."
      />
      {isAdmin ? [organization, yourTeams] : [yourTeams, organization]}
    </main>
  );
}

/** A count that may still be loading, or have failed. */
function CountValue({
  count,
  failed,
  skeleton,
}: {
  count: number | string | undefined;
  failed: boolean;
  /** The placeholder's size. */
  skeleton: string;
}) {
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
        <Skeleton className={skeleton} />
      </span>
      <span className="sr-only">Loading…</span>
    </>
  );
}

// --- Your Teams -------------------------------------------------------------

/**
 * The Account's Teams, up to the first ten by name, each with its claimed
 * app registrations in numbers, as the Team page's At a glance counts them.
 * For the Teams it may decide for, how many people are asking to join.
 */
function YourTeams({
  orgSlug,
  isAdmin,
  teams,
}: {
  orgSlug: string;
  isAdmin: boolean;
  teams: UseQueryResult<{ teams: Team[]; total: number }>;
}) {
  // Team owners decide their Teams' Membership requests, and Organization
  // admins every Team's.
  const decides = (team: Team) => isAdmin || team.myRole === "owner";
  const showToDecide = (teams.data?.teams ?? []).some(decides);
  const memberships = useQuery(membershipRequestsQuery(orgSlug, "pending"));

  const head: Column[] = [
    "Team",
    "Your role",
    { label: "App registrations", kind: "num" },
    { label: "Expiring within 30 days", kind: "num" },
    { label: "Unmanaged client secrets", kind: "num" },
    ...(showToDecide ? [{ label: "To decide", kind: "num" as const }] : []),
  ];

  let body: ReactNode;
  if (teams.data === undefined) {
    body = !teams.isError && (
      <>
        <p className="sr-only">Loading your Teams…</p>
        <Table head={head}>
          <SkeletonRows columns={head.length} />
        </Table>
      </>
    );
  } else if (teams.data.teams.length === 0) {
    body = (
      <EmptyState
        icon={Users}
        title="You’re not on a Team yet"
        action={
          <Link
            to="/o/$orgSlug/teams"
            params={{ orgSlug }}
            search={{ mine: false }}
            className={buttonStyles("primary", "sm")}
          >
            Browse Teams
          </Link>
        }
      >
        Ask to join one, or create your own. Team members get the expiry emails for the app
        registrations their Team claims.
      </EmptyState>
    );
  } else {
    body = (
      <>
        <Table head={head}>
          {teams.data.teams.map((team) => (
            <YourTeamRow
              key={team.id}
              orgSlug={orgSlug}
              team={team}
              toDecide={
                !showToDecide
                  ? undefined
                  : decides(team)
                    ? { requests: memberships.data, failed: memberships.isError }
                    : null
              }
            />
          ))}
        </Table>
        {teams.data.total > teams.data.teams.length && (
          <p className="mt-2.5 text-sm">
            <Link
              to="/o/$orgSlug/teams"
              params={{ orgSlug }}
              search={{ mine: true }}
              className={cx("font-medium", linkStyles)}
            >
              See all your Teams
            </Link>
          </p>
        )}
      </>
    );
  }

  return (
    <Section title="Your Teams" className="first-of-type:mt-0">
      <ErrorAlert error={teams.error} />
      {body}
    </Section>
  );
}

/**
 * One of the Account's Teams in numbers. Its counts load one by one, and
 * one that fails says so in its own cell.
 */
function YourTeamRow({
  orgSlug,
  team,
  toDecide,
}: {
  orgSlug: string;
  team: Team;
  /**
   * The pending Membership requests to count those for this Team in;
   * null when the Account doesn't decide for it; undefined for no column.
   */
  toDecide: { requests: MembershipRequest[] | undefined; failed: boolean } | null | undefined;
}) {
  // The same counts, and so the same queries, as the Team page's At a glance.
  const claimed = useQuery(appRegistrationCountQuery(orgSlug, { teamId: team.id }));
  const expiring = useQuery(
    appRegistrationCountQuery(orgSlug, { teamId: team.id, expiringWithinDays: 30 }),
  );
  const unmanaged = useQuery(
    appRegistrationCountQuery(orgSlug, { teamId: team.id, hasUnmanagedClientSecrets: true }),
  );
  const cellSkeleton = "h-3.5 w-6";

  return (
    <tr>
      <Cell className="whitespace-nowrap">
        {/* A long name stays on one line, cut short, with the whole of it
            in the tooltip and, as the link's text, its accessible name. */}
        <Tooltip content={team.name}>
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: team.id }}
            className="block max-w-48 truncate font-medium text-fg hover:text-link hover:underline"
          >
            {team.name}
          </Link>
        </Tooltip>
      </Cell>
      <Cell>
        {team.myRole && (
          <Pill tone={team.myRole === "owner" ? "accent" : "neutral"}>
            {teamRoleLabel[team.myRole]}
          </Pill>
        )}
      </Cell>
      <Cell num>
        <CountValue count={claimed.data} failed={claimed.isError} skeleton={cellSkeleton} />
      </Cell>
      <Cell num>
        {expiring.data !== undefined && expiring.data > 0 ? (
          <Pill tone="warning" dot>
            {expiring.data.toLocaleString()}
          </Pill>
        ) : (
          <CountValue count={expiring.data} failed={expiring.isError} skeleton={cellSkeleton} />
        )}
      </Cell>
      <Cell num>
        <CountValue count={unmanaged.data} failed={unmanaged.isError} skeleton={cellSkeleton} />
      </Cell>
      {toDecide !== undefined && (
        <Cell num>
          {toDecide === null ? (
            <span className="text-fg-3">—</span>
          ) : (
            <ToDecide orgSlug={orgSlug} team={team} {...toDecide} />
          )}
        </Cell>
      )}
    </tr>
  );
}

/** How many people are asking to join the Team, linking to their Membership requests. */
function ToDecide({
  orgSlug,
  team,
  requests,
  failed,
}: {
  orgSlug: string;
  team: Team;
  requests: MembershipRequest[] | undefined;
  failed: boolean;
}) {
  const count = requests?.filter((r) => r.team.id === team.id && r.canDecide).length;
  // The list stops at requestsLimit, so past it there may be more, as the
  // Requests card says too.
  const truncated = (requests?.length ?? 0) >= requestsLimit;
  if (count === undefined || (count === 0 && !truncated)) {
    return <CountValue count={count} failed={failed} skeleton="h-3.5 w-6" />;
  }
  const shown = `${count.toLocaleString()}${truncated ? "+" : ""}`;
  return (
    <Link
      to="/o/$orgSlug/requests"
      params={{ orgSlug }}
      search={{ tab: "decide", kind: "membership", teamId: team.id }}
      className={cx("font-medium", linkStyles)}
      // Out of the table, such as in a list of links, the number alone
      // says nothing. The name starts with it, as it shows.
      aria-label={`${shown} to decide for ${team.name}`}
    >
      {shown}
    </Link>
  );
}

// --- Organization -----------------------------------------------------------

/**
 * The Organization in four counts, each linking to the list behind it. Any
 * member may browse the master list, so these are the numbers it shows them.
 */
function Organization({
  orgSlug,
  isAdmin,
  ownsATeam,
}: {
  orgSlug: string;
  isAdmin: boolean;
  /** Whether the Account is a Team owner, or undefined until that's known. */
  ownsATeam: boolean | undefined;
}) {
  const all = useQuery(appRegistrationCountQuery(orgSlug, {}));
  const unmanaged = useQuery(appRegistrationCountQuery(orgSlug, { managed: false }));
  const expiring = useQuery(appRegistrationCountQuery(orgSlug, { expiringWithinDays: 30 }));
  const error = [all, unmanaged, expiring].find((q) => q.isError)?.error ?? null;

  return (
    <Section title="Organization" className="first-of-type:mt-0">
      <ul className="grid grid-cols-2 gap-3 min-[1180px]:grid-cols-4">
        <Count
          label="App registrations"
          detail="In every Entra tenant"
          count={all.data}
          failed={all.isError}
          link={{ to: "/o/$orgSlug/app-registrations", params: { orgSlug } }}
        />
        <Count
          label="Unmanaged"
          detail="No Team has claimed them"
          count={unmanaged.data}
          failed={unmanaged.isError}
          link={{
            to: "/o/$orgSlug/app-registrations",
            params: { orgSlug },
            search: { managed: false },
          }}
        />
        <Count
          label="Expiring within 30 days"
          detail="A client secret expires soon"
          count={expiring.data}
          failed={expiring.isError}
          link={{
            to: "/o/$orgSlug/app-registrations",
            params: { orgSlug },
            search: { expiringWithinDays: 30, sort: "nextExpiry" },
          }}
        />
        <RequestsCount orgSlug={orgSlug} isAdmin={isAdmin} ownsATeam={ownsATeam} />
      </ul>
      <ErrorAlert error={error} />
    </Section>
  );
}

/**
 * Requests, for everyone. For an Account that decides something, as an
 * Organization admin or a Team owner, the pending Requests it may decide;
 * for anyone else, its own pending Requests. The server says which are
 * which; these are the lists the sidebar's count loads.
 */
function RequestsCount({
  orgSlug,
  isAdmin,
  ownsATeam,
}: {
  orgSlug: string;
  isAdmin: boolean;
  ownsATeam: boolean | undefined;
}) {
  const claims = useQuery(claimRequestsQuery(orgSlug, "pending"));
  const memberships = useQuery(membershipRequestsQuery(orgSlug, "pending"));
  const failed = claims.isError || memberships.isError;
  const loaded = claims.data !== undefined && memberships.data !== undefined;

  const toDecide = toDecideCount(claims.data, memberships.data);
  // Whether it decides anything: an Organization admin, an owner of one of
  // its Teams (of the ten the Overview lists), or anyone the server lets
  // decide a pending Request.
  const decider = isAdmin || toDecide > 0 || ownsATeam;
  const truncated =
    (claims.data?.length ?? 0) >= requestsLimit || (memberships.data?.length ?? 0) >= requestsLimit;
  const show = (n: number) => (truncated ? `${n.toLocaleString()}+` : n);
  const link: LinkProps = { to: "/o/$orgSlug/requests", params: { orgSlug } };

  if (decider === true) {
    return (
      <Count
        label="Requests to decide"
        detail="Waiting for your decision"
        count={loaded ? show(toDecide) : undefined}
        failed={failed}
        link={link}
      />
    );
  }
  const yours = (rs: readonly ClaimRequest[] | readonly MembershipRequest[] | undefined) =>
    (rs ?? []).filter((r) => r.canCancel).length;
  const yourCount = yours(claims.data) + yours(memberships.data);
  // Until its Teams load, it's not yet known which the count is.
  if (decider === undefined && !failed) {
    return <Count label="Requests" detail="" count={undefined} failed={false} link={link} />;
  }
  return (
    <Count
      label="Your pending requests"
      detail={loaded && yourCount === 0 ? "None waiting for a decision" : "Waiting for a decision"}
      count={loaded ? show(yourCount) : undefined}
      failed={failed}
      link={{ ...link, search: { tab: "yours" } }}
    />
  );
}

/** One count on the overview, linking to its list. */
function Count({
  label,
  detail,
  count,
  failed,
  link,
}: {
  label: string;
  detail: ReactNode;
  count: number | string | undefined;
  failed: boolean;
  link: LinkProps;
}) {
  return (
    <li>
      <Link
        {...link}
        className={cx(
          "block h-full rounded-lg border border-border bg-surface p-4 shadow-sm",
          "transition-colors duration-[120ms] ease-out hover:border-border-strong hover:bg-surface-2",
        )}
      >
        <span className="block text-xs font-medium text-fg-3">{label}</span>
        <span className="mt-1 block h-8 text-[28px] leading-8 font-semibold tracking-[-0.01em] text-fg tabular-nums">
          <CountValue count={count} failed={failed} skeleton="mt-1.5 h-6 w-12" />
        </span>
        <span className="mt-1 block min-h-4 text-xs text-fg-2">{detail}</span>
      </Link>
    </li>
  );
}
