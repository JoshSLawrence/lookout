import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";

import {
  activityQuery,
  auditActionsQuery,
  entraTenantsQuery,
  membersQuery,
  type ActivityOf,
} from "../api/queries";
import { auditRangeError, isFiltered, toAuditQuery, type AuditFilters } from "../auditFilters";
import { AuditFilterBar, type FilterOption } from "./AuditFilterBar";
import { AuditTable } from "./AuditTable";
import { Card, ErrorAlert } from "./ui";

/** Which of the audit log's filters an Activity offers, besides action and actor. */
interface ActivityFilterOptions {
  teams?: FilterOption[];
  entraTenants?: FilterOption[];
  /** Whether to offer the app registration search, and of which Team's. */
  appRegistrations?: boolean;
  appRegistrationTeamId?: string;
}

/**
 * An Activity: the part of the audit log related to one Team or one app
 * registration, newest first, in a Card, with the audit log's filters less
 * the ones it fixes. The filters live in the Card, not the URL.
 */
export function ActivityCard({
  orgSlug,
  title,
  description,
  label,
  of,
  options,
  className,
}: {
  orgSlug: string;
  /** The Card's heading. Without one, the description opens its body. */
  title?: string;
  description: ReactNode;
  /** The table's name, such as Activity of Payments. */
  label: string;
  of: ActivityOf;
  options: ActivityFilterOptions;
  className?: string;
}) {
  const [filters, setFilters] = useState<AuditFilters>({});
  // The filter's options. Each one that doesn't load just isn't offered.
  const actions = useQuery(auditActionsQuery(orgSlug));
  const members = useQuery(membersQuery(orgSlug));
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
    <Card
      className={className}
      region={title !== undefined}
      title={title}
      description={title !== undefined ? description : undefined}
    >
      {title === undefined && <p className="mb-3 max-w-[72ch] text-sm text-fg-2">{description}</p>}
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
          filtered={isFiltered(filters)}
          onClearFilters={() => {
            setFilters({});
          }}
        />
      )}
    </Card>
  );
}

/**
 * A Team's Activity: its own audit entries, such as changes to its
 * membership and settings, its claims and releases, and what happened to
 * the app registrations it claimed meanwhile. For its Team members and
 * Organization admins.
 */
export function TeamActivity({
  orgSlug,
  team,
}: {
  orgSlug: string;
  team: { id: string; name: string };
}) {
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  return (
    <ActivityCard
      orgSlug={orgSlug}
      description={
        <>
          What happened to {team.name}: its members and settings, its claims and releases, and its
          app registrations while it claimed them. Entries can’t be edited or deleted.
        </>
      }
      label={`Activity of ${team.name}`}
      of={{ teamId: team.id }}
      options={{
        entraTenants: tenants.data?.map((t) => ({ value: t.tenantId, label: t.displayName })),
        appRegistrations: true,
        appRegistrationTeamId: team.id,
      }}
    />
  );
}
