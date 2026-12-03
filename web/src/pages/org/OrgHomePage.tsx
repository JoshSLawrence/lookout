import { useQuery, type UseQueryResult } from "@tanstack/react-query";
import { Link, type LinkProps } from "@tanstack/react-router";
import { Users } from "lucide-react";
import { Fragment, useRef, type ReactNode } from "react";

import type {
  AppRegistrationSummary,
  ConnectionAttention,
  ConnectionCounts,
  Team,
} from "../../api/client";
import {
  appRegistrationSummaryQuery,
  expiringWithinDays,
  yourTeamsQuery,
  requestCountsQuery,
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
  ListBody,
  Name,
  PageHeader,
  Section,
  Skeleton,
  StatCard,
  StatCardGrid,
  Table,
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
import { formatShare, severity, severityWord, type Severity } from "../../severity";
import { useWidth } from "../../useWidth";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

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
  const org = useOrg();
  const teams = useQuery(yourTeamsQuery(orgSlug));
  const isAdmin = org.role === "admin";
  // One call counts both Organization sections and, for an Organization
  // admin, what stops the connections.
  const summary = useQuery(appRegistrationSummaryQuery(orgSlug, { includeConnections: isAdmin }));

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
        title={org.name}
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
  const counts = useQuery(requestCountsQuery(orgSlug));
  const failed = counts.isError;
  const loaded = counts.data !== undefined;

  const toDecide = counts.data?.toDecide ?? 0;
  // Whether it decides anything: an Organization admin, an owner of one of
  // its Teams (of the ten the Overview lists), or anyone the server lets
  // decide a pending Request.
  const decider = isAdmin || toDecide > 0 || ownsATeam;
  const show = (n: number) => n.toLocaleString();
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
  const yourCount = counts.data?.yours ?? 0;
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
 * Under 800px of the table's own width, each Team is a block: its name, a
 * line of your role and its app registrations, then its counts with their
 * labels, so the table never scrolls sideways (direction.md §3, Tables).
 * Not 640px, as elsewhere: with To decide, the full table needs about 725px
 * with three-digit counts (the Team's 192px, each numeric column's two-line
 * heading, and their padding), and 752px, its border included, with
 * five-digit counts in every column. So between 640px and that, as in a
 * 960px window beside the sidebar, it scrolled and hid To decide. 800px
 * leaves room for a few pixels more of a Pill or a column, or six-digit
 * counts (ui-review-at-scale.md, As built: slice 6).
 */
const COMPACT_WIDTH = 800;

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
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  // Unmeasured, such as before the first layout, assume room for all.
  const compact = width !== 0 && width < COMPACT_WIDTH;

  // The Team's column takes the spare width; the numeric headings wrap to
  // two lines rather than widening the table (Table).
  const head: Column[] = compact
    ? ["Team"]
    : [
        { label: "Team", className: "w-full" },
        { label: "App registrations", kind: "num" },
        { label: expiredLabel, kind: "num" },
        { label: expiringLabel, kind: "num" },
        { label: "Unmanaged client secrets", kind: "num" },
        ...(showToDecide ? [{ label: "To decide", kind: "num" as const }] : []),
      ];

  return (
    <Section title="Your Teams" className="first-of-type:mt-0">
      <ErrorAlert error={teams.error} />
      <div ref={root}>
        <ListBody
          rows={teams.data?.teams}
          failed={teams.isError}
          head={head}
          label="Your Teams"
          loading="Loading your Teams…"
          empty={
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
          }
        >
          {(rows) => (
            <>
              <Table head={head} label="Your Teams">
                {rows.map((team) => (
                  <YourTeamRow
                    key={team.id}
                    orgSlug={orgSlug}
                    team={team}
                    toDecide={showToDecide ? decides(team) : undefined}
                    compact={compact}
                  />
                ))}
              </Table>
              {(teams.data?.total ?? 0) > rows.length && (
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
          )}
        </ListBody>
      </div>
    </Section>
  );
}

/**
 * One of the Account's Teams in numbers, from one count of the Team's. If
 * it fails, its cells say so, and the rest of the table still shows.
 * Compact, it's a block: the name, a line of your role and its app
 * registrations, then each count under its label.
 */
function YourTeamRow({
  orgSlug,
  team,
  toDecide,
  compact,
}: {
  orgSlug: string;
  team: Team;
  /**
   * Whether the Account decides who joins this Team, when the column
   * counts how many ask; undefined for no column.
   */
  toDecide: boolean | undefined;
  compact: boolean;
}) {
  // The same counts, and so the same query, as the Team page's At a glance.
  const summary = useQuery(appRegistrationSummaryQuery(orgSlug, { teamId: team.id }));
  const s = summary.data;
  const failed = summary.isError;
  const role = team.myRole && teamRoleLabel[team.myRole];
  const expired = (
    <ExpiredCount orgSlug={orgSlug} teamId={team.id} in={team.name} summary={s} failed={failed} />
  );
  const expiring = (
    <ExpiringCount orgSlug={orgSlug} teamId={team.id} in={team.name} summary={s} failed={failed} />
  );
  const unmanaged = <UnmanagedCount summary={s} failed={failed} />;

  if (compact) {
    // To decide only where the Account decides, as a member's would be a dash.
    const counts: [string, ReactNode][] = [
      [expiredLabel, expired],
      [expiringLabel, expiring],
      ["Unmanaged client secrets", unmanaged],
    ];
    if (toDecide) counts.push(["To decide", <ToDecide orgSlug={orgSlug} team={team} />]);
    return (
      <tr>
        <Cell className="w-full max-w-0">
          <TeamName orgSlug={orgSlug} team={team} />
          <span className="block text-xs text-fg-3">
            {role && <>{role} · </>}
            <AppRegistrationsCount summary={s} failed={failed} />
          </span>
          <dl className="mt-2 grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1 text-[13px]">
            {counts.map(([label, count]) => (
              <Fragment key={label}>
                <dt className="text-fg-2">{label}</dt>
                <dd className="m-0 text-right whitespace-nowrap tabular-nums">{count}</dd>
              </Fragment>
            ))}
          </dl>
        </Cell>
      </tr>
    );
  }

  return (
    <tr>
      <Cell>
        <TeamName orgSlug={orgSlug} team={team} />
        {role && <span className="block text-xs text-fg-3">{role}</span>}
      </Cell>
      <Cell num>
        <CountValue count={s?.appRegistrations.total} failed={failed} />
      </Cell>
      <Cell num>{expired}</Cell>
      <Cell num>{expiring}</Cell>
      <Cell num>{unmanaged}</Cell>
      {toDecide !== undefined && (
        <Cell num>
          {toDecide ? (
            <ToDecide orgSlug={orgSlug} team={team} />
          ) : (
            <span className="text-fg-3">—</span>
          )}
        </Cell>
      )}
    </tr>
  );
}

/** A Team's name, a link to its page, at most two lines (direction.md §3, Names). */
function TeamName({ orgSlug, team }: { orgSlug: string; team: Team }) {
  return (
    // At least as wide as the one line it had, so the table can't squeeze
    // it to a few characters, and breaking anywhere, so a name with no
    // spaces can't widen the table.
    <Name className="min-w-48" anywhere>
      <Link
        to="/o/$orgSlug/teams/$teamId"
        params={{ orgSlug, teamId: team.id }}
        className={cx("font-medium", dataLinkStyles)}
      >
        {team.name}
      </Link>
    </Name>
  );
}

/**
 * "420 app registrations", for the line under a Team's name in its block.
 * While it loads, a placeholder, which a screen reader hears as "Counting
 * app registrations"; if it failed, a dash, heard as "Couldn’t count its
 * app registrations". So the line reads as words in each.
 */
function AppRegistrationsCount({
  summary,
  failed,
}: {
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (summary) return <>{counted(summary.appRegistrations.total, "app registration")}</>;
  if (failed) {
    return (
      <>
        <span aria-hidden>– app registrations</span>
        <span className="sr-only">Couldn’t count its app registrations</span>
      </>
    );
  }
  return (
    <>
      <span className="sr-only">Counting </span>
      <span className="inline-flex align-middle">
        <Skeleton className="h-3 w-6" />
      </span>{" "}
      app registrations
    </>
  );
}

/** How many people are asking to join the Team, linking to their Membership requests. */
function ToDecide({ orgSlug, team }: { orgSlug: string; team: Team }) {
  const counts = useQuery(requestCountsQuery(orgSlug, { kind: "membership", teamId: team.id }));
  const count = counts.data?.toDecide;
  if (count === undefined || count === 0) {
    return <CountValue count={count} failed={counts.isError} />;
  }
  const shown = count.toLocaleString();
  return (
    <Link
      to="/o/$orgSlug/requests"
      params={{ orgSlug }}
      search={{ kind: "membership", teamId: team.id }}
      className={cx("font-medium", dataLinkStyles)}
      // Out of the table, such as in a list of links, the number alone
      // says nothing. The name starts with it, as it shows.
      aria-label={`${shown} to decide for ${team.name}`}
    >
      {shown}
    </Link>
  );
}
