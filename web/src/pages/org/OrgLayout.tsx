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
  const notFound = org.error instanceof ApiError && org.error.status === 404;
  // A reload that fails for a moment keeps the page, so a settings form
  // keeps its unsaved changes, under why. An Organization that's gone
  // doesn't.
  if (org.data === undefined || notFound) {
    return (
      <main className={`${pageWidth} py-8`}>
        <h1 className="text-title">
          {notFound ? "Organization not found" : "Couldn’t load the Organization"}
        </h1>
        <ErrorAlert error={org.error} />
      </main>
    );
  }
  return (
    <>
      {org.isError && (
        <div className={`${pageWidth} pt-4`}>
          <ErrorAlert error={org.error} />
        </div>
      )}
      <Outlet />
    </>
  );
}
