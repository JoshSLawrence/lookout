import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link, type LinkProps } from "@tanstack/react-router";
import { Users } from "lucide-react";
import { type ReactNode } from "react";

import type {
  AppRegistrationSummary,
  ClaimRequest,
  ConnectionAttention,
  ConnectionCounts,
  MembershipRequest,
  Team,
} from "../../api/client";
import {
  appRegistrationSummaryQuery,
  claimRequestsQuery,
  expiringWithinDays,
  membershipRequestsQuery,
  orgQuery,
  yourTeamsQuery,
} from "../../api/queries";
import {
  CountValue,
  ExpiredCount,
  ExpiringCount,
  UnmanagedCount,
  expiredLabel,
  expiringLabel,
} from "../../components/TeamCounts";
import {
  Callout,
  Cell,
  EmptyState,
  ErrorAlert,
  PageHeader,
  Pill,
  Section,
  SkeletonRows,
  StatCard,
  StatCardGrid,
  Table,
  Tooltip,
  buttonStyles,
  cx,
  dataLinkStyles,
  linkStyles,
  pageWidth,
  type Column,
  type StatCardTone,
} from "../../components/ui";
import { connectionList, connectionPage } from "../../connectionPages";
import { counted, teamRoleLabel } from "../../labels";
import { toDecideCount } from "../../requests";
import { formatShare, severity, severityWord, type Severity } from "../../severity";
import { useOrgSlug } from "./useOrgSlug";

// The Requests lists load at most this many of each kind at once.
const requestsLimit = 100;

type Summary = UseQueryResult<AppRegistrationSummary>;

/**
 * An Organization's overview, for every member. Needs attention: what to
 * act on now, as the Digest counts it, each coloured by its share of the
 * total. Organization: how far Lookout manages it, and the Requests
 * waiting. Your Teams: each of the Account's Teams in numbers. Every count
 * links to the list behind it. Members see their Teams first; Organization
 * admins, whose mandate is the Organization, see it first.
 */
export function OrgHomePage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const teams = useQuery(yourTeamsQuery(orgSlug));
  // OrgLayout shows this page only once the Organization has loaded.
  const isAdmin = org.data?.role === "admin";
  // One call counts both Organization sections and, for an Organization
  // admin, what stops the connections.
  const summary = useQuery({
    ...appRegistrationSummaryQuery(orgSlug, { includeConnections: isAdmin }),
    enabled: org.data !== undefined,
  });
  if (!org.data) return null;

  // Whether the Account is a Team owner, once its Teams have loaded. If
  // they don't, its Requests count is its own.
  const ownsATeam = teams.data
    ? teams.data.teams.some((t) => t.myRole === "owner")
    : teams.isError
      ? false
      : undefined;
  const yourTeams = <YourTeams key="teams" orgSlug={orgSlug} isAdmin={isAdmin} teams={teams} />;
  const attention = <NeedsAttention key="attention" orgSlug={orgSlug} summary={summary} />;
  const organization = (
    <Organization
      key="org"
      orgSlug={orgSlug}
      isAdmin={isAdmin}
      ownsATeam={ownsATeam}
      summary={summary}
    />
  );

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={org.data.name}
        description="What needs attention in your Teams and across this Organization’s Entra tenants. Open a count for the list behind it."
      />
      {isAdmin && <ConnectionsCallout orgSlug={orgSlug} connections={summary.data?.connections} />}
      {isAdmin ? [attention, organization, yourTeams] : [yourTeams, attention, organization]}
    </main>
  );
}

// --- Connection problems ----------------------------------------------------

/**
 * What stops a connection, in a sentence, naming it: an Entra connection by
 * its Entra tenant's display name, or its tenant ID if that's empty, and a Key
 * Vault connection, or a Registered vault, by its own.
 */
