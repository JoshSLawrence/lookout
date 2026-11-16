import createClient from "openapi-fetch";

import type { components, paths } from "./schema.gen";

export type Meta = components["schemas"]["Meta"];

/**
 * The typed API client, generated from openapi.yaml. The browser only talks
 * to its own origin; the web server proxies /api to the API.
 */
export const api = createClient<paths>({
  baseUrl: window.location.origin,
  // Look fetch up on each call rather than capturing it now, so test
  // interceptors installed after this module loads still apply.
  fetch: (request) => globalThis.fetch(request),
});
