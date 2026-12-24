import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { meQuery, metaQuery } from "../api/queries";
import { linkStyles } from "../components/ui";

/**
 * The landing page for a Platform operator with no Organizations. The route
 * sends anyone else to their Default Organization, or, without one, to their
 * Account page.
 */
export function HomePage() {
  const meta = useQuery(metaQuery);
  const me = useQuery(meQuery);

  return (
    <main className="mx-auto flex min-h-[70vh] max-w-2xl flex-col justify-center gap-4 px-6">
      <h1 className="text-4xl font-semibold tracking-tight text-fg">Lookout</h1>
      <p className="text-fg-2">
        Tracks the client secrets on Entra app registrations and rotates them into Key Vault before
        they expire.
      </p>
      <p className="text-fg-2">
        You aren’t a member of any Organization yet. Create one in the{" "}
        <Link to="/platform" className={linkStyles}>
          operator console
        </Link>
        .
      </p>
      {meta.isPending && <p className="text-sm text-fg-3">Connecting to the API…</p>}
      {meta.isError && (
        <p role="alert" className="text-sm text-danger">
          Can’t reach the Lookout API. Check that the api service is running and try again.
        </p>
      )}
      {meta.isSuccess && me.data && (
        <p className="text-sm text-fg-3">
          Server version <span className="font-mono text-fg">{me.data.lookoutVersion}</span>
        </p>
      )}
    </main>
  );
}
