import { useQuery } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";

import { metaQuery } from "../api/queries";
import { signInErrorMessage } from "../signInErrors";

export function SignInPage() {
  const { error } = useSearch({ from: "/sign-in" });
  const meta = useQuery(metaQuery);

  return (
    <main className="mx-auto flex min-h-screen max-w-md flex-col justify-center gap-6 px-6">
      <img src="/icon-192.png" alt="" width={64} height={64} />
      <h1 className="text-3xl font-semibold tracking-tight text-fg">Sign in to Lookout</h1>
      <p className="text-fg-2">
        Sign in with your work or school Microsoft account. You need an Invitation to a Lookout
        Organization, or to be a member of one already.
      </p>
      {error !== undefined && (
        <p role="alert" className="rounded-md bg-danger-soft px-4 py-3 text-sm text-danger-soft-fg">
          {signInErrorMessage(error)}
        </p>
      )}
      {/* A full page navigation: the API redirects to Entra and back. */}
      <a
        href="/api/v1/auth/login"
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
