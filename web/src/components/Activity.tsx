import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState } from "react";

import {
  activityQuery,
  auditActionsQuery,
  entraTenantsQuery,
  membersQuery,
  orgQuery,
  type ActivityOf,
} from "../api/queries";
import { auditRangeError, isFiltered, toAuditQuery, type AuditFilters } from "../auditFilters";
import { activityObject } from "../auditLinks";
import { AuditFilterBar, type FilterOption } from "./AuditFilterBar";
import { AuditTable } from "./AuditTable";
import { Card, ErrorAlert } from "./ui";

/** Which of the audit log's filters an Activity offers, besides action and actor. */
interface ActivityFilterOptions {
  /** Whether to offer the Team search. */
  teams?: boolean;
  entraTenants?: FilterOption[];
  /** Whether to offer the app registration search, and of which Team's. */
  appRegistrations?: boolean;
  appRegistrationTeamId?: string;
  /** With appRegistrations, searches only this Entra tenant's app registrations. */
  appRegistrationEntraTenantId?: string;
}

/** An Activity's filters, kept by its page, such as in the URL. */
interface ControlledFilters {
  filters: AuditFilters;
  onFiltersChange: (filters: AuditFilters) => void;
}

/**
 * An Activity: the part of the audit log related to one Team or one app
 * registration, or about one Key Vault connection, newest first, with the audit log's filters less the ones it
 * fixes. Its filters live here, unless its page keeps them, as the Team
 * page does in its URL (controlled). Its page puts it in a Card or a
 * Section.
 */
export function ActivityLog({
  orgSlug,
  label,
  of,
  options,
  controlled,
}: {
  orgSlug: string;
  /** The table's name, such as Activity of Payments. */
  label: string;
  of: ActivityOf;
  options: ActivityFilterOptions;
  controlled?: ControlledFilters;
}) {
  const [own, setOwn] = useState<AuditFilters>({});
  const filters = controlled?.filters ?? own;
  const setFilters = controlled?.onFiltersChange ?? setOwn;
  // The filter's options. Each one that doesn't load just isn't offered.
  const actions = useQuery(auditActionsQuery(orgSlug));
  // The Actor filter lists every member, which only Organization admins
  // may see (ADR-0012), so only they get it.
  const org = useQuery(orgQuery(orgSlug));
  const members = useQuery({ ...membersQuery(orgSlug), enabled: org.data?.role === "admin" });
  const actors: FilterOption[] | undefined = members.data && [
    ...members.data.map((m) => ({ value: m.account.id, label: m.account.displayName })),
    { value: "system", label: "Lookout (system)" },
  ];
  const rangeError = auditRangeError(filters);
  const activity = useInfiniteQuery({
    ...activityQuery(orgSlug, of, toAuditQuery(filters)),
    enabled: rangeError === null,
  });

  return (
    <>
      <AuditFilterBar
        label={`Filter the ${label}`}
        orgSlug={orgSlug}
        filters={filters}
        onChange={setFilters}
        actionGroups={actions.data ?? []}
        actors={actors}
        {...options}
      />
      <ErrorAlert error={actions.error} />
      {rangeError === null && (
        <AuditTable
          query={activity}
          label={label}
          // The API says which the reader may open.
          orgSlug={orgSlug}
          own={activityObject(of)}
          filtered={isFiltered(filters)}
          onClearFilters={() => {
            setFilters({});
          }}
        />
      )}
    </>
  );
}

/**
 * A Team's Activity, in a Card: its own audit entries, such as changes to
 * its membership and settings, its claims and releases, and what happened
 * to the app registrations it claimed meanwhile. For its Team members and
 * Organization admins. Its filters are the Team page's, in its URL.
 */
export function TeamActivity({
  orgSlug,
  team,
  filters,
  onFiltersChange,
}: {
  orgSlug: string;
  team: { id: string; name: string };
} & ControlledFilters) {
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  return (
    <Card>
      <p className="mb-3 max-w-[72ch] text-sm text-fg-2">
        What happened to the {team.name} Team: its members and settings, its claims and releases,
        and its app registrations while it claimed them. Entries can’t be edited or deleted.
      </p>
      <ActivityLog
        orgSlug={orgSlug}
        label={`Activity of ${team.name}`}
        of={{ teamId: team.id }}
        options={{
          entraTenants: tenants.data?.map((t) => ({ value: t.tenantId, label: t.displayName })),
          appRegistrations: true,
          appRegistrationTeamId: team.id,
        }}
        controlled={{ filters, onFiltersChange }}
      />
    </Card>
  );
}
