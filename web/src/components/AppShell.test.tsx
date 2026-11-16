import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../api/client";
import { handlers, testMe } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("AppShell", () => {
  it("sends someone who isn't signed in to the sign-in page", async () => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp("/account");
    expect(await screen.findByRole("heading", { name: "Sign in to Lookout" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/sign-in");
  });

  it("shows the Account page to someone signed in", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    renderApp("/account");
    expect(await screen.findByRole("heading", { name: "Account" })).toBeInTheDocument();
    expect(screen.getByText(testMe.account.entraObjectId)).toBeInTheDocument();
    expect(screen.getByText("Platform operator")).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toHaveTextContent(
      testMe.account.displayName,
    );
  });

  it("shows the Lookout mark beside the wordmark, linking home", async () => {
    server.use(handlers.getMe());
    renderApp("/account");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    const home = within(nav).getByRole("link", { name: "Lookout" });
    expect(home).toHaveAttribute("href", "/");
    expect(within(home).getByRole("presentation")).toHaveAttribute("src", "/favicon.svg");
  });

  it("signs out with the session's CSRF token", async () => {
    const sent: (string | null)[] = [];
    server.use(
      handlers.getMe(),
      handlers.getMeta(),
      handlers.myInvitations(),
      handlers.signOut((request) => sent.push(request.headers.get(CSRF_HEADER))),
    );
    renderApp("/account");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));

    expect(await screen.findByRole("heading", { name: "Sign in to Lookout" })).toBeInTheDocument();
    await waitFor(() => {
      expect(sent).toEqual([testMe.csrfToken]);
    });
  });
});
