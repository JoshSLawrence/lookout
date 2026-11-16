import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import { ApiError } from "../../api/client";
import { claimRequestsQuery, orgQuery } from "../../api/queries";
import { Badge, ErrorAlert, Loading } from "../../components/ui";
import { roleLabel } from "../../labels";
import { useOrgSlug } from "./useOrgSlug";

const tab =
  "border-b-2 border-transparent pb-2 hover:text-stone-900 [&.active]:border-orange-600 [&.active]:text-stone-900";

/** The frame around an Organization's pages: its name and tabs. */
export function OrgLayout() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));

  if (org.isPending) {
    return (
      <main className="mx-auto max-w-4xl px-6 py-8">
        <Loading />
      </main>
    );
  }
  if (org.isError) {
    const notFound = org.error instanceof ApiError && org.error.status === 404;
    return (
      <main className="mx-auto max-w-4xl px-6 py-8">
        <h1 className="text-2xl font-semibold tracking-tight text-stone-900">
          {notFound ? "Organization not found" : "Couldn’t load the Organization"}
        </h1>
        <ErrorAlert error={org.error} />
      </main>
    );
  }

  const isAdmin = org.data.role === "admin";
  return (
    <div>
      <div className="border-b border-stone-200">
        <div className="mx-auto max-w-4xl px-6 pt-6">
          <div className="flex items-center gap-3">
            <h1 className="text-2xl font-semibold tracking-tight text-stone-900">
              {org.data.name}
            </h1>
            <Badge>{roleLabel[org.data.role]}</Badge>
          </div>
          <nav aria-label="Organization" className="mt-4 flex gap-6 text-sm text-stone-600">
            <Link
              to="/o/$orgSlug"
              params={{ orgSlug }}
              activeOptions={{ exact: true }}
              className={tab}
            >
              Overview
            </Link>
            <Link to="/o/$orgSlug/app-registrations" params={{ orgSlug }} className={tab}>
              App registrations
            </Link>
            <Link to="/o/$orgSlug/teams" params={{ orgSlug }} className={tab}>
              Teams
            </Link>
            <Link to="/o/$orgSlug/members" params={{ orgSlug }} className={tab}>
              Members
            </Link>
            <Link to="/o/$orgSlug/subscriptions" params={{ orgSlug }} className={tab}>
              Subscriptions
            </Link>
            {isAdmin && (
              <>
                <Link to="/o/$orgSlug/invitations" params={{ orgSlug }} className={tab}>
                  Invitations
                </Link>
                <Link to="/o/$orgSlug/entra-tenants" params={{ orgSlug }} className={tab}>
                  Entra tenants
                </Link>
                <Link to="/o/$orgSlug/defaults" params={{ orgSlug }} className={tab}>
                  Defaults
                </Link>
                <Link to="/o/$orgSlug/mail" params={{ orgSlug }} className={tab}>
                  Mail connection
                </Link>
                <Link to="/o/$orgSlug/deliveries" params={{ orgSlug }} className={tab}>
                  Email deliveries
                </Link>
                <RequestsTab orgSlug={orgSlug} />
                <Link to="/o/$orgSlug/audit" params={{ orgSlug }} className={tab}>
                  Audit log
                </Link>
              </>
            )}
          </nav>
        </div>
      </div>
      <Outlet />
    </div>
  );
}

/** The Requests tab, with how many claim requests are waiting. */
function RequestsTab({ orgSlug }: { orgSlug: string }) {
  const pending = useQuery(claimRequestsQuery(orgSlug, "pending"));
  const count = pending.data?.length ?? 0;
  return (
    <Link
      to="/o/$orgSlug/requests"
      params={{ orgSlug }}
      className={tab}
      aria-label={count > 0 ? `Requests, ${String(count)} pending` : "Requests"}
    >
      Requests
      {count > 0 && (
        <span className="ml-1.5 rounded-full bg-orange-600 px-1.5 py-0.5 text-xs font-medium text-white">
          {count}
        </span>
      )}
    </Link>
  );
}
