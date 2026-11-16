import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import { handlers, testMe } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

describe("Operator console", () => {
  it("creates an Organization with a slug made from its name", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.getMe(),
      handlers.allOrganizations(),
      handlers.createOrganization(
        {
          id: "c0c0c0c0-0000-4000-8000-000000000001",
          slug: "contoso-test",
          name: "Contoso Test",
          createdAt: "2026-11-15T12:00:00Z",
        },
        (request) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => sent.push(body));
        },
      ),
    );
    renderApp("/platform");
    await userEvent.type(await screen.findByRole("textbox", { name: "Name" }), "Contoso Test!");
    expect(screen.getByRole("textbox", { name: "Slug" })).toHaveValue("contoso-test");
    await userEvent.click(screen.getByRole("button", { name: "Create Organization" }));
    await waitFor(() => {
      expect(sent).toEqual([{ name: "Contoso Test!", slug: "contoso-test" }]);
    });
  });

  it("says a config-listed Platform operator can't be revoked here", async () => {
    server.use(
      handlers.getMe(),
      handlers.operators({
        operators: [
          {
            account: {
              id: testMe.account.id,
              displayName: "Avery Operator",
              email: "avery@contoso.example",
              username: null,
            },
            lastSignInAt: "2026-11-15T12:00:00Z",
            fromConfig: true,
            grant: null,
          },
          {
            account: {
              id: "d0d0d0d0-0000-4000-8000-000000000001",
              displayName: "Dana Invitee",
              email: "dana@fabrikam.example",
              username: null,
            },
            lastSignInAt: "2026-11-15T12:00:00Z",
            fromConfig: false,
            grant: {
              grantedAt: "2026-11-15T12:00:00Z",
              grantedBy: { id: testMe.account.id, displayName: "Avery Operator" },
            },
          },
        ],
      }),
    );
    renderApp("/platform/operators");
    const dana = await screen.findByRole("row", { name: /Dana Invitee/ });
    const avery = screen.getByRole("row", { name: /Avery Operator.*Deployment config/ });
    expect(avery).toHaveTextContent("Remove them from LOOKOUT_PLATFORM_OPERATORS to revoke it");
    expect(within(avery).queryByRole("button", { name: "Revoke" })).not.toBeInTheDocument();
    expect(dana).toHaveTextContent("Granted by Avery Operator");
    expect(within(dana).getByRole("button", { name: "Revoke" })).toBeInTheDocument();
  });

  it("isn't for Accounts that aren't Platform operators", async () => {
    server.use(handlers.getMe({ ...testMe, isPlatformOperator: false }));
    renderApp("/platform");
    expect(await screen.findByText(/Only Platform operators can use/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Operator console" })).not.toBeInTheDocument();
  });
});
