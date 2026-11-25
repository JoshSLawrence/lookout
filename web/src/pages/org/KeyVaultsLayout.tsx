import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";

import { orgQuery } from "../../api/queries";
import { TabbedPage } from "../../components/TabbedPage";
import { ErrorAlert, Loading, PageHeader, pageWidth, tabStyles } from "../../components/ui";
import { AdminsOnly } from "./MembersPage";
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
  const org = useQuery(orgQuery(orgSlug));
  // Nothing for admins only until the role is known.
  if (!org.data) {
    return (
      <main className={`${pageWidth} py-8`}>
        <PageHeader title="Key Vaults" />
        <ErrorAlert error={org.error} />
        {!org.isError && <Loading />}
      </main>
    );
  }
  if (org.data.role !== "admin") return <KeyVaultsAdminsOnly />;
  return (
    <TabbedPage
      title="Key Vaults"
      description="The Key Vaults that Rotation bindings write to. Register a vault once, choose the connection Lookout reaches it with, and share it with the Teams that may bind to it."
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
