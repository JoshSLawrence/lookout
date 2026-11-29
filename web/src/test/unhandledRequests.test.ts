import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import { server } from "./server";
import { expectNoUnhandledRequests, takeUnhandledRequests } from "./unhandledRequests";

// setup.ts's afterEach fails a test with expectNoUnhandledRequests on what
// takeUnhandledRequests returns. These tests take what they make first, so
// that their own afterEach passes.
describe("a request without an MSW handler", () => {
  it("fails, as a network error, rather than going to the network", async () => {
    await expect(fetch("http://localhost/api/v1/example-unhandled")).rejects.toThrow(TypeError);
    takeUnhandledRequests();
  });

  it("is recorded under the test that made it, with its method and URL", async () => {
    await fetch("http://localhost/api/v1/example-unhandled?q=1", { method: "POST" }).catch(
      () => undefined,
    );
    expect(takeUnhandledRequests()).toEqual([
      {
        test: "a request without an MSW handler > is recorded under the test that made it, with its method and URL",
        request: "POST http://localhost/api/v1/example-unhandled?q=1",
      },
    ]);
  });

  it("fails the test, naming the test, the method and the URL", async () => {
    await fetch("http://localhost/api/v1/example-unhandled").catch(() => undefined);
    const unhandled = takeUnhandledRequests();
    expect(() => {
      expectNoUnhandledRequests(unhandled);
    }).toThrow(
      'A request had no MSW handler (#375):\n  • GET http://localhost/api/v1/example-unhandled, made by "a request without an MSW handler > fails the test, naming the test, the method and the URL"',
    );
  });

  it("isn't recorded once a handler answers it, even with an error", async () => {
    server.use(http.get("*/api/v1/example-handled", () => HttpResponse.error()));
    await expect(fetch("http://localhost/api/v1/example-handled")).rejects.toThrow(TypeError);
    expect(takeUnhandledRequests()).toEqual([]);
    expect(() => {
      expectNoUnhandledRequests([]);
    }).not.toThrow();
  });
});
