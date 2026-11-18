import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";

import type { AppRegistrationSummary } from "../api/client";
import { expiringWithinDays } from "../api/queries";
import { counted } from "../labels";
import { formatShare, severity, severityWord } from "../severity";
import { Pill, SeverityCount, Skeleton } from "./ui";

// A Team's expired and expiring client secrets, as Your Teams on the
// Overview and the Team page's At a glance show them, each linking to the
// master list of the app registrations they're on.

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
    <Link
      {...link}
      className="relative inline-flex rounded-pill underline-offset-2 hover:underline"
    >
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
          `${counted(n, "expired client secret")}${inTeam(teamName)}`,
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
 * soonest first, linking to the app registrations they're on.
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
  const n = summary.clientSecrets.expiringUnmanaged;
  if (n === 0) return <>0</>;
  const apps = counted(summary.appRegistrations.withExpiringUnmanaged, "app registration");
  return (
    <CountLink
      link={{
        to: "/o/$orgSlug/app-registrations",
        params: { orgSlug },
        search: { teamId, unmanagedExpiringWithinDays: expiringWithinDays, sort: "nextExpiry" },
      }}
    >
      <Pill tone="warning" dot>
        <span aria-hidden>{n.toLocaleString()}</span>
        <span className="sr-only">
          {`${counted(n, "client secret")} expiring within ${String(expiringWithinDays)} days${inTeam(teamName)}, on ${apps}`}
        </span>
      </Pill>
    </CountLink>
  );
}
