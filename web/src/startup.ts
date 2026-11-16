import type { QueryClient } from "@tanstack/react-query";

import { api } from "./api/client";
import { metaQuery } from "./api/queries";
import { publicOriginURL } from "./signIn";

/** How long start-up waits for GET /api/v1/meta before rendering anyway. */
export const metaTimeoutMs = 3_000;

/**
 * Where to send the browser before the app starts: the same page on the
 * public base URL, when it was opened at another origin, such as
 * http://127.0.0.1:8080, because sign-in only works there. Undefined means
 * render here: already on the public origin, or the API didn't answer in
 * time, in which case the pages report it. Caches the metadata it reads.
 */
export async function startupRedirect(
  queryClient: QueryClient,
  href: string,
  timeoutMs = metaTimeoutMs,
): Promise<string | undefined> {
  try {
    const { data } = await api.GET("/api/v1/meta", { signal: AbortSignal.timeout(timeoutMs) });
    if (!data) return undefined;
    queryClient.setQueryData(metaQuery.queryKey, data);
    return publicOriginURL(href, data.publicBaseUrl);
  } catch {
    return undefined;
  }
}