function problemSentence(attention: ConnectionAttention): string {
  const { connection, name, tenantId, problem } = attention;
  const tenant = name || tenantId;
  const it =
    connection === "mail"
      ? "the Mail connection"
      : connection === "key_vault"
        ? `the Key Vault connection ${name}`
        : tenant
          ? `the Entra connection of ${tenant}`
          : "an Entra connection";
  const It = it.charAt(0).toUpperCase() + it.slice(1);
  switch (problem) {
    case "sync_failed":
      return `${It} can’t sync, so its numbers below may be out of date.`;
    case "write_insufficient":
      return `${It} hasn’t been granted Application.Read.All or Application.ReadWrite.All (Write mode Insufficient), so Lookout can’t sync it.`;
    case "client_secret_unreadable":
      return `Lookout can’t read the client secret of ${it}, so it doesn’t work.`;
    case "self_rotation_failing":
      return `Self-rotation of ${it} is failing.`;
    case "client_secret_expired":
      return `The client secret of ${it} has expired, so it doesn’t work.`;
    case "check_failing":
      return connection === "vault"
        ? vaultSentence(attention)
        : connection === "entra"
          ? entraTokenSentence(attention, it)
          : connectionSentence(attention);
  }
}

/** Why a Registered vault's checks are failing. */
function vaultSentence({ name, checkProblem }: ConnectionAttention): string {
  const it = `the Registered vault ${name}`;
  switch (checkProblem) {
    case "unreachable":
      return `Lookout can’t reach ${it}: check DNS and the private endpoint, or the vault was deleted.`;
    case "firewall":
      return `The firewall of ${it} blocks Lookout.`;
    case "forbidden":
      return `The connection Lookout reaches ${it} with lacks permissions on it.`;
    case "wrong_tenant":
      return `The Registered vault ${name} isn’t in its connection’s Entra tenant.`;
    case "connection":
      return `The connection Lookout reaches ${it} with gets no Key Vault token.`;
    default:
      return `Lookout’s checks of ${it} are failing.`;
  }
}

/**
 * An Entra connection whose syncs work but that gets no Key Vault token, and
 * what that stops.
 */
function entraTokenSentence(
  { checkProblem, vaultCount = 0 }: ConnectionAttention,
  it: string,
): string {
  const so =
    vaultCount === 0
      ? "."
      : `, so its ${vaultCount === 1 ? "vault is" : `${counted(vaultCount, "vault")} are`} out of reach.`;
  return checkProblem === "consent_missing"
    ? `Entra gives ${it} no Key Vault token, though it syncs${so}`
    : `${it.charAt(0).toUpperCase() + it.slice(1)} gets no Key Vault token, though it syncs${so}`;
}

/** Why a Key Vault connection's checks are failing, and what that stops. */
function connectionSentence({ name, checkProblem, vaultCount = 0 }: ConnectionAttention): string {
  const it = `the Key Vault connection ${name}`;
  const so =
    vaultCount === 0
      ? "."
      : `, so its ${vaultCount === 1 ? "vault is" : `${counted(vaultCount, "vault")} are`} out of reach.`;
  switch (checkProblem) {
    case "invalid_secret":
      return `The client secret of ${it} is refused by Entra${so}`;
    case "secret_expired":
      return `The client secret of ${it} has expired${so}`;
    // Its vaults aren't out of reach, so it isn't listed for it, but they'd be
    // said to be.
    case "secret_propagating":
      return `Entra may need a few minutes to accept the new client secret of ${it} everywhere. Lookout keeps trying, with the previous one as well.`;
    case "app_not_found":
    case "tenant_not_found":
    case "consent_missing":
      return `Entra gives ${it} no Key Vault token${so}`;
    default:
      return `The Key Vault connection ${name} gets no Key Vault token${so}`;
  }
}

/**
 * How many connections and vaults with problems the Callout links to one
 * by one; the rest it links to by their lists.
 */
const linkedProblems = 3;

/** A link in the Callout, and, for an object's, its words with its kind. */
interface ProblemLink {
  link: LinkProps;
  label: string;
  /** Such as "Open the Registered vault Payments", for when two share a label. */
  qualified?: string;
}

