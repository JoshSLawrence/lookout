import { useInfiniteQuery } from "@tanstack/react-query";

import { platformAuditQuery } from "../../api/queries";
import { AuditTable } from "../../components/AuditTable";
import { Section } from "../../components/ui";

/** The platform audit log: Organizations created and Platform operator role changes. */
export function PlatformAuditPage() {
  const audit = useInfiniteQuery(platformAuditQuery);
  return (
    <div>
      <Section
        title="Platform audit log"
        description="Organizations created, and Platform operator roles granted and revoked, newest first."
      >
        <AuditTable query={audit} />
      </Section>
    </div>
  );
}
