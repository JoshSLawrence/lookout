import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import { orgQuery } from "../../api/queries";
import {
  ErrorAlert,
  Loading,
  PageHeader,
  TabNav,
  linkStyles,
  pageWidth,
  tabStyles,
} from "../../components/ui";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's email, for its Organization admins: how Lookout sends
 * it, on the Mail connection tab, what it sent, on the Deliveries tab, and
 * the mailboxes with no Account that get the Organization digest, on the
 * Extra addresses tab.
 * Each tab is a route of its own, so a link can open either. Anyone else is
 * told so, and the page asks the API for nothing it would refuse.
 */
export function EmailLayout() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));
  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Email" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (org.data.role !== "admin") {
    return (
      <AdminsOnly title="Email">
        <p>
          Only Organization admins can see how {org.data.name} sends notification email, and what it
          sent. Ask an Organization admin to change it. What Lookout emails you is on your{" "}
          <Link to="/o/$orgSlug/notifications" params={{ orgSlug }} className={linkStyles}>
            Notifications
          </Link>{" "}
          page.
        </p>
      </AdminsOnly>
    );
  }
  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Email"
        description={`How ${org.data.name} sends notification email, what it sent, and who else gets the Organization digest.`}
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
          <Link to="/o/$orgSlug/email/extra-addresses" params={{ orgSlug }} className={tabStyles}>
            Extra addresses
          </Link>
        </TabNav>
      </div>
      <div className="pt-5">
        <Outlet />
      </div>
    </main>
  );
}
