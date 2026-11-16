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

/** MSW handlers whose responses are typed from the generated client. */
export const handlers = {
  getMeta: (body: ResponseBody<"/api/v1/meta", "get", 200> = { version: "1.2.3" }) =>
    http.get(apiPath("/api/v1/meta"), () => HttpResponse.json(body)),

  getMetaFails: (status = 503) =>
    http.get(apiPath("/api/v1/meta"), () => new HttpResponse(null, { status })),
};
