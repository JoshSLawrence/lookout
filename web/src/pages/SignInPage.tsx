import { useQuery } from "@tanstack/react-query";
import { useRouteContext, useSearch } from "@tanstack/react-router";
import { LoaderCircle } from "lucide-react";
import type { ReactNode } from "react";

import { metaQuery } from "../api/queries";
import { Callout, buttonStyles, cx, linkStyles } from "../components/ui";
import { bugReportURL, projectLinks } from "../projectLinks";
import { signInURL } from "../signIn";
import { signInErrorMessage } from "../signInErrors";

/** The page, outside the shell: one card, centred on the page background. */
function Centred({ children }: { children: ReactNode }) {
  return (
    <main className="flex min-h-dvh items-center justify-center bg-bg px-4 py-10">
      <div className="w-full max-w-[420px] rounded-lg border border-border bg-surface px-6 py-7 text-fg shadow-md min-[480px]:px-8">
        {children}
      </div>
    </main>
  );
}

export function SignInPage() {
  const { error, retryAfter, signedOut, notice, returnTo } = useSearch({ from: "/sign-in" });
  const signingIn = useRouteContext({ from: "/sign-in", select: (c) => c.signingIn });
  const meta = useQuery(metaQuery);

  // The browser is already on its way to sign in.
  if (signingIn) {
    return (
      <Centred>
        <p className="flex items-center justify-center gap-2 text-fg-2">
          <LoaderCircle aria-hidden size={16} className="shrink-0 animate-spin" />
          Signing you in…
        </p>
      </Centred>
    );
  }

  return (
    <Centred>
      <img
        src="/icon-192.png"
        alt=""
        width={56}
        height={56}
        className="rounded-[12px] outline-1 -outline-offset-1 outline-mark-edge"
      />
      <h1 className="mt-5 text-title">{signedOut ? "You’re signed out" : "Sign in to Lookout"}</h1>
      <p className="mt-2 text-fg-2">
        Sign in with your work or school Microsoft account. You need an Invitation to a Lookout
        Organization, or to be a member of one already.
      </p>
      {notice === "sign_in_approved" && error === undefined && (
        <Callout tone="success" role="status" className="mt-5">
          <p>
            Lookout’s sign-in is approved for your organization, so its people no longer need an
            admin to approve it. They still need an Invitation, or their Entra tenant registered to
            an Organization that lets its users sign in.
          </p>
        </Callout>
      )}
      {error !== undefined && (
        <Callout tone="danger" className="mt-5">
          <p>
            {signInErrorMessage(error, { retryAfter, publicBaseUrl: meta.data?.publicBaseUrl })}
          </p>
        </Callout>
      )}
      {/* A full page navigation: the API redirects to Entra and back. */}
      <a href={signInURL(returnTo)} className={cx(buttonStyles("primary"), "mt-6 w-full")}>
        Sign in with Microsoft
      </a>
      {/* No version here: it's for signed-in people only, in the Help menu. */}
      {meta.data?.projectLinks === true && (
        // Flex items, so no link's underline runs on under the space before
        // its hidden text.
        <p className="mt-6 flex flex-wrap gap-1.5 border-t border-border pt-4 text-xs text-fg-3">
          <a
            href={projectLinks.source}
            target="_blank"
            rel="noreferrer noopener"
            className={linkStyles}
          >
            Source code <span className="sr-only">(opens in a new tab)</span>
          </a>
          <span aria-hidden>·</span>
          <a
            href={bugReportURL(undefined)}
            target="_blank"
            rel="noreferrer noopener"
            className={linkStyles}
          >
            Report a bug <span className="sr-only">(opens in a new tab)</span>
          </a>
        </p>
      )}
    </Centred>
  );
}
