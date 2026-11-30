import { useQuery } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";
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
import { useAuditList } from "../auditList";
import { activityObject } from "../auditLinks";
import { useUrlActivityFilters } from "../useUrlSearch";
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

/**
 * An Activity: the part of the audit log related to one Team, one app
 * registration or one Entra tenant, or about one Key Vault connection,
 * newest first, with the audit log's filters less the ones it fixes. Its
 * filters live in its page's URL with its Activity tab, as
 * ?tab=activity&group=…, which its page reads and passes as filters: so Back
 * returns to them, and a link can open them. Its page puts it in a Card or
 * a tab.
 */
export function ActivityLog({
  orgSlug,
  label,
  of,
  options,
  filters,
}: {
  orgSlug: string;
  /** The table's name, such as Activity of Payments. */
  label: string;
  of: ActivityOf;
  options: ActivityFilterOptions;
  /** Its filters, as its page's URL has them while its tab is open. */
  filters: AuditFilters;
}) {
  const setFilters = useUrlActivityFilters();
  // While another tab is open, the URL has none of its filters, as they
  // stay with the Activity's entry: it keeps those it had, and what it
  // loaded with them, so Back to it asks for nothing again.
  const open = useSearch({ strict: false }).tab === "activity";
  const [kept, setKept] = useState(filters);
  if (open && JSON.stringify(kept) !== JSON.stringify(filters)) setKept(filters);
  const shown = open ? filters : kept;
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
  const rangeError = auditRangeError(shown);
  const activity = useAuditList((rows) => ({
    ...activityQuery(orgSlug, of, toAuditQuery(shown), rows),
    enabled: rangeError === null,
  }));

  return (
    <>
      <AuditFilterBar
        label={`Filter the ${label}`}
        orgSlug={orgSlug}
        filters={shown}
        onChange={setFilters}
        actionGroups={actions.data ?? []}
        actors={actors}
        {...options}
      />
      <ErrorAlert error={actions.error} />
      {rangeError === null && (
        <AuditTable
          list={activity}
          label={label}
          // The API says which the reader may open.
          orgSlug={orgSlug}
          own={activityObject(of)}
          filtered={isFiltered(shown)}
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
}: {
  orgSlug: string;
  team: { id: string; name: string };
  filters: AuditFilters;
}) {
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
        filters={filters}
      />
    </Card>
  );
}