/** What an object's name is with its kind, as the Glossary says it. */
const objectKind: Record<ConnectionAttention["connection"], string> = {
  entra: "the Entra tenant",
  key_vault: "the Key Vault connection",
  vault: "the Registered vault",
  mail: "the Mail connection",
};

/**
 * An object's link in the Callout: "Open Contoso" to its page, or the Mail
 * connection's. An Entra connection's Key Vault token isn't on its Entra
 * tenant's page, so that opens the Key Vaults page, which shows the vaults
 * it leaves out of reach.
 */
function problemLink(orgSlug: string, a: ConnectionAttention): ProblemLink {
  if (a.connection === "entra" && a.problem === "check_failing") {
    return connectionList(orgSlug, "vault");
  }
  const id =
    a.connection === "entra"
      ? a.tenantId
      : a.connection === "key_vault"
        ? a.keyVaultConnectionId
        : a.registeredVaultId;
  const link = connectionPage(orgSlug, a.connection, id);
  // Without its ID, as no API sends, its list.
  if (link === undefined) return connectionList(orgSlug, a.connection);
  if (a.connection === "mail") return { link, label: "Open the Mail connection" };
  const name = a.name || (id ?? "");
  return { link, label: `Open ${name}`, qualified: `Open ${objectKind[a.connection]} ${name}` };
}

/** Where a link goes, to tell two apart. */
function destination({ to, params }: LinkProps): string {
  return `${String(to)} ${JSON.stringify(params)}`;
}

/**
 * The links, each place once, and any two that would read the same, such as
 * a Key Vault connection and a Registered vault both called Payments, with
 * their kinds.
 */
