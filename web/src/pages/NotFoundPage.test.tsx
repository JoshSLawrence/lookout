import { act, screen, waitFor, within } from "@testing-library/react";
import { HttpResponse, http } from "msw/http";
import { afterEach, describe, expect, it, vi } from "vitest";

import { browser } from "../signIn";
import { contoso, handlers, testMe, testMeWithOrgs } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

/** Answers GET /api/v1/me with 500, always, and counts the requests. */
function meFails() {
  let count = 0;
  server.use(
    http.get("*/api/v1/me", () => {
      count++;
      return HttpResponse.json({ code: "internal", message: "pq: no" }, { status: 500 });
    }),
  );
  return () => count;
}

/** Lets seconds pass on the fake clock, with the requests sent meanwhile answered. */
async function pass(seconds: number) {
  for (let i = 0; i < seconds; i++) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1_000);
      for (let turn = 0; turn < 10; turn++) await new Promise((r) => setImmediate(r));
    });
  }
}

describe("an address Lookout has no page at", () => {
  it.each([
    "/o/contoso/nowhere",
    "/o/contoso/nowhere/at/all",
    "/o/contoso/teams/7e7e7e7e-0000-4000-8000-000000000001/nowhere",
    "/o/contoso/app-registrations/c1c1c1c1-0000-4000-8000-000000000001/bindings/b1/nowhere",
    // Under pages that frame others, so it's never inside their layouts.
    "/o/contoso/email/nowhere",
    // A Key Vault connection's page is at /key-vaults/connections/<id>.
    "/o/contoso/key-vaults/connections/c1c1c1c1-0000-4000-8000-000000000001/nowhere",
  ])("says so in the Organization's shell at %s", async (path) => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
    renderApp(path);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Page not found" }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    const main = screen.getByRole("main");
    expect(within(main).getByRole("alert")).toHaveTextContent(
      "Lookout has no page at this address. Check the link, or go to the Overview.",
    );
    expect(within(main).getByRole("link", { name: "Overview" })).toHaveAttribute(
      "href",
      "/o/contoso",
    );
    expect(
      within(screen.getByRole("navigation", { name: "Breadcrumb" })).getByText("Page not found"),
    ).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("navigation", { name: "Organization" })).toBeInTheDocument();
  });

  it.each(["/nowhere", "/account/nowhere", "/platform/nowhere"])(
    "points to the Default Organization's Overview at %s",
    async (path) => {
      server.use(handlers.getMe(testMeWithOrgs));
      renderApp(path);
      expect(
        await screen.findByRole("heading", { level: 1, name: "Page not found" }),
      ).toBeInTheDocument();
      expect(
        within(screen.getByRole("main")).getByRole("link", { name: "Overview" }),
      ).toHaveAttribute("href", "/o/contoso");
      expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument();
    },
  );

  // No route matches an address that can't be decoded.
  it.each(["/o/contoso/%FF", "/o/%FF", "/%FF", "/o/contoso/teams/%FF/x"])(
    "says so in the shell at %s, which can't be decoded",
    async (path) => {
      server.use(handlers.getMe(testMeWithOrgs));
      renderApp(path);
      expect(
        await screen.findByRole("heading", { level: 1, name: "Page not found" }),
      ).toBeInTheDocument();
      expect(screen.getAllByRole("main")).toHaveLength(1);
      expect(screen.getAllByRole("navigation", { name: "Main" })).toHaveLength(1);
      expect(
        within(screen.getByRole("main")).getByRole("link", { name: "Overview" }),
      ).toHaveAttribute("href", "/o/contoso");
    },
  );

  describe("when the session can't be read", () => {
    afterEach(() => {
      vi.useRealTimers();
      vi.restoreAllMocks();
    });

    it.each(["/nowhere", "/o/contoso/%FF"])(
      "gives up and says something went wrong at %s",
      async (path) => {
        // React logs the error it catches.
        vi.spyOn(console, "error").mockImplementation(() => undefined);
        vi.spyOn(console, "warn").mockImplementation(() => undefined);
        vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
        const requests = meFails();
        renderApp(path);
        await pass(60);
        expect(
          screen.getByRole("heading", { level: 1, name: "Something went wrong" }),
        ).toBeInTheDocument();
        expect(document.body).not.toHaveTextContent(/pq:/);
        // The first, and three retries.
        expect(requests()).toBe(4);
      },
    );
  });

  it("asks for the session no more often at an address that can't be decoded", async () => {
    const count = async (path: string) => {
      let requests = 0;
      server.use(
        http.get("*/api/v1/me", () => {
          requests++;
          return HttpResponse.json(testMeWithOrgs);
        }),
      );
      const { unmount } = renderApp(path);
      await screen.findByRole("heading", { level: 1, name: "Page not found" });
      await new Promise((resolve) => setTimeout(resolve, 200));
      unmount();
      return requests;
    };
    const atNowhere = await count("/nowhere");
    expect(await count("/o/contoso/%FF")).toBeLessThanOrEqual(atNowhere);
  });

  it("points someone with no Organization to the home page", async () => {
    server.use(handlers.getMe(testMe));
    renderApp("/nowhere");
    expect(await screen.findByRole("link", { name: "Lookout’s home page" })).toHaveAttribute(
      "href",
      "/",
    );
  });

  it.each(["/nowhere", "/%FF"])("is found out only once signed in, at %s", async (path) => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp(path);
    await waitFor(() => {
      expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
        `/api/v1/auth/login?returnTo=${encodeURIComponent(path)}`,
      );
    });
    expect(screen.queryByText("Page not found")).not.toBeInTheDocument();
  });
});
