import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { EntraTenant } from "../../api/client";
import { CSRF_HEADER } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const synced: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso production",
  usersMaySignIn: true,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-10T09:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "owned_only",
    grantedPermissions: ["Application.Read.All", "Application.ReadWrite.OwnedBy"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "set", maxLifetime: "P180D", days: 180 },
  sync: {
    inProgress: false,
    lastStartedAt: "2026-11-15T12:00:00Z",
    lastFinishedAt: "2026-11-15T12:00:02Z",
    lastSucceededAt: "2026-11-15T12:00:02Z",
    lastFullSyncAt: "2026-11-15T02:00:05Z",
    lastError: null,
    lastErrorAt: null,
    lagSeconds: 42,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 17,
  createdAt: "2026-11-10T09:00:00Z",
};

const failing: EntraTenant = {
  ...synced,
  tenantId: "cccccccc-3333-4333-8333-333333333333",
  displayName: "Fabrikam",
  usersMaySignIn: false,
  writeMode: { mode: null, grantedPermissions: [], checkedAt: null },
  passwordLifetime: { status: "unknown", maxLifetime: null, days: null },
  sync: {
    ...synced.sync,
    lastSucceededAt: null,
    lastFullSyncAt: null,
    lagSeconds: null,
    lastError: "Entra rejected the client secret. Check that you copied the client secret's value.",
    lastErrorAt: "2026-11-15T12:01:00Z",
  },
};

describe("Entra tenants", () => {
  it("shows each Entra tenant's write mode and sync status", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced, failing] }),
    );
    renderApp("/o/contoso/entra-tenants");

    const card = await screen.findByRole("region", { name: "Contoso production" });
    expect(within(card).getByText("Owned-only")).toBeInTheDocument();
    expect(within(card).getByText("Users may sign in")).toBeInTheDocument();
    expect(within(card).getByText("17")).toBeInTheDocument();
    expect(within(card).getByText(/42 s ago/)).toBeInTheDocument();
    expect(within(card).getByText("180 days (app management policy)")).toBeInTheDocument();
    expect(within(card).queryByRole("alert")).not.toBeInTheDocument();

    const broken = screen.getByRole("region", { name: "Fabrikam" });
    expect(within(broken).getByText("Write mode not checked yet")).toBeInTheDocument();
    expect(within(broken).getByText("Not synced yet")).toBeInTheDocument();
    expect(within(broken).getByRole("alert")).toHaveTextContent("Entra rejected the client secret");
  });

  it("says when Lookout can't decrypt a connection's client secret", async () => {
    const unreadable: EntraTenant = {
      ...synced,
      connection: {
        ...synced.connection,
        clientSecretUnreadable: {
          since: "2026-11-16T08:00:00Z",
          keyVersion: 7,
          message:
            "Enter the connection's client secret again, or check that LOOKOUT_MASTER_KEY lists master key version 7.",
        },
      },
    };
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [unreadable] }),
    );
    renderApp("/o/contoso/entra-tenants");

    const card = await screen.findByRole("region", { name: "Contoso production" });
    const alert = within(card).getByRole("alert");
    expect(alert).toHaveTextContent(
      "Lookout can’t decrypt the client secret of the Entra connection of Contoso production",
    );
    expect(alert).toHaveTextContent("lists master key version 7");
  });

  it("registers an Entra tenant with the CSRF token", async () => {
    const sent: { csrf: string | null; body: unknown; slug: string | undefined }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.registerEntraTenant(synced, (request, params) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => {
            sent.push({ csrf: request.headers.get(CSRF_HEADER), body, slug: params.orgSlug });
          });
      }),
    );
    renderApp("/o/contoso/entra-tenants");
    await userEvent.click(await screen.findByRole("button", { name: "Register an Entra tenant" }));
    const form = screen.getByRole("form", { name: "Register an Entra tenant" });
    await userEvent.type(within(form).getByLabelText("Tenant ID"), synced.tenantId);
    await userEvent.type(within(form).getByLabelText("Display name"), "Contoso production");
    await userEvent.type(within(form).getByLabelText("Client ID"), synced.connection.clientId);
    await userEvent.type(within(form).getByLabelText("Client secret"), "s3cret");
    await userEvent.click(within(form).getByRole("checkbox"));
    await userEvent.click(within(form).getByRole("button", { name: "Register" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          csrf: testMeWithOrgs.csrfToken,
          body: {
            tenantId: synced.tenantId,
            displayName: "Contoso production",
            clientId: synced.connection.clientId,
            clientSecret: "s3cret",
            usersMaySignIn: true,
          },
          slug: "contoso",
        },
      ]);
    });
    await waitFor(() => {
      expect(
        screen.queryByRole("form", { name: "Register an Entra tenant" }),
      ).not.toBeInTheDocument();
    });
  });

  it("tests a connection and says what's wrong", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.testEntraConnection({
        ok: false,
        problem: "consent_missing",
        message: "Grant Application.ReadWrite.All, with admin consent.",
        writeMode: "insufficient",
        grantedPermissions: [],
      }),
    );
    renderApp("/o/contoso/entra-tenants");
    await userEvent.click(
      await screen.findByRole("button", { name: "Test the connection to Contoso production" }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Connection failed. Grant Application.ReadWrite.All",
    );
  });

  it("removes an Entra tenant only once its name is typed", async () => {
    const removed: { tenantId: string | undefined; confirm: string | null }[] = [];
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.removeEntraTenant((request, params) => {
        removed.push({
          tenantId: params.tenantId,
          confirm: new URL(request.url).searchParams.get("confirm"),
        });
      }),
    );
    renderApp("/o/contoso/entra-tenants");
    await userEvent.click(await screen.findByRole("button", { name: "Remove Contoso production" }));
    const form = screen.getByRole("form", { name: "Remove Contoso production" });
    expect(within(form).getByText(/17 app registrations/)).toBeInTheDocument();
    const confirm = within(form).getByRole("button", { name: "Remove Entra tenant" });
    expect(confirm).toBeDisabled();
    await userEvent.type(within(form).getByRole("textbox"), "Contoso");
    expect(confirm).toBeDisabled();
    await userEvent.type(within(form).getByRole("textbox"), " production");
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(removed).toEqual([{ tenantId: synced.tenantId, confirm: "Contoso production" }]);
    });
  });

  it("shows the tab to Organization admins only", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam");
    expect(await screen.findByRole("heading", { name: "Fabrikam" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Entra tenants" })).not.toBeInTheDocument();
  });
});
