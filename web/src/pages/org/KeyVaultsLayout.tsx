import { Link, Outlet } from "@tanstack/react-router";
import type { ReactNode } from "react";

import { TabbedPage } from "../../components/TabbedPage";
import { tabStyles } from "../../components/ui";
import { AdminGate, AdminsOnly } from "./AdminGate";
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
  return (
    <KeyVaultsGate>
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
            <Link
              to="/o/$orgSlug/key-vaults/connections"
              params={{ orgSlug }}
              className={tabStyles}
            >
              Connections
            </Link>
          </>
        }
      >
        <Outlet />
      </TabbedPage>
    </KeyVaultsGate>
  );
}

/** A Key Vaults page, for Organization admins: anyone else is told what the pages are. */
export function KeyVaultsGate({ children }: { children: ReactNode }) {
  return (
    <AdminGate title="Key Vaults" notice={() => <KeyVaultsNotice />}>
      {children}
    </AdminGate>
  );
}

/** What the Key Vaults pages show anyone but an Organization admin. */
export function KeyVaultsAdminsOnly() {
  return (
    <AdminsOnly title="Key Vaults">
      <KeyVaultsNotice />
    </AdminsOnly>
  );
}

function KeyVaultsNotice() {
  return (
    <p>
      Only Organization admins can see the Organization’s Registered vaults and how Lookout reaches
      them. Ask an Organization admin to share a vault with your Team.
    </p>
  );
}
