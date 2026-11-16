import { HttpResponse, http } from "msw/http";

import type { paths } from "../api/schema.gen";

/** The JSON body an operation returns with a given status, from openapi.yaml. */
export type ResponseBody<
  Path extends keyof paths,
  Method extends "get" | "post" | "put" | "patch" | "delete",
  Status extends number,
> = paths[Path][Method] extends {
  responses: { [S in Status]: { content: { "application/json": infer Body } } };
}
  ? Body
  : never;

/** Matches an API path on any origin. */
function apiPath(path: keyof paths): string {
  return `*${path}`;
}

type Me = ResponseBody<"/api/v1/me", "get", 200>;

/** A signed-in Platform operator, as GET /api/v1/me returns it. */
export const testMe: Me = {
  account: {
    id: "0e1d2c3b-4a59-4687-9a1b-2c3d4e5f6a7b",
    entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
    entraObjectId: "bbbbbbbb-2222-4222-8222-222222222222",
    displayName: "Avery Operator",
    email: "avery@contoso.example",
    username: "avery@contoso.example",
    lastSignInAt: "2026-11-15T12:00:00Z",
  },
  isPlatformOperator: true,
  csrfToken: "test-csrf-token",
};

const unauthorized: ResponseBody<"/api/v1/me", "get", 401> = {
  code: "unauthorized",
  message: "You're not signed in, or your session has ended. Sign in and try again.",
};

/** MSW handlers whose responses are typed from the generated client. */
export const handlers = {
  getMeta: (body: ResponseBody<"/api/v1/meta", "get", 200> = { version: "1.2.3" }) =>
    http.get(apiPath("/api/v1/meta"), () => HttpResponse.json(body)),

  getMetaFails: (status = 503) =>
    http.get(apiPath("/api/v1/meta"), () => new HttpResponse(null, { status })),

  getMe: (body: Me = testMe) => http.get(apiPath("/api/v1/me"), () => HttpResponse.json(body)),

  getMeUnauthorized: () =>
    http.get(apiPath("/api/v1/me"), () => HttpResponse.json(unauthorized, { status: 401 })),

  /** Calls onRequest with each sign-out request, then answers 204. */
  signOut: (onRequest: (request: Request) => void = () => undefined) =>
    http.post(apiPath("/api/v1/auth/logout"), ({ request }) => {
      onRequest(request);
      return new HttpResponse(null, { status: 204 });
    }),
};
