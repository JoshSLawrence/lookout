import { queryOptions } from "@tanstack/react-query";

import { UnauthorizedError, api, setCsrfToken } from "./client";

export const metaQuery = queryOptions({
  queryKey: ["meta"],
  queryFn: async () => {
    const { data, response } = await api.GET("/api/v1/meta");
    if (!data) {
      throw new Error(`GET /api/v1/meta failed with HTTP ${String(response.status)}`);
    }
    return data;
  },
});

/** The signed-in Account. Fails with UnauthorizedError when nobody is. */
export const meQuery = queryOptions({
  queryKey: ["me"],
  queryFn: async () => {
    const { data, response } = await api.GET("/api/v1/me");
    if (response.status === 401) {
      setCsrfToken(undefined);
      throw new UnauthorizedError();
    }
    if (!data) {
      throw new Error(`GET /api/v1/me failed with HTTP ${String(response.status)}`);
    }
    setCsrfToken(data.csrfToken);
    return data;
  },
  // Retrying won't sign anyone in.
  retry: (failures, error) => !(error instanceof UnauthorizedError) && failures < 3,
});

/** Ends the session server-side. */
export async function signOut() {
  const { response } = await api.POST("/api/v1/auth/logout");
  // 401: the session had already ended.
  if (!response.ok && response.status !== 401) {
    throw new Error(
      `Sign-out failed with HTTP ${String(response.status)}. Reload the page and try again.`,
    );
  }
  setCsrfToken(undefined);
}
