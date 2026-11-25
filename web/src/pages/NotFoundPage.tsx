import { useQuery } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";

import { UnauthorizedError } from "../api/client";
import { meQuery } from "../api/queries";
import { AppShell } from "../components/AppShell";
import { Callout, Loading, PageHeader, linkStyles, pageWidth } from "../components/ui";
import { ErrorPage } from "./ErrorPage";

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

/**
 * NotFoundPage for an address that matches no route at all, such as one that
 * can't be decoded (/o/contoso/%FF): the router renders it outside the
 * signed-in routes, so it adds the shell itself, once the session is known.
 * Without a session, the app goes to the sign-in page, and if that can't be
 * read, something went wrong, as anywhere.
 */
export function UnmatchedNotFoundPage() {
  const me = useQuery(meQuery);
  if (me.data) {
    return (
      <AppShell>
        <NotFoundPage />
      </AppShell>
    );
  }
  if (me.isPending || me.error instanceof UnauthorizedError) {
    return (
      <main className={`${pageWidth} py-8`}>
        <Loading />
      </main>
    );
  }
  // Not NotFoundPage: it asks for the session too, so it would ask again as it
  // mounted, be replaced by Loading meanwhile, and so on for good.
  return <ErrorPage />;
}
