import type { ReactNode } from "react";

import type { MyOrganization } from "../../api/client";
import { Callout, PageHeader, pageWidth } from "../../components/ui";
import { useOrg } from "../../useOrg";

/**
 * A page for Organization admins: they get children; anyone else gets the
 * page's title and notice, and the page asks the API for nothing it would
 * refuse (ADR-0012), as children never mount.
 */
export function AdminGate({
  title,
  notice,
  children,
}: {
  title: string;
  /** What anyone else is told, of the Organization: by default, the member directory's explanation. */
  notice?: (org: MyOrganization) => ReactNode;
  children: ReactNode | ((org: MyOrganization) => ReactNode);
}) {
  const org = useOrg();
  if (org.role !== "admin") return <AdminsOnly title={title}>{notice?.(org)}</AdminsOnly>;
  return typeof children === "function" ? children(org) : children;
}

/**
 * What a page for Organization admins shows anyone else, instead of asking
 * for what the API would refuse (ADR-0012): by default, the member
 * directory's explanation, or children's.
 */
export function AdminsOnly({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader title={title} />
      <Callout tone="info">
        {children ?? (
          <p>
            Only Organization admins can see the Organization’s members and Invitations. Ask an
            Organization admin to invite someone. To add someone to a Team you own, use Add a member
            on the Team’s page, which finds them by name.
          </p>
        )}
      </Callout>
    </main>
  );
}
