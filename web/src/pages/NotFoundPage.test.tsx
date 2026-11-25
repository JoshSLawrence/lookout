import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { browser } from "../signIn";
import { contoso, handlers, testMe, testMeWithOrgs } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("an address Lookout has no page at", () => {
  it.each([
    "/o/contoso/nowhere",
    "/o/contoso/nowhere/at/all",
    "/o/contoso/teams/7e7e7e7e-0000-4000-8000-000000000001/nowhere",
    "/o/contoso/app-registrations/c1c1c1c1-0000-4000-8000-000000000001/bindings/b1/nowhere",
    // Under pages that frame others, so it's never inside their layouts.
    "/o/contoso/email/nowhere",
    "/o/contoso/key-vaults/connections/nowhere",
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
