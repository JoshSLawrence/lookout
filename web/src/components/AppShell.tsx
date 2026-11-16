import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate } from "@tanstack/react-router";

import { meQuery, signOut } from "../api/queries";

/** The frame around every signed-in page. */
export function AppShell() {
  const me = useQuery(meQuery);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const signOutMutation = useMutation({
    mutationFn: signOut,
    onSuccess: async () => {
      queryClient.clear();
      await navigate({ to: "/sign-in" });
    },
  });

  return (
    <div className="min-h-screen">
      <header className="border-b border-stone-200">
        <nav
          aria-label="Main"
          className="mx-auto flex max-w-4xl items-center gap-6 px-6 py-3 text-sm text-stone-700"
        >
          <Link to="/" className="flex items-center gap-2 text-base font-semibold text-stone-900">
            <img src="/favicon.svg" alt="" width={24} height={24} />
            Lookout
          </Link>
          <Link to="/account" className="hover:text-stone-900 [&.active]:font-medium">
            Account
          </Link>
          <span className="ml-auto">{me.data?.account.displayName}</span>
          <button
            type="button"
            onClick={() => {
              signOutMutation.mutate();
            }}
            disabled={signOutMutation.isPending}
            className="rounded-md border border-stone-300 px-3 py-1 hover:bg-stone-100 disabled:opacity-50"
          >
            Sign out
          </button>
        </nav>
      </header>
      {signOutMutation.isError && (
        <p role="alert" className="mx-auto max-w-4xl px-6 pt-4 text-sm text-red-700">
          {signOutMutation.error.message}
        </p>
      )}
      <Outlet />
    </div>
  );
}
