import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { handlers, testMe } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

describe("HomePage", () => {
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
