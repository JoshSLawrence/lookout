import { useQuery } from "@tanstack/react-query";
import { useRouteContext, useSearch } from "@tanstack/react-router";

import { metaQuery } from "../api/queries";
import { signInPath } from "../signIn";
import { signInErrorMessage } from "../signInErrors";

export function SignInPage() {
  const { error, retryAfter, signedOut } = useSearch({ from: "/sign-in" });
  const signingIn = useRouteContext({ from: "/sign-in", select: (c) => c.signingIn });
  const meta = useQuery(metaQuery);

  // The browser is already on its way to sign in.
  if (signingIn) {
    return (
      <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 px-6">
        <p className="text-stone-600">Signing you in…</p>
      </main>
    );
  }

  return (
    <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 px-6">
      <img src="/icon-192.png" alt="" width={64} height={64} />
      <h1 className="text-3xl font-semibold tracking-tight text-stone-900">
        {signedOut ? "You’re signed out" : "Sign in to Lookout"}
      </h1>
      <p className="text-stone-600">
        Sign in with your work or school Microsoft account. You need an Invitation to a Lookout
        Organization, or to be a member of one already.
      </p>
      {error !== undefined && (
        <p
          role="alert"
          className="rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800"
        >
          {signInErrorMessage(error, { retryAfter, publicBaseUrl: meta.data?.publicBaseUrl })}
        </p>
      )}
      {/* A full page navigation: the API redirects to Entra and back. */}
      <a
        href={signInPath}
        className="rounded-md bg-orange-600 px-4 py-2 text-center font-medium text-white hover:bg-orange-700 focus:ring-2 focus:ring-orange-500 focus:ring-offset-2 focus:outline-none"
      >
        Sign in with Microsoft
      </a>
      {meta.isSuccess && (
        <p className="text-sm text-stone-500">
          Server version <span className="font-mono text-stone-900">{meta.data.version}</span>
        </p>
      )}
    </main>
  );
}
