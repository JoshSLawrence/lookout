import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import {
  auditActionsQuery,
  entraTenantsQuery,
  exportOrgAudit,
  membersQuery,
  orgAuditQuery,
  teamsQuery,
} from "../../api/queries";
import {
  auditRangeError,
  isFiltered,
  toAuditQuery,
  validateAuditSearch,
  type AuditFilters,
} from "../../auditFilters";
import { AuditExportMenu, type ExportFormat } from "../../components/AuditExportMenu";
import { AuditFilterBar, type FilterOption } from "../../components/AuditFilterBar";
import { AuditTable } from "../../components/AuditTable";
import { ErrorAlert, PageHeader, pageWidth } from "../../components/ui";
import { saveDownload } from "../../download";
import { useOrgSlug } from "./useOrgSlug";

/**
 * An Organization's audit log, for its Organization admins. Its filters
 * live in the URL, so a filtered log can be shared; the API filters and
 * pages it. Export downloads what the filters keep, as CSV or JSON.
 */
export function OrgAuditPage() {
  const orgSlug = useOrgSlug();
  const filters = validateAuditSearch(useSearch({ strict: false }));
  const navigate = useNavigate();
  const download = useMutation({
    mutationFn: (format: ExportFormat) => exportOrgAudit(orgSlug, toAuditQuery(filters), format),
    onSuccess: saveDownload,
  });
  const setFilters = (next: AuditFilters) => {
    // An export error was about the old filters.
    download.reset();
    void navigate({
      to: "/o/$orgSlug/audit",
      params: { orgSlug },
      search: validateAuditSearch(next as Record<string, unknown>),
      replace: true,
    });
  };

  // The filter's options. Each one that doesn't load just isn't offered.
  const actions = useQuery(auditActionsQuery(orgSlug));
  const members = useQuery(membersQuery(orgSlug));
  const teams = useQuery(teamsQuery(orgSlug));
  const tenants = useQuery(entraTenantsQuery(orgSlug));
  const actors: FilterOption[] | undefined = members.data && [
    ...members.data.map((m) => ({ value: m.account.id, label: m.account.displayName })),
    { value: "system", label: "Lookout (system)" },
  ];

  const rangeError = auditRangeError(filters);
  const audit = useInfiniteQuery({
    ...orgAuditQuery(orgSlug, toAuditQuery(filters)),
    enabled: rangeError === null,
  });

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Audit log"
        description="Everything that changed this Organization, newest first. Entries can’t be edited or deleted."
      />
      <AuditFilterBar
        orgSlug={orgSlug}
        filters={filters}
        onChange={setFilters}
        actionGroups={actions.data ?? []}
        actors={actors}
        teams={teams.data?.map((t) => ({ value: t.id, label: t.name }))}
        entraTenants={tenants.data?.map((t) => ({ value: t.tenantId, label: t.displayName }))}
        appRegistrations
        actions={
          <AuditExportMenu
            onExport={(format) => {
              download.mutate(format);
            }}
            exporting={download.isPending}
            disabled={rangeError !== null}
          />
        }
      />
      <ErrorAlert error={download.error} />
      <ErrorAlert error={actions.error} />
      {rangeError === null && (
        <AuditTable
          query={audit}
          filtered={isFiltered(filters)}
          onClearFilters={() => {
            setFilters({});
          }}
        />
      )}
    </main>
  );
}
