import { QueryClient } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { App } from "../App";
import { handlers } from "../test/handlers";
import { server } from "../test/server";

function renderApp() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<App queryClient={queryClient} />);
}

describe("HomePage", () => {
  it("shows the server version from the API", async () => {
    server.use(handlers.getMeta({ version: "9.8.7" }));
    renderApp();
    expect(await screen.findByText("9.8.7")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Lookout" })).toBeInTheDocument();
  });

  it("says what to check when the API is unreachable", async () => {
    server.use(handlers.getMetaFails(503));
    renderApp();
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Check that the api service is running",
    );
  });
});
