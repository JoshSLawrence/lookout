import createClient, { type Middleware } from "openapi-fetch";

import type { components, paths } from "./schema.gen";

export type Meta = components["schemas"]["Meta"];
export type Me = components["schemas"]["Me"];
export type Account = components["schemas"]["Account"];

/** The header that every state-changing request must carry. */
export const CSRF_HEADER = "X-Lookout-CSRF";

/** Thrown when the API answers 401: nobody is signed in. */
export class UnauthorizedError extends Error {
  constructor() {
    super("You're not signed in, or your session has ended. Sign in and try again.");
    this.name = "UnauthorizedError";
  }
}

// The session's CSRF token, from GET /api/v1/me. It lives only in memory:
// never in a cookie scripts can read, or in browser storage.
let csrfToken: string | undefined;

/** Records the session's CSRF token, or forgets it when given undefined. */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token;
}

const safeMethods = new Set(["GET", "HEAD", "OPTIONS"]);

async function fetchCsrfToken(): Promise<string | undefined> {
  const response = await globalThis.fetch(new URL("/api/v1/me", window.location.origin));
  if (!response.ok) return undefined;
  const me = (await response.json()) as Me;
  csrfToken = me.csrfToken;
  return csrfToken;
}

/**
 * Adds the CSRF header to every request that isn't GET, HEAD or OPTIONS,
 * fetching the token first if the app hasn't loaded GET /api/v1/me yet.
 */
export const csrfMiddleware: Middleware = {
  async onRequest({ request }) {
    if (safeMethods.has(request.method)) return undefined;
    const token = csrfToken ?? (await fetchCsrfToken());
    if (token) request.headers.set(CSRF_HEADER, token);
    return request;
  },
};

/**
 * The typed API client, generated from openapi.yaml. The browser only talks
 * to its own origin; the web server proxies /api to the API. The session
 * cookie is HttpOnly, so the browser sends it without scripts ever seeing it.
 */
export const api = createClient<paths>({
  baseUrl: window.location.origin,
  // Look fetch up on each call rather than capturing it now, so test
  // interceptors installed after this module loads still apply.
  fetch: (request) => globalThis.fetch(request),
});
api.use(csrfMiddleware);
