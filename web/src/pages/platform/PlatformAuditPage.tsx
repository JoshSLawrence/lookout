import { platformAuditQuery } from "../../api/queries";
import { useAuditList } from "../../auditList";
import { AuditTable } from "../../components/AuditTable";
import { Section } from "../../components/ui";

/** The platform audit log: Organizations created and Platform operator role changes. */
export function PlatformAuditPage() {
  const audit = useAuditList(platformAuditQuery);
  return (
    <div>
      <Section
        title="Platform audit log"
        description="Organizations created, and Platform operator roles granted and revoked, newest first."
      >
        <AuditTable list={audit} />
      </Section>
    </div>
  );
}
