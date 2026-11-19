import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import { orgQuery } from "../../api/queries";
import { PageHeader, TabNav, pageWidth, tabStyles } from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's email, for its Organization admins: how Lookout sends
 * it, on the Mail connection tab, and what it sent, on the Deliveries tab.
 * Each tab is a route of its own, so a link can open either.
 */
export function EmailLayout() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Email"
        description={`How ${org.data?.name ?? "this Organization"} sends notification email, and what it sent.`}
        className="mb-0"
      />
      <div className="border-b border-border">
        <TabNav label="Email">
          <Link
            to="/o/$orgSlug/email"
            params={{ orgSlug }}
            activeOptions={{ exact: true }}
            className={tabStyles}
          >
            Mail connection
          </Link>
          <Link to="/o/$orgSlug/email/deliveries" params={{ orgSlug }} className={tabStyles}>
            Deliveries
          </Link>
        </TabNav>
      </div>
      <div className="pt-5">
        <Outlet />
      </div>
    </main>
  );
}
