import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate, useParams } from "@tanstack/react-router";

import { meQuery, signOut } from "../api/queries";
import { clearSignedOut, markSignedOut } from "../signIn";
import { ThemeToggle } from "./ThemeToggle";
import { pageWidth } from "./ui";

/** The frame around every signed-in page. */
export function AppShell() {
  const me = useQuery(meQuery);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const signOutMutation = useMutation({
    // Recorded first, so a request that finds the session gone before the
    // navigation below lands on the signed-out page too.
    mutationFn: () => {
      markSignedOut();
      return signOut();
    },
    onError: clearSignedOut,
    onSuccess: async () => {
      queryClient.clear();
      // The signed-out page, which doesn't sign straight back in.
      await navigate({ to: "/sign-in", search: { signedOut: true } });
    },
  });

  return (
    <div className="min-h-screen">
      <header className="border-b border-border">
        <nav
          aria-label="Main"
          className={`${pageWidth} flex flex-wrap items-center gap-x-6 gap-y-2 py-3 text-sm text-fg-2`}
        >
          <Link to="/" className="flex items-center gap-2 text-base font-semibold text-fg">
            <img src="/favicon.svg" alt="" width={24} height={24} />
            Lookout
          </Link>
          <OrganizationSwitcher />
          {me.data?.isPlatformOperator && (
            <Link to="/platform" className="whitespace-nowrap hover:text-fg [&.active]:font-medium">
              Operator console
            </Link>
          )}
          <Link to="/account" className="hover:text-fg [&.active]:font-medium">
            Account
          </Link>
          <div className="ml-auto flex items-center gap-x-6">
            {/* For now; it moves to the Account menu with the sidebar (#65). */}
            <ThemeToggle />
            {/* The Account page shows it too, so it makes way on narrow screens. */}
            <span className="hidden whitespace-nowrap lg:inline">
              {me.data?.account.displayName}
            </span>
            <button
              type="button"
              onClick={() => {
                signOutMutation.mutate();
              }}
              disabled={signOutMutation.isPending}
              className="rounded-md border border-border-strong px-3 py-1 whitespace-nowrap hover:bg-surface-2 disabled:opacity-50"
            >
              Sign out
            </button>
          </div>
        </nav>
      </header>
      {signOutMutation.isError && (
        <p role="alert" className={`${pageWidth} pt-4 text-sm text-danger`}>
          {signOutMutation.error.message}
        </p>
      )}
      <Outlet />
    </div>
  );
}

/**
 * Moves between the Account's Organizations. It shows the Organization in
 * the URL, or else the Default Organization.
 */
function OrganizationSwitcher() {
  const me = useQuery(meQuery);
  const navigate = useNavigate();
  const { orgSlug } = useParams({ strict: false });
  const orgs = me.data?.organizations ?? [];
  if (orgs.length === 0) return null;

  const current = orgSlug ?? me.data?.defaultOrganizationSlug ?? "";
  return (
    <select
      aria-label="Organization"
      value={orgs.some((o) => o.slug === current) ? current : ""}
      onChange={(e) => {
        void navigate({ to: "/o/$orgSlug", params: { orgSlug: e.target.value } });
      }}
      className="max-w-48 rounded-md border border-border-strong bg-surface px-2 py-1 text-sm text-fg"
    >
      {!orgs.some((o) => o.slug === current) && (
        <option value="" disabled>
          Choose an Organization
        </option>
      )}
      {orgs.map((o) => (
        <option key={o.slug} value={o.slug}>
          {o.name}
        </option>
      ))}
    </select>
  );
}
