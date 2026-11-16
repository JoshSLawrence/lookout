import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { UnauthorizedError } from "./api/client";
import { createAppRouter } from "./router";

export function App({ queryClient }: { queryClient: QueryClient }) {
  const [router] = useState(() => createAppRouter(queryClient));

  // Any query that finds the session gone, because it expired or was
  // revoked, sends the browser to the sign-in page. Not when it's already
  // there: that would start sign-in again after Sign out.
  useEffect(
    () =>
      queryClient.getQueryCache().subscribe((event) => {
        if (event.type === "updated" && event.action.type === "error") {
          if (
            event.action.error instanceof UnauthorizedError &&
            router.state.location.pathname !== "/sign-in"
          ) {
            void router.navigate({ to: "/sign-in" });
          }
        }
      }),
    [queryClient, router],
  );

  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  );
}
