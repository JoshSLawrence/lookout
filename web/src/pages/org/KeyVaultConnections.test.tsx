import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import type {
  EntraVaultConnection,
  KeyVaultConnection,
  KeyVaultConnectionList,
  VaultConnectionUses,
} from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// The Key Vaults page's Connections tab.

const id = (n: number) => `bbbbbbbb-0000-4000-8000-${String(n).padStart(12, "0")}`;
const path = "/o/contoso/key-vaults/connections";

const noUses: VaultConnectionUses = {
  vaults: [],
  vaultBindingCount: 0,
  unregisteredVaults: false,
  unregisteredBindingCount: 0,
};
const writer = (over: Partial<KeyVaultConnection> = {}): KeyVaultConnection => ({
  id: id(1),
  version: 3,
  displayName: "Vault writer",
  tenantId: id(10),
  entraTenantName: "Contoso workforce",
  clientId: id(11),
  clientSecretSetAt: "2026-11-20T09:00:00Z",
  clientSecretUnreadable: null,
  uses: noUses,
  createdAt: "2026-11-20T09:00:00Z",
  ...over,
});
const entra = (over: Partial<EntraVaultConnection> = {}): EntraVaultConnection => ({
  entraTenantId: id(10),
  displayName: "Contoso workforce",
  clientId: id(12),
  writeMode: "tenant_wide",
  uses: noUses,
  ...over,
});
const vaults = [
  { id: id(21), name: "Payments production" },
  { id: id(22), name: "Shared platform" },
  { id: id(23), name: "Storefront sign-in" },
];

function open(list: Partial<KeyVaultConnectionList> = {}, at = path) {
  const sent: unknown[] = [];
  const record = (request: Request) => {
    void request
      .clone()
      .json()
      .then((body: unknown) => sent.push(body));
  };
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.keyVaultConnections({
      connections: [writer()],
      entraConnections: [entra()],
      ...list,
    }),
  );
  return { sent, record, ...renderApp(at) };
}

const card = (name = "Vault writer") => screen.findByRole("region", { name });

