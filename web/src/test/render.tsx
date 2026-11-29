import { QueryClient } from "@tanstack/react-query";
import { render } from "@testing-library/react";

import { App } from "../App";
import { trackQueryClient } from "./queryClients";

/** Renders the whole app at path, with a fresh query cache, which it returns too. */
export function renderApp(path = "/") {
  window.history.replaceState(null, "", path);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  trackQueryClient(queryClient);
  return { ...render(<App queryClient={queryClient} />), queryClient };
}
