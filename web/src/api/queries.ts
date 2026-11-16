import { queryOptions } from "@tanstack/react-query";

import { api } from "./client";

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
