import { useInfiniteQuery } from "@tanstack/react-query";

import { platformAuditQuery } from "../../api/queries";
import { AuditTable } from "../../components/AuditTable";
import { Section, pageWidth } from "../../components/ui";

/** The platform audit log: Organizations created and Platform operator role changes. */
export function PlatformAuditPage() {
  const audit = useInfiniteQuery(platformAuditQuery);
  return (
    <main className={`${pageWidth} pb-8`}>
      <Section
        title="Platform audit log"
        description="Organizations created, and Platform operator roles granted and revoked, newest first."
      >
        <AuditTable query={audit} />
      </Section>
    </main>
  );
}
