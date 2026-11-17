import { useQuery } from "@tanstack/react-query";
import { Outlet } from "@tanstack/react-router";

import { meQuery } from "../../api/queries";
import { Page, PageHeader, pageWidth } from "../../components/ui";

/**
 * The Platform operator console at /platform. Its pages are in the
 * sidebar's Platform group.
 */
export function PlatformLayout() {
  const me = useQuery(meQuery);
  if (!me.data) return null;
  if (!me.data.isPlatformOperator) {
    return (
      <Page title="Operator console">
        <p className="mt-4 text-sm text-fg-2">
          Only Platform operators can use the operator console. Ask a Platform operator to grant you
          the role.
        </p>
      </Page>
    );
  }
  // Its pages are the main column's content, under the console's header.
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Operator console"
        description="Platform operators create Organizations and manage who else is a Platform operator. Being one gives no access to Organizations you aren’t a member of."
        className="mb-0"
      />
      <Outlet />
    </main>
  );
}
