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
      <h1 className="text-title">Audit log</h1>
      <p className="mt-1 mb-4 text-sm text-stone-600">
        Everything that changed this Organization, newest first. Entries can’t be edited or deleted.
      </p>
      <AuditTable query={audit} />
    </main>
  );
}
