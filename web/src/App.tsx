import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { UnauthorizedError } from "./api/client";
import { ToastProvider } from "./components/ui";
import { createAppRouter } from "./router";
import { returnToPath, signedOutHere } from "./signIn";

export function App({ queryClient }: { queryClient: QueryClient }) {
  const [router] = useState(() => createAppRouter(queryClient));

  // Any query that finds the session gone, because it expired or was
  // revoked, sends the browser to the sign-in page. Not when it's already
  // there: that would start sign-in again after Sign out. During and after
  // Sign out, it's the signed-out page, which doesn't sign straight back in.
  // Either way, signing in again returns to the page.
  useEffect(
    () =>
      queryClient.getQueryCache().subscribe((event) => {
        if (event.type === "updated" && event.action.type === "error") {
          if (
            event.action.error instanceof UnauthorizedError &&
            router.state.location.pathname !== "/sign-in"
          ) {
            const { pathname, searchStr } = router.state.location;
            void router.navigate({
              to: "/sign-in",
              search: {
                signedOut: signedOutHere() ? true : undefined,
                returnTo: returnToPath(pathname + searchStr),
              },
            });
          }
        }
      }),
    [queryClient, router],
  );

  return (
    <QueryClientProvider client={queryClient}>
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>
    </QueryClientProvider>
  );
}
