import { QueryClient } from "@tanstack/react-query";
import { HttpResponse, delay, http } from "msw";
import { describe, expect, it } from "vitest";

import { metaQuery } from "./api/queries";
import { startupRedirect } from "./startup";
import { handlers } from "./test/handlers";
import { server } from "./test/server";

const meta = { publicBaseUrl: "https://lookout.contoso.example", projectLinks: true };

describe("startupRedirect", () => {
  it("moves to the same page on the public base URL", async () => {
    server.use(handlers.getMeta(meta));
    const queryClient = new QueryClient();
    expect(await startupRedirect(queryClient, "http://127.0.0.1:8080/account?x=1#top")).toBe(
      "https://lookout.contoso.example/account?x=1",
    );
    expect(queryClient.getQueryData(metaQuery.queryKey)).toEqual(meta);
  });

  it("stays on the public base URL", async () => {
    server.use(handlers.getMeta(meta));
    expect(
      await startupRedirect(new QueryClient(), "https://lookout.contoso.example/account"),
    ).toBeUndefined();
  });

  it("renders anyway when GET /api/v1/meta fails", async () => {
    server.use(handlers.getMetaFails(503));
    expect(
      await startupRedirect(new QueryClient(), "http://127.0.0.1:8080/account"),
    ).toBeUndefined();
  });

  it("renders anyway when GET /api/v1/meta doesn't answer in time", async () => {
    server.use(
      http.get("*/api/v1/meta", async () => {
        await delay("infinite");
        return HttpResponse.json(meta);
      }),
    );
    const started = Date.now();
    expect(
      await startupRedirect(new QueryClient(), "http://127.0.0.1:8080/account", 50),
    ).toBeUndefined();
    expect(Date.now() - started).toBeLessThan(2_000);
  });
});
