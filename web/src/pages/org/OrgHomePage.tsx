import { useQuery } from "@tanstack/react-query";
import { Link, type LinkProps } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { appRegistrationCountQuery, claimRequestsQuery, orgQuery } from "../../api/queries";
import { ErrorAlert, PageHeader, Skeleton, cx, pageWidth } from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

// The claim requests list loads at most this many at once.
const claimRequestsLimit = 100;

/**
 * An Organization's overview: how many app registrations it has, how many
 * are unmanaged or have a client secret expiring soon, and how many Claim
 * requests wait for a decision, each linking to the list behind it.
 */
export function OrgHomePage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  const all = useQuery(appRegistrationCountQuery(orgSlug, {}));
  const unmanaged = useQuery(appRegistrationCountQuery(orgSlug, { managed: false }));
  const expiring = useQuery(appRegistrationCountQuery(orgSlug, { expiringWithinDays: 30 }));
  const pending = useQuery(claimRequestsQuery(orgSlug, "pending"));
  if (!org.data) return null;

  const isAdmin = org.data.role === "admin";
  const pendingCount =
    pending.data === undefined
      ? undefined
      : pending.data.length >= claimRequestsLimit
        ? `${claimRequestsLimit.toLocaleString()}+`
        : pending.data.length;
  const error = [all, unmanaged, expiring, pending].find((q) => q.isError)?.error ?? null;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title={org.data.name}
        description="What needs attention in this Organization’s Entra tenants. Open a count for the list behind it."
      />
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
        <Count
          label="Pending Claim requests"
          detail={isAdmin ? "Waiting for your decision" : "Your Teams’ requests, waiting"}
          count={pendingCount}
          failed={pending.isError}
          // Only Organization admins have the Requests page.
          link={isAdmin ? { to: "/o/$orgSlug/requests", params: { orgSlug } } : undefined}
        />
      </ul>
      <ErrorAlert error={error} />
    </main>
  );
}

/** One count on the overview, linking to its list when there is one. */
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
  link?: LinkProps;
}) {
  const body = (
    <>
      <span className="block text-xs font-medium text-fg-3">{label}</span>
      <span className="mt-1 block h-8 text-[28px] leading-8 font-semibold tracking-[-0.01em] text-fg tabular-nums">
        {count !== undefined ? (
          count.toLocaleString()
        ) : failed ? (
          <>
            <span aria-hidden>–</span>
            <span className="sr-only">Couldn’t count them</span>
          </>
        ) : (
          <>
            <Skeleton className="mt-1.5 h-6 w-12" />
            <span className="sr-only">Loading…</span>
          </>
        )}
      </span>
      <span className="mt-1 block text-xs text-fg-2">{detail}</span>
    </>
  );
  const card = "block h-full rounded-lg border border-border bg-surface p-4 shadow-sm";
  return (
    <li>
      {link ? (
        <Link
          {...link}
          className={cx(
            card,
            "transition-colors duration-[120ms] ease-out hover:border-border-strong hover:bg-surface-2",
          )}
        >
          {body}
        </Link>
      ) : (
        <div className={card}>{body}</div>
      )}
    </li>
  );
}
