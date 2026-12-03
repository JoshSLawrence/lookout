import { HttpResponse, http } from "msw/http";
import { beforeEach, describe, expect, it } from "vitest";

import { handlers, testMe } from "../test/handlers";
import { server } from "../test/server";
import { CSRF_HEADER, api, setCsrfToken } from "./client";

describe("api client CSRF protection", () => {
  beforeEach(() => {
    setCsrfToken(undefined);
  });

  it("sends the session's CSRF token on state-changing requests", async () => {
    const sent: (string | null)[] = [];
    server.use(handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))));
    setCsrfToken("known-token");
    await api.POST("/api/v1/auth/logout");
    expect(sent).toEqual(["known-token"]);
  });

  it("fetches the token first when the app hasn't loaded it", async () => {
    const sent: (string | null)[] = [];
    server.use(
      handlers.getMe(),
      handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))),
    );
    await api.POST("/api/v1/auth/logout");
    expect(sent).toEqual([testMe.csrfToken]);
  });

  it("sends none when it can't fetch the token", async () => {
    const sent: (string | null)[] = [];
    server.use(
      http.get("*/api/v1/me", () => new HttpResponse(null, { status: 401 })),
      handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))),
    );
    await api.POST("/api/v1/auth/logout");
    expect(sent).toEqual([null]);
  });

  it("doesn't send it on reads", async () => {
    let header: string | null = "unset";
    server.use(
      http.get("*/api/v1/meta", ({ request }) => {
        header = request.headers.get(CSRF_HEADER);
        return HttpResponse.json({ version: "1" });
      }),
    );
    setCsrfToken("known-token");
    await api.GET("/api/v1/meta");
    expect(header).toBeNull();
  });
});
