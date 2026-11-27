import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";

import {
  auditActionsQuery,
  entraTenantsQuery,
  exportOrgAudit,
  membersQuery,
  orgAuditQuery,
  orgQuery,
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
import { ErrorAlert, Loading, PageHeader, pageWidth } from "../../components/ui";
import { saveDownload } from "../../download";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/**
 * An Organization's audit log, for its Organization admins. Anyone else is
 * told so, and the page asks the API for nothing it would refuse.
 */
export function OrgAuditPage() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Audit log" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (org.data.role !== "admin") {
    return (
      <AdminsOnly title="Audit log">
        <p>
          Only Organization admins can see {org.data.name}’s audit log. Ask an Organization admin
          what changed.
        </p>
      </AdminsOnly>
    );
  }
  return <OrgAuditLog orgSlug={orgSlug} />;
}

/**
 * The audit log. Its filters live in the URL, so a filtered log can be
 * shared; the API filters and pages it. Export downloads what the filters
 * keep, as CSV or JSON.
 */
function OrgAuditLog({ orgSlug }: { orgSlug: string }) {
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
        teams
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
          orgSlug={orgSlug}
          filtered={isFiltered(filters)}
          onClearFilters={() => {
            setFilters({});
          }}
        />
      )}
    </main>
  );
}
