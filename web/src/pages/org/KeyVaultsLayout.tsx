import { useQuery } from "@tanstack/react-query";
import { Link, Outlet } from "@tanstack/react-router";
import { createContext, use, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";

import { orgQuery } from "../../api/queries";
import { ErrorAlert, Loading, PageHeader, TabNav, pageWidth, tabStyles } from "../../components/ui";
import { AdminsOnly } from "./MembersPage";
import { useOrgSlug } from "./useOrgSlug";

/** Where the page header's action goes, once it's there. */
const ActionSlot = createContext<HTMLElement | null>(null);

/**
 * The page's primary action, in the page header, which the tabs share so that
 * changing tab keeps the focus on it.
 */
export function PageAction({ children }: { children: ReactNode }) {
  const slot = use(ActionSlot);
  return slot && createPortal(children, slot);
}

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
  const [slot, setSlot] = useState<HTMLElement | null>(null);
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
    <main className={`${pageWidth} py-8`}>
      <PageHeader
        title="Key Vaults"
        description="The Key Vaults that Rotation bindings write to. Register a vault once, choose the connection Lookout reaches it with, and share it with the Teams that may bind to it."
        actions={<div ref={setSlot} className="contents" />}
        className="mb-0"
      />
      <div className="border-b border-border">
        <TabNav label="Key Vaults">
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
        </TabNav>
      </div>
      <div className="pt-5">
        <ActionSlot value={slot}>
          <Outlet />
        </ActionSlot>
      </div>
    </main>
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
