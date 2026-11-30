import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type { KeyVaultConnection, RegisteredVault } from "../../api/client";
import { contoso, fabrikam, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import {
  id,
  noUses,
  payments,
  shared,
  vault,
  vaults,
  writer,
} from "../../test/keyVaultConnections";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// A Key Vault connection's page, under Key Vaults › Connections.

const path = `/o/contoso/key-vaults/connections/${id(1)}`;

function open(
  connection: KeyVaultConnection = writer(),
  { at = path, registered = [] as RegisteredVault[] } = {},
) {
  const sent: unknown[] = [];
  const record = (request: Request) => {
    void request
      .clone()
      .json()
      .then((body: unknown) => sent.push(body));
  };
  const audits: URL[] = [];
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.keyVaultConnection(connection),
    handlers.keyVaultConnections({ connections: [connection], entraConnections: [] }),
    handlers.registeredVaults(registered),
    handlers.orgAudit([{ entries: [], nextCursor: null }], (url) => audits.push(url)),
    // What the Activity tab's filters offer.
    handlers.auditActions({ groups: [] }),
    handlers.members({ members: [] }),
  );
  return { sent, record, audits, ...renderApp(at) };
}

const heading = (name = "Vault writer") => screen.findByRole("heading", { level: 1, name });
const tabs = () => screen.getByRole("tablist", { name: "Vault writer" });
const panel = () => screen.getByRole("tabpanel");

