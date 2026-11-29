import { cleanup, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { browser } from "../signIn";
import { handlers } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("SignInPage", () => {
  it("starts sign-in straight away", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in");
    expect(await screen.findByText("Signing you in…")).toBeInTheDocument();
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/login");
  });

  it("doesn't start sign-in again within a minute, so it can't loop", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in");
    await screen.findByText("Signing you in…");
    cleanup();

    // Sign-in came back without a session, for whatever reason.
    renderApp("/sign-in");
    const link = await screen.findByRole("link", { name: "Sign in with Microsoft" });
    expect(link).toHaveAttribute("href", "/api/v1/auth/login");
    expect(screen.getByRole("heading", { name: "Sign in to Lookout" })).toBeInTheDocument();
    expect(browser.replace).toHaveBeenCalledOnce();
  });

  it("starts sign-in returning to the page it came from", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?returnTo=%2Fo%2Fcontoso%2Fteams");
    await screen.findByText("Signing you in…");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith(
      "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso%2Fteams",
    );
    cleanup();

    // The button returns there too.
    renderApp("/sign-in?returnTo=%2Fo%2Fcontoso%2Fteams");
    const link = await screen.findByRole("link", { name: "Sign in with Microsoft" });
    expect(link).toHaveAttribute("href", "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso%2Fteams");
  });

  it.each([
    ["an absolute URL", "https%3A%2F%2Fevil.example%2F"],
    ["a scheme-relative URL", "%2F%2Fevil.example"],
    ["a backslash", "%2F%5Cevil.example"],
    ["a tab before slashes", "%2F%09%2Fevil.example"],
    ["the API", "%2Fapi%2Fv1%2Fauth%2Flogout"],
    ["the sign-in page", "%2Fsign-in"],
    ["the home page", "%2F"],
    ["a relative path", "o%2Fcontoso"],
  ])("drops a return-to page that's %s", async (_, returnTo) => {
    server.use(handlers.getMeta());
    renderApp(`/sign-in?returnTo=${returnTo}`);
    await screen.findByText("Signing you in…");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/login");
  });

  it("starts sign-in again after a minute", async () => {
    server.use(handlers.getMeta());
    sessionStorage.setItem("lookout.autoSignInAt", String(Date.now() - 61_000));
    renderApp("/sign-in");
    await screen.findByText("Signing you in…");
    expect(browser.replace).toHaveBeenCalledExactlyOnceWith("/api/v1/auth/login");
  });

  it("shows the sign-in page when sessionStorage is blocked", async () => {
    server.use(handlers.getMeta());
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new DOMException("blocked", "SecurityError");
    });
    renderApp("/sign-in");
    expect(await screen.findByRole("heading", { name: "Sign in to Lookout" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("says so after Sign out, and doesn't sign straight back in", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?signedOut=true");
    expect(await screen.findByRole("heading", { name: "You’re signed out" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toHaveAttribute(
      "href",
      "/api/v1/auth/login",
    );
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("says Lookout's sign-in is approved after an admin-consent link, without signing in", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?notice=sign_in_approved");
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Lookout’s sign-in is approved for your organization",
    );
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("shows the Lookout mark", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?signedOut=true");
    await screen.findByRole("heading", { name: "You’re signed out" });
    expect(screen.getByTestId("brand-mark")).toHaveAttribute("data-palette-mark", "tidewater");
  });

  it("shows the mark in the colour scheme's own colours", async () => {
    document.documentElement.dataset.palette = "evergreen";
    server.use(handlers.getMeta());
    renderApp("/sign-in?signedOut=true");
    await screen.findByRole("heading", { name: "You’re signed out" });
    expect(screen.getByTestId("brand-mark")).toHaveAttribute("data-palette-mark", "evergreen");
    delete document.documentElement.dataset.palette;
  });

  it("keeps an error on screen instead of signing in again", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=expired");
    expect(await screen.findByRole("alert")).toHaveTextContent("Your sign-in took too long");
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("keeps the return-to page after a failed sign-in, so trying again returns there", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=tenant_not_registered&returnTo=%2Fo%2Fcontoso%2Fteams");
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toHaveAttribute(
      "href",
      "/api/v1/auth/login?returnTo=%2Fo%2Fcontoso%2Fteams",
    );
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("names the public URL when the sign-in cookie went missing", async () => {
    server.use(
      handlers.getMeta({ publicBaseUrl: "https://lookout.contoso.example", projectLinks: true }),
    );
    renderApp("/sign-in?error=attempt_cookie_missing");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("your browser didn’t send back the cookie");
    expect(
      await screen.findByText(/Open Lookout at https:\/\/lookout\.contoso\.example and sign in/),
    ).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
  });

  it("tells someone from an unregistered Entra tenant what to do", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=tenant_not_registered");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Ask an Organization admin to invite you",
    );
  });

  it("tells a guest to use their home organization account", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=guest_account");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Sign in with your home organization’s work or school account",
    );
  });

  it("explains a personal Microsoft account", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=personal_account");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Sign in with your work or school account",
    );
  });

  it("says how long to wait after too many sign-in attempts", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=too_many_attempts&retryAfter=12");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Too many sign-in attempts from your network in a short time. Wait 12 seconds, then sign in again.",
    );
    // Starting sign-in again would only be refused again.
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
    expect(browser.replace).not.toHaveBeenCalled();
    expect(sessionStorage.getItem("lookout.autoSignInAt")).toBeNull();
  });

  it("says to wait a minute when it doesn't know how long", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=too_many_attempts&retryAfter=soon");
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Wait a minute, then sign in again.",
    );
  });

  it("falls back to a generic message for an unknown reason", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=something_new");
    expect(await screen.findByRole("alert")).toHaveTextContent("Sign-in failed. Try again.");
  });

  it("links to the source code and a bug report, without the version", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?signedOut=true");
    const source = await screen.findByRole("link", { name: "Source code (opens in a new tab)" });
    const bug = screen.getByRole("link", { name: "Report a bug (opens in a new tab)" });
    expect(source).toHaveAttribute("href", "https://github.com/JoshSLawrence/lookout-v3");
    // Nobody is signed in, so the version stays out of the link too.
    expect(bug).toHaveAttribute(
      "href",
      "https://github.com/JoshSLawrence/lookout-v3/issues/new?template=bug_report.yml",
    );
    for (const link of [source, bug]) {
      expect(link).toHaveAttribute("target", "_blank");
      expect(link.getAttribute("rel")?.split(" ")).toEqual(
        expect.arrayContaining(["noreferrer", "noopener"]),
      );
    }
  });

  it("never shows the server version", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?signedOut=true");
    await screen.findByRole("link", { name: "Source code (opens in a new tab)" });
    expect(screen.queryByText(/version/i)).not.toBeInTheDocument();
  });

  it("leaves the links out when the deployment turns them off", async () => {
    server.use(handlers.getMeta({ publicBaseUrl: "http://localhost:3000", projectLinks: false }));
    // This error names the public URL, so it shows once meta has loaded.
    renderApp("/sign-in?error=attempt_cookie_missing");
    expect(
      await screen.findByText(/Open Lookout at http:\/\/localhost:3000 and sign in/),
    ).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Source code/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Report a bug/ })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Sign in with Microsoft" })).toBeInTheDocument();
  });
});
