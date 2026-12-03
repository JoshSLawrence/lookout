import { Link, Outlet } from "@tanstack/react-router";

import { TabbedPage } from "../../components/TabbedPage";
import { linkStyles, tabStyles } from "../../components/ui";
import { AdminGate } from "./AdminGate";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's email, for its Organization admins: how Lookout sends
 * it, on the Mail connection tab, what it sent, on the Deliveries tab, the
 * mailboxes with no Account that get the Organization digest, on the Extra
 * addresses tab, and who gets Organization admin email, on its tab.
 * Each tab is a route of its own, so a link can open any. Anyone else is
 * told so, and the page asks the API for nothing it would refuse.
 */
export function EmailLayout() {
  const orgSlug = useOrgSlug();
  return (
    <AdminGate
      title="Email"
      notice={(org) => (
        <p>
          Only Organization admins can see how {org.name} sends notification email, and what it
          sent. Ask an Organization admin to change it. What Lookout emails you is on your{" "}
          <Link to="/o/$orgSlug/notifications" params={{ orgSlug }} className={linkStyles}>
            Notifications
          </Link>{" "}
          page.
        </p>
      )}
    >
      {(org) => (
        <TabbedPage
          title="Email"
          description={`How ${org.name} sends notification email, what it sent, and who else gets it.`}
          tabs={
            <>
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
              <Link
                to="/o/$orgSlug/email/extra-addresses"
                params={{ orgSlug }}
                className={tabStyles}
              >
                Extra addresses
              </Link>
              <Link
                to="/o/$orgSlug/email/organization-admins"
                params={{ orgSlug }}
                className={tabStyles}
              >
                Organization admin email
              </Link>
            </>
          }
        >
          <Outlet />
        </TabbedPage>
      )}
    </AdminGate>
  );
}