describe("A Key Vault connection's page", () => {
  it("names it, says how it's doing, and where it is", async () => {
    open(writer({ uses: { ...noUses, vaults: vaults.slice(0, 2), vaultBindingCount: 12 } }));
    await heading();
    const header = screen.getByRole("main");
    expect(within(header).getByText("Key Vault connection")).toBeInTheDocument();
    expect(within(header).getAllByText("Healthy")[0]).toBeInTheDocument();
    expect(within(header).getByText("Self-rotation: On")).toBeInTheDocument();
    expect(within(header).getAllByRole("link", { name: "Contoso workforce" })[0]).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Key Vaults" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults",
    );
    expect(within(crumbs).getByRole("link", { name: "Connections" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults/connections",
    );
    expect(within(crumbs).getByText("Vault writer")).toHaveAttribute("aria-current", "page");
    expect(
      within(tabs())
        .getAllByRole("tab")
        .map((t) => t.textContent),
    ).toEqual(["Connection", "Vaults 2", "Details", "Activity"]);
    expect(within(tabs()).getByRole("tab", { name: "Connection" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    // Everything that can be done to it is in the header.
    for (const name of ["Test connection", "Edit…", "Remove…"]) {
      expect(within(header).getByRole("button", { name })).toBeInTheDocument();
    }
  });

  it("says when its Entra tenant isn't registered", async () => {
    open(writer({ entraTenantName: null, tenantId: id(30) }));
    await heading();
    const line = screen.getByText(/not registered/);
    expect(line).toHaveTextContent(id(30));
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Details" }));
    expect(panel()).toHaveTextContent("Not registered in Lookout");
  });

  it("opens the tab a link names, and keeps the open one in the URL", async () => {
    open(writer({ uses: { ...noUses, vaults: vaults.slice(0, 1), vaultBindingCount: 4 } }), {
      at: `${path}?tab=vaults`,
      registered: [vault(payments)],
    });
    await heading();
    expect(within(tabs()).getByRole("tab", { name: /^Vaults/ })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(
      await within(panel()).findByRole("link", { name: "Payments production" }),
    ).toBeInTheDocument();
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Details" }));
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=details");
    });
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Connection" }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("ignores a tab it doesn't have", async () => {
    open(writer(), { at: `${path}?tab=nowhere` });
    await heading();
    expect(within(tabs()).getByRole("tab", { name: "Connection" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
  });

  it("shows its client secret and how Lookout rotates it, on the Connection tab", async () => {
    open();
    await heading();
    const secret = within(panel()).getByRole("region", { name: "Client secret" });
    expect(secret).toHaveTextContent(
      "Lookout rotates it through Contoso workforce’s Entra connection.",
    );
    const rotation = within(secret).getByRole("group", {
      name: "Self-rotation of the Key Vault connection Vault writer",
    });
    expect(rotation).toHaveTextContent(/Client secret expires.*Last rotated by Lookout.*Never/);
    const access = within(panel()).getByRole("region", { name: "Access" });
    expect(access).toHaveTextContent(
      /Lookout got a Key Vault token with it\. Lookout checks this connection every 6 hours\./,
    );
  });

  it("says why Lookout can't rotate it, and claims nothing it can't", async () => {
    open(
      writer({
        entraTenantName: null,
        selfRotation: selfRotation({
          status: "blocked",
          expiryStatus: "unseen",
          expiresAt: null,
          clientSecretKeyId: null,
          problem: "This Organization has no Entra tenant registered. Register it.",
        }),
      }),
    );
    await heading();
    expect(screen.getByText("Self-rotation: Can’t rotate")).toBeInTheDocument();
    const secret = within(panel()).getByRole("region", { name: "Client secret" });
    expect(secret).toHaveTextContent("Expiry unknown");
    expect(secret).toHaveTextContent("This Organization has no Entra tenant registered.");
    expect(secret).not.toHaveTextContent(/Lookout rotates it/);
  });

  it("shows why the last self-rotation failed, and the client secrets it replaced", async () => {
    open(
      writer({
        selfRotation: selfRotation({
          status: "rotation_failing",
          consecutiveFailures: 5,
          lastError: "Entra didn't issue a token with the new client secret.",
          supersededClientSecrets: [{ keyId: id(60), expiresAt: "2027-01-01T00:00:00Z" }],
        }),
      }),
    );
    await heading();
    expect(screen.getByText("Self-rotation: Failing")).toBeInTheDocument();
    expect(panel()).toHaveTextContent(
      "The last self-rotation failed (5 in a row): Entra didn't issue a token",
    );
    expect(within(panel()).getByText(id(60))).toBeInTheDocument();
  });

  it("turns self-rotation off", async () => {
    const { sent, record } = open();
    const off = selfRotation({ enabled: false, status: "disabled" });
    let connectionId: string | undefined;
    server.use(
      handlers.setKeyVaultConnectionSelfRotation(off, (request, params) => {
        connectionId = params.connectionId;
        record(request);
      }),
    );
    await heading();
    const button = screen.getByRole("button", {
      name: "Turn off self-rotation of the Key Vault connection Vault writer",
    });
    server.use(handlers.keyVaultConnection(writer({ selfRotation: off })));
    await userEvent.click(button);
    // It asks first.
    const dialog = screen.getByRole("dialog", { name: "Turn off self-rotation?" });
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Turn off self-rotation" }));
    expect(
      await screen.findByRole("button", {
        name: "Turn on self-rotation of the Key Vault connection Vault writer",
      }),
    ).toBeInTheDocument();
    expect(sent).toEqual([{ enabled: false }]);
    expect(connectionId).toBe(id(1));
    expect(screen.getByText("Self-rotation: Off")).toBeInTheDocument();
    expect(panel()).not.toHaveTextContent(/Lookout rotates it through/);
  });

  it("says how it's doing, and when Lookout checks it", async () => {
    const failedTest = (
      problem: "invalid_secret" | "unreachable" | "secret_propagating",
      message: string,
    ) => ({
      ok: false,
      problem,
      message,
      testedAt: "2026-11-23T10:30:00Z",
    });
    const refused = failedTest("invalid_secret", "Entra rejected the client secret.");
    const cases: [Partial<KeyVaultConnection>, string, RegExp[]][] = [
      [
        {},
        "Healthy",
        [/Lookout got a Key Vault token with it\. Lookout checks this connection every 6 hours\./],
      ],
      [
        {
          health: "failing",
          failingSince: "2026-11-22T10:00:00Z",
          lastTest: refused,
          uses: { ...noUses, vaults },
        },
        "Failing",
        [
          /^Failing since/,
          /Lookout’s last check failed at .*\. Entra rejected the client secret\./,
          /every hour while it’s failing\. Its 3 vaults fail with it and are listed once, under this connection, on the Overview and in the Organization digest\./,
          /Lookout checks this connection every 6 hours, and every hour while it’s failing\./,
        ],
      ],
      [
        {
          health: "failing",
          failingSince: "2026-11-22T10:00:00Z",
          lastTest: refused,
          uses: { ...noUses, vaults: vaults.slice(0, 1) },
        },
        "Failing",
        [/Its vault fails with it and is listed once/],
      ],
      [
        { health: "failing", failingSince: "2026-11-22T10:00:00Z", lastTest: refused },
        "Failing",
        [/^Lookout checks again every hour while it’s failing\.$/],
      ],
      [
        {
          health: "retrying",
          lastTest: failedTest("unreachable", "Lookout couldn't reach Entra."),
        },
        "Check failed, retrying",
        [
          /^A check failed at/,
          /Lookout couldn't reach Entra\./,
          /This may pass by itself: Lookout checks again in about 10 minutes before it counts the connection as failing\./,
        ],
      ],
      [
        // Just saved, so Entra may only be refusing it for being new.
        { health: "retrying", lastTest: refused, uses: { ...noUses, vaults } },
        "Check failed, retrying",
        [
          /^A check failed at/,
          /Entra rejected the client secret\./,
          /This may pass by itself: Lookout checks again in about 10 minutes before it counts the connection as failing\./,
        ],
      ],
      [
        {
          health: "retrying",
          lastTest: failedTest("secret_propagating", "Entra refused the new client secret."),
          uses: { ...noUses, vaults },
        },
        "Check failed, retrying",
        [
          /Entra refused the new client secret\./,
          /Lookout checks again in about 10 minutes, and doesn’t count the connection as failing for this\./,
        ],
      ],
      [
        { health: "not_tested", lastTest: null },
        "Not checked yet",
        [/^Not tested yet/, /or press Test connection/],
      ],
      [
        {
          health: "unknown",
          lastTest: {
            ok: true,
            problem: null,
            message: "It works.",
            testedAt: new Date(Date.now() - 3 * 24 * 60 * 60 * 1000).toISOString(),
          },
        },
        "Unknown",
        [
          /It passed, but that was 3 days ago: Lookout checks every 6 hours, so its worker may not be running\./,
        ],
      ],
    ];
    for (const [over, label, says] of cases) {
      const { unmount } = open(writer(over));
      await heading();
      // In the header, and on the Access card.
      expect(screen.getAllByText(label, { exact: true })).toHaveLength(2);
      for (const text of says)
        expect(panel()).toHaveTextContent(new RegExp(text.source.replace(/^\^|\$$/g, "")));
      // The problem comes first on the tab.
      if (over.health === "failing" || over.health === "retrying") {
        expect(panel().firstElementChild).toHaveTextContent(/^(Failing since|A check failed at)/);
      }
      // It was so when the page loaded, so nothing is read out.
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
      unmount();
    }
  });

  it("says its client secret can't be decrypted, whichever tab is open", async () => {
    open(
      writer({
        clientSecretUnreadable: {
          since: "2026-11-22T09:00:00Z",
          keyVersion: 1,
          message: "Lookout can't decrypt this Key Vault connection's client secret.",
        },
        health: "failing",
        failingSince: "2026-11-22T10:00:00Z",
        lastTest: {
          ok: false,
          problem: "client_secret_unreadable",
          message: "Lookout can't decrypt it.",
          testedAt: "2026-11-22T10:00:00Z",
        },
      }),
      { at: `${path}?tab=details` },
    );
    await heading();
    expect(screen.getByRole("alert")).toHaveTextContent(
      /Lookout can’t decrypt the client secret of the Key Vault connection Vault writer.*Lookout can't decrypt this Key Vault connection's client secret\./,
    );
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Connection" }));
    // That says it all: nothing was tested, whenever its last check was.
    expect(within(panel()).queryByText(/^Failing since/)).not.toBeInTheDocument();
    expect(within(panel()).queryByText("Last tested")).not.toBeInTheDocument();
    expect(within(panel()).getByText("Checks").nextElementSibling).toHaveTextContent(
      /^Lookout can’t check this connection until its client secret is entered again\.$/,
    );
  });

  it("tests it, and says what it found", async () => {
    open();
    server.use(
      handlers.testKeyVaultConnection({
        ok: false,
        problem: "secret_expired",
        message: "The client secret has expired.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await heading();
    const test = screen.getByRole("button", { name: "Test connection" });
    await userEvent.click(test);
    await waitFor(() => {
      expect(
        screen.getByText(/^Connection failed\. The client secret has expired\./),
      ).toBeVisible();
    });
    expect(
      screen.getByText(/^Connection failed\. The client secret has expired\./).closest("[role]"),
    ).toHaveAttribute("role", "status");
    // Not a failure: calls go on with the previous client secret.
    server.use(
      handlers.testKeyVaultConnection({
        ok: false,
        problem: "secret_propagating",
        message: "Entra refused the client secret Lookout rotated to less than an hour ago.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await userEvent.click(test);
    await waitFor(() => {
      expect(
        screen.getByText(/^Entra refused the client secret Lookout rotated to/).closest("[role]"),
      ).toHaveAttribute("role", "status");
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    server.use(
      handlers.testKeyVaultConnection({
        ok: true,
        problem: null,
        message: "The connection works: Lookout got a Key Vault token with it.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await userEvent.click(test);
    await waitFor(() => {
      expect(screen.getByText(/^The connection works/).closest("[role]")).toHaveAttribute(
        "role",
        "status",
      );
    });
    // It holds whichever tab is open.
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Details" }));
    expect(screen.getByText(/^The connection works/)).toBeVisible();
    // Editing it makes that out of date.
    await userEvent.click(screen.getByRole("button", { name: "Edit…" }));
    expect(screen.queryByText(/^The connection works/)).not.toBeInTheDocument();
  });

  it("edits only what changed, from what it opened with", async () => {
    const { sent, record, queryClient } = open();
    const conflict = "Another Organization admin changed this Key Vault connection.";
    server.use(
      handlers.updateKeyVaultConnectionFails(409, "key_vault_connection_changed", conflict, record),
    );
    await heading();
    await userEvent.click(screen.getByRole("button", { name: "Edit…" }));
    const form = screen.getByRole("form", { name: "Edit Vault writer" });
    expect(within(form).queryByLabelText("Client ID")).not.toBeInTheDocument();
    // Another admin renames it behind the dialog.
    server.use(handlers.keyVaultConnection(writer({ version: 4, displayName: "Theirs" })));
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Theirs", hidden: true }),
    ).toBeInTheDocument();
    expect(within(form).getByLabelText("Display name")).toHaveValue("Vault writer");
    await userEvent.type(within(form).getByLabelText("New client secret"), "another");
    await userEvent.click(within(form).getByRole("button", { name: "Test and save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(conflict);
    expect(sent).toEqual([{ version: 3, clientSecret: "another" }]);

    // Reopened, it starts from the connection as it is, with no client secret.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await userEvent.click(screen.getByRole("button", { name: "Edit…" }));
    const again = screen.getByRole("form", { name: "Edit Theirs" });
    expect(within(again).getByLabelText("New client secret")).toHaveValue("");
    expect(within(again).queryByRole("alert")).not.toBeInTheDocument();
    server.use(handlers.updateKeyVaultConnection(writer({ version: 5 }), record));
    const name = within(again).getByLabelText("Display name");
    await userEvent.clear(name);
    await userEvent.type(name, " Vault writer ");
    await userEvent.click(within(again).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent[1]).toEqual({ version: 4, displayName: "Vault writer" });
    });
    expect(await screen.findByText("Saved Vault writer.")).toBeInTheDocument();
  });

  it("can't be removed while it's in use, and says by what", async () => {
    open(
      writer({
        uses: {
          vaults: vaults.slice(0, 2),
          vaultBindingCount: 12,
          unregisteredVaults: true,
          unregisteredBindingCount: 2,
        },
      }),
    );
    await heading();
    await userEvent.click(screen.getByRole("button", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Vault writer is in use" });
    expect(dialog).toHaveTextContent(
      "Registered vaults use it: Payments production, Shared platform. Give each another connection, or remove it.",
    );
    expect(dialog).toHaveTextContent("The setting for unregistered vaults names it.");
    expect(dialog).toHaveTextContent("2 Rotation bindings reach an unregistered vault with it.");
    expect(
      within(dialog).queryByRole("button", { name: "Remove connection" }),
    ).not.toBeInTheDocument();
  });

  it("is removed only once its name is typed, and then goes back to the Connections tab", async () => {
    const removed: (string | null)[] = [];
    open();
    const message = "The Registered vault Late uses this Key Vault connection.";
    server.use(handlers.removeKeyVaultConnectionFails("connection_in_use", message));
    await heading();
    await userEvent.click(screen.getByRole("button", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Vault writer?" });
    const confirm = within(dialog).getByRole("button", { name: "Remove connection" });
    const typed = within(dialog).getByLabelText("Type Vault writer to confirm");
    await userEvent.type(typed, "Vault");
    expect(confirm).toBeDisabled();
    await userEvent.type(typed, " writer ");
    await userEvent.click(confirm);
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(message);

    server.use(
      handlers.removeKeyVaultConnection((r) => {
        removed.push(new URL(r.url).searchParams.get("confirm"));
      }),
      handlers.keyVaultConnections({ connections: [], entraConnections: [] }),
    );
    await userEvent.click(confirm);
    expect(await screen.findByText("Removed Vault writer.")).toBeInTheDocument();
    expect(removed).toEqual(["Vault writer"]);
    expect(await screen.findByText("No Key Vault connections yet")).toBeInTheDocument();
    expect(window.location.pathname).toBe("/o/contoso/key-vaults/connections");
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Key Vault connections" })).toHaveFocus();
    });
  });

  it("lists the vaults that use it, on the Vaults tab", async () => {
    const other = vault(
      { id: id(40), name: "Elsewhere" },
      {
        connection: {
          kind: "entra",
          id: id(10),
          entraTenantId: id(10),
          displayName: "Contoso workforce",
          clientId: id(12),
        },
      },
    );
    open(
      writer({
        uses: {
          vaults: vaults.slice(0, 2),
          vaultBindingCount: 12,
          unregisteredVaults: true,
          unregisteredBindingCount: 3,
        },
      }),
      {
        at: `${path}?tab=vaults`,
        registered: [
          vault(payments, { bindingCount: 8 }),
          other,
          vault(shared, {
            health: "failing",
            failingSince: "2026-11-22T21:40:00Z",
            bindingCount: 4,
          }),
        ],
      },
    );
    await heading();
    const table = await within(panel()).findByRole("table", {
      name: "Vaults that use Vault writer",
    });
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    const [, first, second] = within(table).getAllByRole("row") as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    expect(within(first).getByRole("link", { name: "Payments production" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${id(21)}`,
    );
    expect(first).toHaveTextContent("Healthy");
    expect(second).toHaveTextContent(/Failing.*Since/);
    expect(within(table).queryByText("Elsewhere")).not.toBeInTheDocument();
    expect(panel()).toHaveTextContent("The setting for unregistered vaults names it");
    expect(panel()).toHaveTextContent("3 Rotation bindings reach unregistered vaults with it");
  });

  it("says when no vault uses it", async () => {
    open(writer(), { at: `${path}?tab=vaults` });
    await heading();
    expect(within(tabs()).getByRole("tab", { name: /^Vaults/ })).toHaveTextContent(/^Vaults 0$/);
    expect(
      await within(panel()).findByText("No Registered vault uses this connection yet"),
    ).toBeInTheDocument();
    expect(panel()).toHaveTextContent("Register a vault and choose it, under Key Vaults.");
    expect(within(panel()).getByRole("link", { name: "Key Vaults" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults",
    );
  });

  it("shows its details", async () => {
    open(writer(), { at: `${path}?tab=details` });
    await heading();
    const details = within(panel()).getByRole("region", { name: "Details" });
    expect(within(details).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
    for (const value of [id(10), id(11), id(1)]) {
      expect(within(details).getByText(value)).toBeInTheDocument();
    }
    expect(details).toHaveTextContent("Created");
  });

  it("loads its Activity once that's opened, and only its own", async () => {
    const { audits } = open();
    await heading();
    expect(audits).toHaveLength(0);
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Activity" }));
    await waitFor(() => {
      expect(audits.length).toBeGreaterThan(0);
    });
    expect(audits.every((u) => u.searchParams.get("keyVaultConnectionId") === id(1))).toBe(true);
    expect(await within(panel()).findByText("Nothing has been recorded yet")).toBeInTheDocument();
  });

  it("doesn't link itself in its own Activity", async () => {
    open();
    server.use(
      handlers.orgAudit([
        {
          entries: [
            {
              id: "1",
              at: "2026-11-16T09:46:00Z",
              action: "connection.rotated",
              actor: { type: "system", account: null },
              actingRole: "system",
              target: { type: "key_vault_connection", id: id(1) },
              organizationId: contoso.id,
              appRegistrationId: null,
              teamId: null,
              entraTenantId: null,
              details: { connection: "key_vault", displayName: "Vault writer" },
            },
          ],
          nextCursor: null,
          objects: [{ type: "key_vault_connection", id: id(1) }],
        },
      ]),
    );
    await heading();
    await userEvent.click(within(tabs()).getByRole("tab", { name: "Activity" }));
    const row = await within(panel()).findByRole("row", {
      name: /Rotated the client secret of the Key Vault connection Vault writer/,
    });
    expect(within(row).queryByRole("link")).not.toBeInTheDocument();
  });

  it("says when there's no such connection", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.keyVaultConnectionNotFound(),
    );
    renderApp(`/o/contoso/key-vaults/connections/${id(99)}`);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Key Vault connection not found" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("There's no such Key Vault connection");
  });

  it("is for Organization admins, and asks for nothing else", async () => {
    let asked = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.keyVaultConnection(writer(), () => {
        asked = true;
      }),
    );
    renderApp(`/o/fabrikam/key-vaults/connections/${id(1)}`);
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Test connection" })).not.toBeInTheDocument();
    expect(asked).toBe(false);
  });

  it("says when it can't load the vaults, with no table that never loads", async () => {
    open(writer({ uses: { ...noUses, vaults: [payments], vaultBindingCount: 4 } }), {
      at: `${path}?tab=vaults`,
    });
    server.use(handlers.registeredVaultsFails("Only Organization admins can list vaults."));
    await heading();
    expect(await within(panel()).findByRole("alert")).toHaveTextContent(
      "Only Organization admins can list vaults.",
    );
    expect(within(panel()).queryByRole("table")).not.toBeInTheDocument();
  });

  it("has a status region before Test says anything, and says it there", async () => {
    open();
    server.use(
      handlers.testKeyVaultConnection({
        ok: false,
        problem: "secret_expired",
        message: "The client secret has expired.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await heading();
    // A live region announces what's put in it, not what's added with it.
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    expect(region).toBeDefined();
    await userEvent.click(screen.getByRole("button", { name: "Test connection" }));
    await waitFor(() => {
      expect(region).toHaveTextContent("Connection failed. The client secret has expired.");
    });
    expect(region).toBeInTheDocument();
  });

  it("says when it can't load the connection for another reason", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.keyVaultConnectionFails("Lookout couldn't read the connection. Try again."),
    );
    renderApp(path);
    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "Couldn’t load the Key Vault connection",
      }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Lookout couldn't read the connection. Try again.",
    );
  });

  it("keeps the vaults it loaded when loading them again fails, and says so", async () => {
    const { queryClient } = open(
      writer({ uses: { ...noUses, vaults: [payments], vaultBindingCount: 4 } }),
      { at: `${path}?tab=vaults`, registered: [vault(payments)] },
    );
    await heading();
    expect(
      await within(panel()).findByRole("link", { name: "Payments production" }),
    ).toBeInTheDocument();
    server.use(handlers.registeredVaultsFails("Lookout couldn't list the vaults. Try again."));
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(await within(panel()).findByRole("alert")).toHaveTextContent(
      "Lookout couldn't list the vaults. Try again.",
    );
    expect(within(panel()).getByRole("link", { name: "Payments production" })).toBeInTheDocument();
  });
});
