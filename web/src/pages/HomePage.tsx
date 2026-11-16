import { useQuery } from "@tanstack/react-query";

import { metaQuery } from "../api/queries";

export function HomePage() {
  const meta = useQuery(metaQuery);

  return (
    <main className="mx-auto flex min-h-screen max-w-2xl flex-col justify-center gap-4 px-6">
      <h1 className="text-4xl font-semibold tracking-tight text-stone-900">Lookout</h1>
      <p className="text-stone-600">
        Tracks the client secrets on Entra app registrations and rotates them into Key Vault before
        they expire.
      </p>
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
