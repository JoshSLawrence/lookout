import { useInfiniteQuery } from "@tanstack/react-query";

import { orgAuditQuery } from "../../api/queries";
import { AuditTable } from "../../components/AuditTable";
import { useOrgSlug } from "./useOrgSlug";
import { pageWidth } from "../../components/ui";

/** An Organization's audit log, for its Organization admins. */
export function OrgAuditPage() {
  const orgSlug = useOrgSlug();
  const audit = useInfiniteQuery(orgAuditQuery(orgSlug));
  return (
    <main className={`${pageWidth} py-8`}>
      <h2 className="text-lg font-semibold text-stone-900">Audit log</h2>
      <p className="mt-1 mb-4 text-sm text-stone-600">
        Everything that changed this Organization, newest first. Entries can’t be edited or deleted.
      </p>
      <AuditTable query={audit} />
    </main>
  );
}
