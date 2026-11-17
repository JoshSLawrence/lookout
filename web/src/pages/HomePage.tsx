import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { meQuery, metaQuery } from "../api/queries";
import { linkStyles } from "../components/ui";

/**
 * The landing page for an Account with no Organizations. Anyone with one
 * is sent to their Default Organization instead.
 */
export function HomePage() {
  const meta = useQuery(metaQuery);
  const me = useQuery(meQuery);

  return (
    <main className="mx-auto flex min-h-[70vh] max-w-2xl flex-col justify-center gap-4 px-6">
      <h1 className="text-4xl font-semibold tracking-tight text-stone-900">Lookout</h1>
      <p className="text-stone-600">
        Tracks the client secrets on Entra app registrations and rotates them into Key Vault before
        they expire.
      </p>
      {me.data &&
        (me.data.isPlatformOperator ? (
          <p className="text-stone-600">
            You aren’t a member of any Organization yet. Create one in the{" "}
            <Link to="/platform" className={linkStyles}>
              operator console
            </Link>
            .
          </p>
        ) : (
          <p className="text-stone-600">
            You aren’t a member of any Organization yet. Accept an Invitation from your{" "}
            <Link to="/account" className={linkStyles}>
              Account page
            </Link>
            .
          </p>
        ))}
      {meta.isPending && <p className="text-sm text-stone-500">Connecting to the API…</p>}
      {meta.isError && (
        <p role="alert" className="text-sm text-red-700">
          Can’t reach the Lookout API. Check that the api service is running and try again.
        </p>
      )}
      {meta.isSuccess && (
        <p className="text-sm text-stone-500">
          Server version <span className="font-mono text-stone-900">{meta.data.version}</span>
        </p>
      )}
    </main>
  );
}