function distinct(links: ProblemLink[]): ProblemLink[] {
  const seen = new Set<string>();
  const once = links.filter((l) => {
    const key = `${l.label} ${destination(l.link)}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  return once.map((l) =>
    l.qualified !== undefined && once.filter((o) => o.label === l.label).length > 1
      ? { ...l, label: l.qualified }
      : l,
  );
}

/**
 * For an Organization admin, what stops the Organization's Entra
 * connections, Mail connection, Key Vault connections and Registered vaults now,
 * as its Organization digest lists it
 * as danger: the longest-standing problem, how many more connections and vaults
 * have one, and a link to each one's page, in the API's order, the first
 * problem's first. Past three, the rest are linked by their lists, each
 * once; no place is linked twice, and no two links read the same. Nothing when there's no such problem, or the counts didn't load,
 * which the cards say.
 */
function ConnectionsCallout({
  orgSlug,
  connections,
}: {
  orgSlug: string;
  connections: ConnectionCounts | undefined;
}) {
  if (!connections?.first) return null;
  const { total, withProblems, vaultsWithProblems, first } = connections;
  const moreVaults = vaultsWithProblems - (first.connection === "vault" ? 1 : 0);
  const moreConnections = withProblems - 1 - moreVaults;
  const more = [
    moreConnections > 0 && counted(moreConnections, "more connection"),
    moreVaults > 0 && counted(moreVaults, "more vault"),
  ].filter((m) => m !== false);
  const objects = connections.objects ?? [first];
  const rest = [...new Set(objects.slice(linkedProblems).map((a) => a.connection))];
  const links = distinct([
    ...objects.slice(0, linkedProblems).map((a) => problemLink(orgSlug, a)),
    ...rest.map((kind) => connectionList(orgSlug, kind)),
  ]);

  return (
    <Callout
      tone="danger"
      title={`${String(withProblems)} of ${total.toLocaleString()} connections and vaults ${withProblems === 1 ? "has a problem" : "have problems"}`}
      className="mb-5"
    >
      <p>
        {problemSentence(first)}
        {more.length > 0 &&
          ` ${more.join(" and ")} ${moreConnections + moreVaults === 1 ? "has a problem" : "have problems"} too.`}
      </p>
      <p className="mt-1 flex flex-wrap gap-x-4">
        {links.map(({ link, label }) => (
          <Link key={destination(link)} {...link} className={`font-medium ${linkStyles}`}>
            {label}
          </Link>
        ))}
      </p>
    </Callout>
  );
}

/** The master list, filtered. */
function masterList(orgSlug: string, search: LinkProps["search"] = {}): LinkProps {
  return { to: "/o/$orgSlug/app-registrations", params: { orgSlug }, search };
}

// --- Needs attention --------------------------------------------------------

/**
 * ", on 97 app registrations": how many rows the list a card opens has, one
 * per app registration, when its count is of something else. Nothing while
 * the count is 0, or the app registrations aren't counted yet.
 */
function onApps(n: number, apps: number | undefined): string {
  return n > 0 && apps !== undefined ? `, on ${counted(apps, "app registration")}` : "";
}

/**
 * A Needs attention card's tone and detail line: n of total, coloured by
 * the proportion rule, and how many app registrations they're on, which is
 * what the list it opens shows, one row each. With no total, there's
 * nothing to colour.
 */
function shareOf(
  n: number,
  total: number,
  unit: string,
  apps: number,
  none: string,
): { detail: string; tone?: StatCardTone } {
  const level = severity(n, total);
  if (level === undefined) return { detail: none };
  return {
    detail: `of ${counted(total, unit)}${onApps(n, apps)}`,
    tone: {
      severity: level,
      pill: n === 0 ? severityWord.none : `${severityWord[level]} · ${formatShare(n, total)}`,
      share: n / total,
    },
  };
}

/**
 * The orphaned client secrets still in Entra: worth a look, so yellow, but
 * never red. They may be active or expired, so they're a share of neither
 * total the other cards use, and have none.
 */
function orphanedTone(s: AppRegistrationSummary): { detail: string; tone?: StatCardTone } {
  const { total, orphaned } = s.clientSecrets;
  if (total === 0) return { detail: "No client secrets yet" };
  const level: Severity = orphaned === 0 ? "none" : "some";
  return {
    detail:
      orphaned === 0
        ? "None left in Entra"
        : `on ${counted(s.appRegistrations.withOrphaned, "app registration")}`,
    tone: { severity: level, pill: severityWord[level] },
  };
}

/**
 * The Rotation bindings that need attention: red if any is Broken or
 * failing, whatever the share, as a client secret is about to stop working
 * or already has; yellow if they're only paused. The Pill says which.
 */
function bindingsTone(s: AppRegistrationSummary): { detail: string; tone?: StatCardTone } {
  const { total, broken, failing, paused } = s.rotationBindings;
  if (total === 0) return { detail: "No Rotation bindings yet" };
  const n = broken + failing + paused;
  const states = [
    broken > 0 && `${broken.toLocaleString()} Broken`,
    failing > 0 && `${failing.toLocaleString()} failing`,
    paused > 0 && `${paused.toLocaleString()} paused`,
  ].filter((state) => state !== false);
  const apps = s.appRegistrations.withBindingAttention;
  return {
    detail: `of ${counted(total, "Rotation binding")}${onApps(n, apps)}`,
    tone: {
      severity: n === 0 ? "none" : broken + failing > 0 ? "many" : "some",
      // A Pill for each state, so they wrap in a narrow card.
      pill: n === 0 ? "All active" : states,
      share: n / total,
    },
  };
}

/**
 * What to act on now, as the Digest's Needs attention counts it, each card
 * coloured by how bad it is. The expired and expiring client secrets are
 * the unmanaged ones: Lookout rotates the others itself. If the counts don't load, every card
 * shows a dash and the section says why once.
 */
function NeedsAttention({ orgSlug, summary }: { orgSlug: string; summary: Summary }) {
  const s = summary.data;
  const failed = summary.isError;
  const cs = s?.clientSecrets;
  const apps = s?.appRegistrations;
  const expired =
    cs &&
    apps &&
    shareOf(
      cs.expiredUnmanaged,
      cs.total,
      "client secret",
      apps.withExpiredUnmanaged,
      "No client secrets yet",
    );
  const expiring =
    cs &&
    apps &&
    shareOf(
      cs.expiringUnmanaged,
      cs.active,
      "active client secret",
      apps.withExpiringUnmanaged,
      "No active client secrets",
    );
  const bindings = s && bindingsTone(s);
  const orphaned = s && orphanedTone(s);

  return (
    <Section
      title="Needs attention"
      description="What someone has to act on now"
      className="first-of-type:mt-0"
    >
      <StatCardGrid>
        <StatCard
          label={expiredLabel}
          count={cs?.expiredUnmanaged}
          failed={failed}
          {...expired}
          link={masterList(orgSlug, { hasExpiredUnmanagedClientSecrets: true })}
        />
        <StatCard
          label={expiringLabel}
          count={cs?.expiringUnmanaged}
          failed={failed}
          {...expiring}
          link={masterList(orgSlug, {
            unmanagedExpiringWithinDays: expiringWithinDays,
            sort: "nextExpiry",
          })}
        />
        <StatCard
          label="Bindings needing attention"
          count={
            s && s.rotationBindings.broken + s.rotationBindings.failing + s.rotationBindings.paused
          }
          failed={failed}
          {...bindings}
          link={masterList(orgSlug, { bindingState: "attention" })}
        />
        <StatCard
          label="Orphaned client secrets"
          count={cs?.orphaned}
          failed={failed}
          {...orphaned}
          link={masterList(orgSlug, { hasOrphanedAttentionClientSecrets: true })}
        />
      </StatCardGrid>
      <ErrorAlert error={summary.error} />
    </Section>
  );
}

// --- Organization -----------------------------------------------------------

/**
 * "4 have a Rotation binding", for the managed client secrets, and ", 12
 * are exempt" for those an exemption takes out of the unmanaged count.
 */
function bound(n: number, exempt: number): string {
  const has = `${n.toLocaleString()} ${n === 1 ? "has" : "have"} a Rotation binding`;
  if (exempt === 0) return has;
  return `${has}, ${exempt.toLocaleString()} ${exempt === 1 ? "is" : "are"} exempt`;
}

/**
 * How far Lookout manages the Organization, and the Requests waiting, each
 * linking to the list behind it. Any member may browse the master list, so
 * these are the numbers it shows them. They're uncoloured: they measure
 * adoption, not something wrong today.
 */
function Organization({
  orgSlug,
  isAdmin,
  ownsATeam,
  summary,
}: {
  orgSlug: string;
  isAdmin: boolean;
  /** Whether the Account is a Team owner, or undefined until that's known. */
  ownsATeam: boolean | undefined;
  summary: Summary;
}) {
  const s = summary.data;
  const failed = summary.isError;
  const tenants = s?.entraTenants.total;
  const apps = s?.appRegistrations;
  const cs = s?.clientSecrets;

  return (
    <Section title="Organization" className="first-of-type:mt-0">
      <StatCardGrid>
        <StatCard
          label="App registrations"
          count={apps?.total}
          failed={failed}
          detail={
            tenants === undefined
              ? failed
                ? "In every Entra tenant"
                : undefined
              : tenants === 0
                ? "No Entra tenants yet"
                : `In ${counted(tenants, "Entra tenant")}`
          }
          link={masterList(orgSlug)}
        />
        <StatCard
          label="Unmanaged app registrations"
          // Managed by a Team's claim or, for Lookout's own connections, by
          // Self-rotation.
          count={apps?.unmanaged}
          failed={failed}
          detail={
            apps === undefined
              ? failed
                ? "Not claimed by a Team or run by Lookout"
                : undefined
              : apps.total === 0
                ? "No app registrations yet"
                : `of ${apps.total.toLocaleString()}. ${claimedOrRun(apps.total - apps.unmanaged, apps.partiallyManaged)}`
          }
          link={masterList(orgSlug, { managed: false })}
        />
        <StatCard
          label="Unmanaged client secrets"
          // Of the active ones alone: the expired ones have a card of their
          // own, and counting them here would hide how few are managed.
          count={cs?.unmanagedActive}
          failed={failed}
          detail={
            cs === undefined
              ? failed
                ? "No Rotation binding"
                : undefined
              : cs.active === 0
                ? "No active client secrets"
                : `of ${counted(cs.active, "active client secret")}${onApps(cs.unmanagedActive, apps?.withUnmanagedActive)}. ${bound(cs.active - cs.unmanagedActive - cs.exemptActive, cs.exemptActive)}`
          }
          link={masterList(orgSlug, { hasUnmanagedClientSecrets: true })}
        />
        <RequestsCount orgSlug={orgSlug} isAdmin={isAdmin} ownsATeam={ownsATeam} />
      </StatCardGrid>
    </Section>
  );
}

/**
 * The app registrations a Team claims or Lookout runs, and how many of them
 * are Partially managed, if any: "148 claimed by a Team or run by Lookout,
 * 107 of them Partially managed".
 */
function claimedOrRun(n: number, partiallyManaged: number): string {
  const all = `${n.toLocaleString()} claimed by a Team or run by Lookout`;
  if (partiallyManaged === 0) return all;
  return `${all}, ${partiallyManaged.toLocaleString()} of them Partially managed`;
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
      <StatCard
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
    return <StatCard label="Requests" detail="" count={undefined} failed={false} link={link} />;
  }
  return (
    <StatCard
      label="Your pending requests"
      detail={loaded && yourCount === 0 ? "None waiting for a decision" : "Waiting for a decision"}
      count={loaded ? show(yourCount) : undefined}
      failed={failed}
      link={{ ...link, search: { tab: "yours" } }}
    />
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
    { label: expiredLabel, kind: "num" },
    { label: expiringLabel, kind: "num" },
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
 * One of the Account's Teams in numbers, from one count of the Team's. If
 * it fails, its cells say so, and the rest of the table still shows.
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
  // The same counts, and so the same query, as the Team page's At a glance.
  const summary = useQuery(appRegistrationSummaryQuery(orgSlug, { teamId: team.id }));
  const s = summary.data;
  const failed = summary.isError;

  return (
    <tr>
      <Cell className="whitespace-nowrap">
        {/* A long name stays on one line, cut short, with the whole of it
            in the tooltip and, as the link's text, its accessible name. */}
        <Tooltip content={team.name}>
          <Link
            to="/o/$orgSlug/teams/$teamId"
            params={{ orgSlug, teamId: team.id }}
            className={cx("block max-w-48 truncate font-medium", dataLinkStyles)}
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
        <CountValue count={s?.appRegistrations.total} failed={failed} />
      </Cell>
      <Cell num>
        <ExpiredCount
          orgSlug={orgSlug}
          teamId={team.id}
          in={team.name}
          summary={s}
          failed={failed}
        />
      </Cell>
      <Cell num>
        <ExpiringCount
          orgSlug={orgSlug}
          teamId={team.id}
          in={team.name}
          summary={s}
          failed={failed}
        />
      </Cell>
      <Cell num>
        <UnmanagedCount summary={s} failed={failed} />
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
    return <CountValue count={count} failed={failed} />;
  }
  const shown = `${count.toLocaleString()}${truncated ? "+" : ""}`;
  return (
    <Link
      to="/o/$orgSlug/requests"
      params={{ orgSlug }}
      search={{ tab: "decide", kind: "membership", teamId: team.id }}
      className={cx("font-medium", dataLinkStyles)}
      // Out of the table, such as in a list of links, the number alone
      // says nothing. The name starts with it, as it shows.
      aria-label={`${shown} to decide for ${team.name}`}
    >
      {shown}
    </Link>
  );
}
