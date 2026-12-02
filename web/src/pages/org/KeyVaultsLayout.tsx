import { Link, Outlet } from "@tanstack/react-router";

import { TabbedPage } from "../../components/TabbedPage";
import { tabStyles } from "../../components/ui";
import { AdminsOnly } from "./MembersPage";
import { useOrg } from "../../useOrg";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The Organization's Key Vaults, for its Organization admins: the Registered
 * vaults and the unregistered ones in use, on the Vaults tab, and what Lookout
 * reaches them with, on the Connections tab. Each tab is a route of its own,
 * so a link can open either. Anyone else is told so, and the page asks the API
 * for nothing it would refuse.
 */
export function KeyVaultsLayout() {
  const orgSlug = useOrgSlug();
  const org = useOrg();
  if (org.role !== "admin") return <KeyVaultsAdminsOnly />;
  return (
    <TabbedPage
      title="Key Vaults"
      description="The Key Vaults that Rotation bindings write to."
      tabs={
        <>
          <Link
            to="/o/$orgSlug/key-vaults"
            params={{ orgSlug }}
            activeOptions={{ exact: true }}
            className={tabStyles}
          >
            Vaults
          </Link>
          <Link to="/o/$orgSlug/key-vaults/connections" params={{ orgSlug }} className={tabStyles}>
            Connections
          </Link>
        </>
      }
    >
      <Outlet />
    </TabbedPage>
  );
}

/** What the Key Vaults pages show anyone but an Organization admin. */
export function KeyVaultsAdminsOnly() {
  return (
    <AdminsOnly title="Key Vaults">
      <p>
        Only Organization admins can see the Organization’s Registered vaults and how Lookout
        reaches them. Ask an Organization admin to share a vault with your Team.
      </p>
    </AdminsOnly>
  );
}
