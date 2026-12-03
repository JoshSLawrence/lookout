import { useQuery } from "@tanstack/react-query";
import { Outlet } from "@tanstack/react-router";

import { ApiError } from "../../api/client";
import { orgQuery } from "../../api/queries";
import { ErrorAlert, Loading, PageErrorContext, pageWidth } from "../../components/ui";
import { OrgContext } from "../../useOrg";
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
  // keeps its unsaved changes, with why under its header. An Organization
  // that's gone doesn't. Its pages render only once it has loaded.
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
  // Each page's header says it, under itself, inside the page. Its pages
  // read the Organization with useOrg.
  return (
    <OrgContext value={org.data}>
      <PageErrorContext value={org.isError ? org.error : null}>
        <Outlet />
      </PageErrorContext>
    </OrgContext>
  );
}
