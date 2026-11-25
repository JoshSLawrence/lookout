import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";

import { meQuery } from "../api/queries";
import { Callout, PageHeader, linkStyles, pageWidth } from "../components/ui";

/**
 * An address Lookout has no page at, in the shell. It points to the open
 * Organization's Overview, or the Default Organization's, or, without
 * either, to the home page.
 */
export function NotFoundPage() {
  const me = useQuery(meQuery);
  const { orgSlug } = useParams({ strict: false });
  const slug = orgSlug ?? me.data?.defaultOrganizationSlug ?? undefined;

  return (
    <main className={`${pageWidth} py-8`}>
      <PageHeader title="Page not found" />
      <Callout tone="danger">
        <p>
          Lookout has no page at this address. Check the link, or go to{" "}
          {slug === undefined ? (
            <Link to="/" className={linkStyles}>
              Lookout’s home page
            </Link>
          ) : (
            <>
              the{" "}
              <Link to="/o/$orgSlug" params={{ orgSlug: slug }} className={linkStyles}>
                Overview
              </Link>
            </>
          )}
          .
        </p>
      </Callout>
    </main>
  );
}
