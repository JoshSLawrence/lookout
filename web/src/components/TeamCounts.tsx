import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";

import type { AppRegistrationSummary } from "../api/client";
import { expiringWithinDays } from "../api/queries";
import { counted } from "../labels";
import { formatShare, severity, severityWord } from "../severity";
import { SeverityCount, Skeleton, cx, dataLinkStyles, pillLinkStyles } from "./ui";

// A Team's expired and expiring client secrets, as Your Teams on the
// Overview and the Team page's At a glance show them, each linking to the
// master list of the app registrations they're on.

// The labels of the expired and expiring client secrets, on the Overview's
// cards too. Both are unmanaged only: Lookout rotates the others itself.
export const expiredLabel = "Expired, unmanaged";
export const expiringLabel = `Expiring in ${String(expiringWithinDays)} days, unmanaged`;

/** A count that may still be loading, or have failed. */
export function CountValue({
  count,
  failed,
  skeleton = "h-3.5 w-6",
}: {
  count: number | string | undefined;
  failed: boolean;
  /** The placeholder's size. */
  skeleton?: string;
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

/**
 * A Team's count that links to the master list behind it. Its name is its
 * text, which says in words what the Pill shows. It's relative, so that
 * text, positioned out of view, stays inside a table that scrolls rather
 * than widening the page.
 */
function CountLink({ link, children }: { link: LinkProps; children: ReactNode }) {
  return (
    <Link {...link} className={pillLinkStyles}>
      {children}
    </Link>
  );
}

/** " in Payments", where the row around a count doesn't name its Team. */
function inTeam(teamName: string | undefined): string {
  return teamName ? ` in ${teamName}` : "";
}

/**
 * A Team's expired client secrets, toned by their share of all its client
 * secrets, linking to the app registrations they're on. In names the Team
 * where the row around it doesn't, such as in a table.
 */
export function ExpiredCount({
  orgSlug,
  teamId,
  in: teamName,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  in?: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const { expiredUnmanaged: n, total } = summary.clientSecrets;
  const level = severity(n, total);
  if (n === 0 || level === undefined) return <>{n.toLocaleString()}</>;
  const share = formatShare(n, total);
  const apps = counted(summary.appRegistrations.withExpiredUnmanaged, "app registration");
  return (
    <CountLink
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, hasExpiredUnmanagedClientSecrets: true },
      }}
    >
      <SeverityCount
        count={n}
        severity={level}
        share={share}
        spoken={[
          `${counted(n, "expired unmanaged client secret")}${inTeam(teamName)}`,
          `${share} of ${total.toLocaleString()}`,
          severityWord[level].toLowerCase(),
          `on ${apps}`,
        ].join(", ")}
      />
    </CountLink>
  );
}

/**
 * A Team's unmanaged client secrets expiring within expiringWithinDays,
 * toned by their share of its active client secrets, linking to the app
 * registrations they're on, soonest first.
 */
export function ExpiringCount({
  orgSlug,
  teamId,
  in: teamName,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  in?: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const { expiringUnmanaged: n, active } = summary.clientSecrets;
  const level = severity(n, active);
  if (n === 0 || level === undefined) return <>{n.toLocaleString()}</>;
  const share = formatShare(n, active);
  const apps = counted(summary.appRegistrations.withExpiringUnmanaged, "app registration");
  return (
    <CountLink
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, unmanagedExpiringWithinDays: expiringWithinDays, sort: "nextExpiry" },
      }}
    >
      <SeverityCount
        count={n}
        severity={level}
        share={share}
        spoken={[
          `${counted(n, "unmanaged client secret")} expiring within ${String(expiringWithinDays)} days${inTeam(teamName)}`,
          `${share} of ${active.toLocaleString()} active`,
          severityWord[level].toLowerCase(),
          `on ${apps}`,
        ].join(", ")}
      />
    </CountLink>
  );
}

/**
 * A Team's Rotation bindings due to rotate within expiringWithinDays, or
 * overdue, linking to the app registrations they're on. Lookout rotates
 * them itself, so it's never coloured.
 */
export function RotatingCount({
  orgSlug,
  teamId,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const n = summary.rotationBindings.rotating;
  if (n === 0) return <>0</>;
  return (
    <PlainCountLink
      count={n}
      spoken={`${counted(n, "Rotation binding")} rotating within ${String(expiringWithinDays)} days, on ${counted(summary.appRegistrations.withRotating, "app registration")}`}
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, rotatingWithinDays: expiringWithinDays },
      }}
    />
  );
}

/**
 * A Team's Partially managed app registrations, linking to them: claimed,
 * with a working client secret that no Rotation binding has. Coverage, so
 * never coloured.
 */
export function PartiallyManagedCount({
  orgSlug,
  teamId,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const n = summary.appRegistrations.partiallyManaged;
  if (n === 0) return <>0</>;
  return (
    <PlainCountLink
      count={n}
      spoken={`${counted(n, "app registration")} Partially managed, of ${summary.appRegistrations.total.toLocaleString()} claimed`}
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, management: ["partially_managed"] },
      }}
    />
  );
}

/**
 * A Team's exempt client secrets that still work, linking to the app
 * registrations they're on. Coverage, so never coloured.
 */
export function ExemptCount({
  orgSlug,
  teamId,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const n = summary.clientSecrets.exemptActive;
  if (n === 0) return <>0</>;
  return (
    <PlainCountLink
      count={n}
      spoken={counted(n, "exempt client secret")}
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, hasExemptClientSecrets: true },
      }}
    />
  );
}

/**
 * A Team's superseded client secrets that still work, linking to the app
 * registrations they're on. Lookout can't see whether anything still uses
 * one, so it's never coloured.
 */
export function SupersededCount({
  orgSlug,
  teamId,
  summary,
  failed,
}: {
  orgSlug: string;
  teamId: string;
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const n = summary.clientSecrets.superseded;
  if (n === 0) return <>0</>;
  return (
    <PlainCountLink
      count={n}
      spoken={`${counted(n, "superseded client secret")} still working, on ${counted(summary.appRegistrations.withSuperseded, "app registration")}`}
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, hasSupersededClientSecrets: true },
      }}
    />
  );
}

/** An uncoloured count that links to the master list behind it. */
function PlainCountLink({
  count,
  spoken,
  link,
}: {
  count: number;
  /** What a screen reader says in its place. */
  spoken: string;
  link: LinkProps;
}) {
  return (
    <Link {...link} className={cx("relative font-semibold", dataLinkStyles)}>
      <span aria-hidden>{count.toLocaleString()}</span>
      <span className="sr-only">{spoken}</span>
    </Link>
  );
}

/**
 * A Team's active client secrets that no Rotation binding manages, and
 * their share of all its active ones: coverage, so never coloured.
 */
export function UnmanagedCount({
  summary,
  failed,
}: {
  summary: AppRegistrationSummary | undefined;
  failed: boolean;
}) {
  if (!summary) return <CountValue count={undefined} failed={failed} />;
  const { unmanagedActive: n, active } = summary.clientSecrets;
  if (n === 0) return <>0</>;
  return (
    <>
      {n.toLocaleString()}
      <span className="font-normal text-fg-2">
        <span aria-hidden> · </span>
        <span className="sr-only">, </span>
        {formatShare(n, active)}
        <span className="sr-only"> of {active.toLocaleString()} active</span>
      </span>
    </>
  );
}
