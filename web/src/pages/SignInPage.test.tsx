import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { handlers } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("SignInPage", () => {
  it("starts sign-in at the API", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in");
    const link = await screen.findByRole("link", { name: "Sign in with Microsoft" });
    expect(link).toHaveAttribute("href", "/api/v1/auth/login");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows the Lookout mark", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in");
    await screen.findByRole("heading", { name: "Sign in to Lookout" });
    expect(screen.getByRole("presentation")).toHaveAttribute("src", "/icon-192.png");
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

  it("falls back to a generic message for an unknown reason", async () => {
    server.use(handlers.getMeta());
    renderApp("/sign-in?error=something_new");
    expect(await screen.findByRole("alert")).toHaveTextContent("Sign-in failed. Try again.");
  });
});
