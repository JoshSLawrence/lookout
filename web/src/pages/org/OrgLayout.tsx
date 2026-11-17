import { useQuery } from "@tanstack/react-query";
import { Outlet } from "@tanstack/react-router";

import { ApiError } from "../../api/client";
import { orgQuery } from "../../api/queries";
import { ErrorAlert, Loading, pageWidth } from "../../components/ui";
import { useOrgSlug } from "./useOrgSlug";

/**
 * The frame around an Organization's pages. The sidebar has their links;
 * this says when the Organization can't be opened.
 */
export function OrgLayout() {
  const orgSlug = useOrgSlug();
  const org = useQuery(orgQuery(orgSlug));

  if (org.isPending) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  if (org.isError) {
    const notFound = org.error instanceof ApiError && org.error.status === 404;
    return (
      <main className={`${pageWidth} py-8`}>
        <h1 className="text-title">
          {notFound ? "Organization not found" : "Couldn’t load the Organization"}
        </h1>
        <ErrorAlert error={org.error} />
      </main>
    );
  }
  return <Outlet />;
}
