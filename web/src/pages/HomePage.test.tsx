import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { handlers, testMe } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

// testMe without the Platform operator's access: an ordinary person with no
// Organizations.
const newcomer = { ...testMe, isPlatformOperator: false };

describe("HomePage", () => {
  it("points a Platform operator with no Organizations to the operator console", async () => {
    server.use(handlers.getMe(), handlers.getMeta());
    renderApp("/");
    expect(await screen.findByRole("link", { name: "operator console" })).toHaveAttribute(
      "href",
      "/platform",
    );
    expect(window.location.pathname).toBe("/");
  });

  it("sends anyone else with no Organizations to their Account page, in place", async () => {
    server.use(handlers.getMe(newcomer), handlers.myInvitations());
    const entries = window.history.length;
    renderApp("/");
    expect(
      await screen.findByRole("heading", { level: 1, name: newcomer.account.displayName }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe("/account");
    expect(window.history.length).toBe(entries);
    // With no Invitation either, it says what to do.
    expect(screen.getByText(/Accept an Invitation to join one/)).toBeInTheDocument();
  });

  it("shows the server version from the API", async () => {
    server.use(
      handlers.getMe({ ...testMe, lookoutVersion: "9.8.7" }),
      handlers.getMeta({ publicBaseUrl: "http://localhost:3000", projectLinks: true }),
    );
    renderApp();
    expect(await screen.findByText("9.8.7")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Lookout" })).toBeInTheDocument();
  });

  it("says what to check when the API is unreachable", async () => {
    server.use(handlers.getMe(), handlers.getMetaFails(503));
    renderApp();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Check that the api service is running",
    );
  });
});
