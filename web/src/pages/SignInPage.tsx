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
        <p className="text-fg-2">Signing you in…</p>
      </main>
    );
  }

  return (
    <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 px-6">
      <img src="/icon-192.png" alt="" width={64} height={64} />
      <h1 className="text-3xl font-semibold tracking-tight text-fg">
        {signedOut ? "You’re signed out" : "Sign in to Lookout"}
      </h1>
      <p className="text-fg-2">
        Sign in with your work or school Microsoft account. You need an Invitation to a Lookout
        Organization, or to be a member of one already.
      </p>
      {error !== undefined && (
        <p role="alert" className="rounded-md bg-danger-soft px-4 py-3 text-sm text-danger-soft-fg">
          {signInErrorMessage(error, { retryAfter, publicBaseUrl: meta.data?.publicBaseUrl })}
        </p>
      )}
      {/* A full page navigation: the API redirects to Entra and back. */}
      <a
        href={signInPath}
        className="rounded-md bg-accent px-4 py-2 text-center font-medium text-accent-fg hover:bg-accent-hover"
      >
        Sign in with Microsoft
      </a>
      {meta.isSuccess && (
        <p className="text-sm text-fg-3">
          Server version <span className="font-mono text-fg">{meta.data.version}</span>
        </p>
      )}
    </main>
  );
}
