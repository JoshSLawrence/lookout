import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw/http";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { browser } from "../signIn";
import { contoso, handlers, testMeWithOrgs } from "../test/handlers";
import { renderApp } from "../test/render";
import { server } from "../test/server";

const secret = "Bearer eyJhbGciOiJub25lIn0 at fetchMe (queries.ts:99)";

beforeEach(() => {
  // React and the router log the errors they catch.
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  vi.spyOn(console, "warn").mockImplementation(() => undefined);
});
afterEach(() => {
  vi.mocked(console.error).mockRestore();
  vi.mocked(console.warn).mockRestore();
});

/** What the page says, with nothing of the error itself. */
async function expectError() {
  const alert = await screen.findByRole("alert");
  expect(alert).toHaveTextContent(/^Lookout couldn’t show this page\. ?Reload it to try again\./);
  expect(alert).toHaveTextContent(/tell whoever runs this Lookout/);
  expect(document.body).not.toHaveTextContent(/Bearer|queries\.ts|TypeError|undefined/);
  return alert;
}

describe("a page that fails", () => {
  // e2e/shell.spec.ts has GET /api/v1/me answering 500, which takes retries.
  it("says so without the shell when the session can't be read, and reloads", async () => {
    const reload = vi.spyOn(browser, "reload").mockImplementation(() => undefined);
    server.use(http.get("*/api/v1/me", () => HttpResponse.json({ account: { name: secret } })));
    renderApp("/o/contoso");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Something went wrong" }),
    ).toBeInTheDocument();
    const alert = await expectError();
    expect(screen.queryByRole("navigation", { name: "Main" })).not.toBeInTheDocument();

    await userEvent.tab();
    const button = within(alert).getByRole("button", { name: "Reload" });
    expect(button).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    expect(reload).toHaveBeenCalledOnce();
    reload.mockRestore();
  });

  it("says so in the shell when its data is malformed, and goes when another page opens", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [] }),
      http.get("*/api/v1/orgs/contoso/members", () =>
        HttpResponse.json({ members: [{ account: null }], message: secret }),
      ),
      http.get("*/api/v1/orgs/contoso/invitations", () => HttpResponse.json({ invitations: [] })),
    );
    renderApp("/o/contoso/members");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Something went wrong" }),
    ).toBeInTheDocument();
    await expectError();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getAllByRole("main")).toHaveLength(1);

    const nav = screen.getByRole("navigation", { name: "Organization" });
    await userEvent.click(within(nav).getByRole("link", { name: "Entra tenants" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Entra tenants" })).toBeVisible();
    await waitFor(() => {
      expect(screen.queryByText("Lookout couldn’t show this page.")).not.toBeInTheDocument();
    });
  });

  it("says so in the shell on a Rotation binding's page", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [] }),
      http.get("*/api/v1/orgs/contoso/app-registrations/:id", () =>
        HttpResponse.json({ appRegistration: { displayName: "Payroll API" } }),
      ),
      http.get("*/api/v1/orgs/contoso/app-registrations/:id/bindings/:bindingId", () =>
        HttpResponse.json({ message: secret }),
      ),
      http.get("*/api/v1/orgs/contoso/defaults", () => HttpResponse.json({})),
    );
    renderApp("/o/contoso/app-registrations/a1/bindings/b1");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Something went wrong" }),
    ).toBeInTheDocument();
    await expectError();
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(screen.getByRole("navigation", { name: "Organization" })).toBeInTheDocument();
  });

  it("keeps the layout around a tab that fails", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      http.get("*/api/v1/orgs/contoso/notification-deliveries", () =>
        HttpResponse.json({ deliveries: [null], message: secret }),
      ),
    );
    renderApp("/o/contoso/email/deliveries");
    await expectError();
    expect(screen.getByRole("heading", { level: 1, name: "Email" })).toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(
      within(screen.getByRole("navigation", { name: "Email" })).getByRole("link", {
        name: "Mail connection",
      }),
    ).toBeInTheDocument();
  });
});