describe("The Connections tab", () => {
  it("is a tab of its own, between which focus stays on the tabs", async () => {
    open();
    server.use(
      handlers.registeredVaults([]),
      handlers.keyVaultSettings({
        unregisteredVaults: "allowed",
        unregisteredVaultConnection: null,
        version: 1,
        unregisteredBindingCount: 0,
      }),
      handlers.unregisteredVaults({ vaults: [], total: 0, bindingsTotal: 0 }),
    );
    await card();
    const tabs = screen.getByRole("navigation", { name: "Key Vaults" });
    expect(within(tabs).getByRole("link", { name: "Connections" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(screen.getByRole("link", { name: "Connections" })).toHaveAttribute("href", path);
    expect(screen.getByRole("button", { name: "Add a Key Vault connection" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Register a vault" })).not.toBeInTheDocument();
    const vaultsTab = within(tabs).getByRole("link", { name: "Vaults" });
    await userEvent.click(vaultsTab);
    expect(await screen.findByRole("button", { name: "Register a vault" })).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Add a Key Vault connection" }),
    ).not.toBeInTheDocument();
    expect(within(tabs).getByRole("link", { name: "Vaults" })).toHaveFocus();
  });

  it("is for Organization admins, and asks for nothing else", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam/key-vaults/connections");
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Add a Key/ })).not.toBeInTheDocument();
  });

  it("shows each Key Vault connection, what it is and what uses it", async () => {
    open({
      connections: [
        writer({
          uses: {
            vaults,
            vaultBindingCount: 12,
            unregisteredVaults: true,
            unregisteredBindingCount: 1,
          },
        }),
        writer({
          id: id(2),
          displayName: "Elsewhere",
          tenantId: id(30),
          clientId: id(31),
          entraTenantName: null,
        }),
      ],
    });
    const first = await card();
    expect(within(first).getByText("Key Vault connection")).toBeInTheDocument();
    expect(within(first).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      "/o/contoso/entra-tenants",
    );
    expect(within(first).getByText(id(10))).toBeInTheDocument();
    expect(within(first).getByText(id(11))).toBeInTheDocument();
    expect(first).toHaveTextContent(
      "Lookout doesn’t rotate it yet, and can’t know when it expires: replace it before then.",
    );
    expect(within(first).getByRole("link", { name: "Payments production" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${id(21)}`,
    );
    expect(first).toHaveTextContent("· 12 Rotation bindings");
    expect(first).toHaveTextContent("1 Rotation binding to unregistered vaults");
    expect(first).toHaveTextContent("Chosen for unregistered vaults");
    await userEvent.click(
      within(first).getByRole("button", { name: "+1 more: Storefront sign-in" }),
    );
    expect(
      await screen.findByRole("dialog", { name: "More vaults that use Vault writer" }),
    ).toBeInTheDocument();

    const other = await card("Elsewhere");
    expect(other).toHaveTextContent("Not registered in Lookout");
    expect(other).toHaveTextContent("No vaults");
    // No client secret, or anything for one, is on the page, and nothing
    // claims it's rotated.
    expect(screen.queryByText(/Self-rotation/)).not.toBeInTheDocument();
  });

  it("lists the Entra connections, which are managed elsewhere", async () => {
    open({
      connections: [],
      entraConnections: [
        entra({
          uses: {
            vaults: vaults.slice(0, 2),
            vaultBindingCount: 46,
            unregisteredVaults: false,
            unregisteredBindingCount: 19,
          },
        }),
        entra({ entraTenantId: id(13), displayName: "Contoso B2C", writeMode: null }),
      ],
    });
    expect(await screen.findByText("No Key Vault connections yet")).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Entra connections" });
    const [, first, second] = within(table).getAllByRole("row") as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    expect(within(first).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      "/o/contoso/entra-tenants",
    );
    expect(within(first).getByText("Tenant-wide")).toBeInTheDocument();
    expect(within(first).getByRole("link", { name: "Shared platform" })).toBeInTheDocument();
    expect(first).toHaveTextContent("· 46 Rotation bindings");
    expect(first).toHaveTextContent("19 Rotation bindings to unregistered vaults");
    expect(second).toHaveTextContent("Not checked yet");
    expect(second).toHaveTextContent("No vaults");
    expect(within(table).queryByRole("button")).not.toBeInTheDocument();
  });

  it("says when there are no Entra connections", async () => {
    open({ connections: [], entraConnections: [] });
    expect(await screen.findByText("No Entra tenant is registered.")).toBeInTheDocument();
  });

  it("opens at a connection that's linked to", async () => {
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    open({}, `${path}#${id(1)}`);
    await card();
    await waitFor(() => {
      expect(scrolled).toHaveBeenCalledTimes(1);
    });
  });

  it("says a connection's client secret can't be decrypted", async () => {
    open({
      connections: [
        writer({
          clientSecretUnreadable: {
            since: "2026-11-23T09:00:00Z",
            keyVersion: 1,
            message: "Lookout can't decrypt this Key Vault connection's client secret.",
          },
        }),
      ],
    });
    const first = await card();
    expect(within(first).getByRole("alert")).toHaveTextContent(
      /Lookout can’t decrypt the client secret of the Key Vault connection Vault writer.*Lookout can't decrypt this Key Vault connection's client secret\./,
    );
  });

  it("tests a connection, and says what it found", async () => {
    open();
    server.use(
      handlers.testKeyVaultConnection({
        ok: false,
        problem: "secret_expired",
        message: "The client secret has expired.",
      }),
    );
    const first = await card();
    const test = within(first).getByRole("button", { name: "Test the connection Vault writer" });
    await userEvent.click(test);
    expect(await within(first).findByRole("alert")).toHaveTextContent(
      "Connection failed. The client secret has expired.",
    );
    server.use(
      handlers.testKeyVaultConnection({
        ok: true,
        problem: null,
        message: "The connection works: Lookout got a Key Vault token with it.",
      }),
    );
    await userEvent.click(test);
    expect(await within(first).findByRole("status")).toHaveTextContent(/^The connection works/);
    // Editing it makes that out of date.
    await userEvent.click(within(first).getByRole("button", { name: "Edit Vault writer" }));
    expect(screen.queryByText(/^The connection works/)).not.toBeInTheDocument();
  });

  it("adds a connection, and keeps no client secret once it's closed", async () => {
    const { sent, record } = open({ connections: [] });
    server.use(
      handlers.createKeyVaultConnectionFails(
        400,
        "connection_failed",
        "Entra wouldn't issue a Key Vault token for this connection.",
      ),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Add a Key Vault connection" }),
    );
    let form = screen.getByRole("form", { name: "Add a Key Vault connection" });
    expect(form).toHaveTextContent("You replace this client secret by hand");
    const secret = within(form).getByLabelText("Client secret");
    expect(secret).toHaveAttribute("type", "password");
    expect(secret).toHaveAttribute("autocomplete", "off");
    await userEvent.type(within(form).getByLabelText("Display name"), " Vault writer ");
    await userEvent.type(within(form).getByLabelText("Tenant ID"), ` ${id(10)}`);
    await userEvent.type(within(form).getByLabelText("Client ID"), `${id(11)} `);
    await userEvent.type(secret, "a-secret");
    await userEvent.click(within(form).getByRole("button", { name: "Add connection" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("wouldn't issue");

    server.use(
      handlers.createKeyVaultConnection(writer(), record),
      handlers.keyVaultConnections({ connections: [writer()], entraConnections: [] }),
    );
    await userEvent.click(within(form).getByRole("button", { name: "Add connection" }));
    expect(await screen.findByText("Added Vault writer")).toBeInTheDocument();
    expect(sent).toEqual([
      { displayName: "Vault writer", tenantId: id(10), clientId: id(11), clientSecret: "a-secret" },
    ]);
    await card();
    await userEvent.click(screen.getByRole("button", { name: "Add a Key Vault connection" }));
    form = screen.getByRole("form", { name: "Add a Key Vault connection" });
    expect(within(form).getByLabelText("Client secret")).toHaveValue("");
    expect(within(form).getByLabelText("Display name")).toHaveValue("");
    expect(within(form).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("edits only what changed, from what it opened with", async () => {
    const { sent, record, queryClient } = open();
    const conflict = "Another Organization admin changed this Key Vault connection.";
    server.use(
      handlers.updateKeyVaultConnectionFails(409, "key_vault_connection_changed", conflict, record),
    );
    await userEvent.click(await screen.findByRole("button", { name: "Edit Vault writer" }));
    const form = screen.getByRole("form", { name: "Edit Vault writer" });
    expect(within(form).queryByLabelText("Client ID")).not.toBeInTheDocument();
    // Another admin renames it behind the dialog.
    server.use(
      handlers.keyVaultConnections({
        connections: [writer({ version: 4, displayName: "Theirs" })],
        entraConnections: [],
      }),
    );
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(await screen.findByRole("region", { name: "Theirs", hidden: true })).toBeInTheDocument();
    expect(within(form).getByLabelText("Display name")).toHaveValue("Vault writer");
    await userEvent.type(within(form).getByLabelText("New client secret"), "another");
    await userEvent.click(within(form).getByRole("button", { name: "Test and save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(conflict);
    expect(sent).toEqual([{ version: 3, clientSecret: "another" }]);

    // Reopened, it starts from the connection as it is, with no client secret.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await userEvent.click(await screen.findByRole("button", { name: "Edit Theirs" }));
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
    expect(await screen.findByText("Saved Vault writer")).toBeInTheDocument();
  });

  it("can't be removed while it's in use, and says by what", async () => {
    open({
      connections: [
        writer({
          uses: {
            vaults: vaults.slice(0, 2),
            vaultBindingCount: 12,
            unregisteredVaults: true,
            unregisteredBindingCount: 2,
          },
        }),
      ],
    });
    await userEvent.click(await screen.findByRole("button", { name: "Remove Vault writer" }));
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

  it("is removed only once its name is typed, and says if it came to be used", async () => {
    const removed: (string | null)[] = [];
    open();
    const message = "The Registered vault Late uses this Key Vault connection.";
    server.use(handlers.removeKeyVaultConnectionFails("connection_in_use", message));
    await userEvent.click(await screen.findByRole("button", { name: "Remove Vault writer" }));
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
    expect(await screen.findByText("Removed Vault writer")).toBeInTheDocument();
    expect(removed).toEqual(["Vault writer"]);
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Key Vault connections" })).toHaveFocus();
    });
  });
});
