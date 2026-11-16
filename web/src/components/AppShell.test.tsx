import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { describe, expect, it } from "vitest";

import { CSRF_HEADER } from "../api/client";
import { meQuery } from "../api/queries";
import { browser } from "../signIn";
import { handlers, testMe } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("AppShell", () => {
  it("signs in straight away someone who isn't signed in", async () => {
    server.use(handlers.getMeUnauthorized(), handlers.getMeta());
    renderApp("/account");
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/sign-in");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/login");
  });

  it("forgets the automatic sign-in once it has worked", async () => {
    server.use(handlers.getMe(), handlers.myInvitations());
    sessionStorage.setItem("lookout.autoSignInAt", String(Date.now()));
    renderApp("/account");
    expect(await screen.findByRole("heading", { name: "Account" })).toBeInTheDocument();
    expect(sessionStorage.length).toBe(0);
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

  it("signs out to the signed-out page, which doesn't sign straight back in", async () => {
    server.use(handlers.getMe(), handlers.getMeta(), handlers.myInvitations(), handlers.signOut());
    renderApp("/account");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));

    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(window.location.search).toBe("?signedOut=true");
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("doesn't sign straight back in when a request finds the session gone during Sign out", async () => {
    let release = () => {};
    const released = new Promise<void>((resolve) => {
      release = resolve;
    });
    let signingOut = false;
    server.use(
      handlers.getMe(),
      handlers.getMeta(),
      handlers.myInvitations(),
      http.post("*/api/v1/auth/logout", async () => {
        signingOut = true;
        await released;
        return new HttpResponse(null, { status: 204 });
      }),
    );
    const { queryClient } = renderApp("/account");
    await userEvent.click(await screen.findByRole("button", { name: "Sign out" }));
    await waitFor(() => {
      expect(signingOut).toBe(true);
    });

    // The API has ended the session, and a background refetch finds it
    // gone before sign-out's own navigation.
    server.use(handlers.getMeUnauthorized());
    await queryClient.refetchQueries({ queryKey: meQuery.queryKey });
    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();

    release();
    await waitFor(() => {
      expect(window.location.search).toBe("?signedOut=true");
    });
    expect(screen.getByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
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

    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    await waitFor(() => {
      expect(sent).toEqual([testMe.csrfToken]);
    });
  });
});
