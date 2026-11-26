import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import type {
  EntraVaultConnection,
  KeyVaultConnection,
  KeyVaultConnectionList,
  VaultConnectionUses,
} from "../../api/client";
import { contoso, fabrikam, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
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
  selfRotation: selfRotation(),
  uses: noUses,
  health: "healthy",
  failingSince: null,
  lastTest: {
    ok: true,
    problem: null,
    message: "Lookout got a Key Vault token with it.",
    testedAt: "2026-11-23T09:12:00Z",
  },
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
          selfRotation: selfRotation({
            status: "blocked",
            expiryStatus: "unseen",
            expiresAt: null,
            clientSecretKeyId: null,
            problem: "This Organization has no Entra tenant registered. Register it.",
          }),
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
      "Lookout rotates it through Contoso workforce’s Entra connection.",
    );
    expect(within(first).getByText("Self-rotation: On")).toBeInTheDocument();
    const rotation = within(first).getByRole("group", {
      name: "Self-rotation of the Key Vault connection Vault writer",
    });
    expect(rotation).toHaveTextContent(/Client secret expires.*Last rotated by Lookout.*Never/);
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
    // Nothing claims it's rotated, and it says why not.
    expect(other).not.toHaveTextContent(/Lookout rotates it/);
    expect(within(other).getByText("Self-rotation: Can’t rotate")).toBeInTheDocument();
    expect(other).toHaveTextContent("Expiry unknown");
    expect(other).toHaveTextContent("This Organization has no Entra tenant registered.");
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
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    const first = await card();
    const test = within(first).getByRole("button", { name: "Test connection Vault writer" });
    await userEvent.click(test);
    expect(await within(first).findByRole("alert")).toHaveTextContent(
      "Connection failed. The client secret has expired.",
    );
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
    expect(await within(first).findByRole("status")).toHaveTextContent(
      /^Entra refused the client secret Lookout rotated to/,
    );
    expect(within(first).queryByRole("alert")).not.toBeInTheDocument();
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
      expect(within(first).getByRole("status")).toHaveTextContent(/^The connection works/);
    });
    // Editing it makes that out of date.
    await userEvent.click(within(first).getByRole("button", { name: "Edit Vault writer" }));
    expect(screen.queryByText(/^The connection works/)).not.toBeInTheDocument();
  });

  it("says how a connection is doing, and when Lookout checks it", async () => {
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
        {
          health: "retrying",
          lastTest: refused,
          uses: { ...noUses, vaults },
        },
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
      const { unmount } = open({ connections: [writer(over)] });
      const c = await card();
      expect(within(c).getByText(label, { exact: true })).toBeInTheDocument();
      for (const text of says)
        expect(c).toHaveTextContent(new RegExp(text.source.replace(/^\^|\$$/g, "")));
      // It was so when the page loaded, so nothing is read out.
      expect(within(c).queryByRole("alert")).not.toBeInTheDocument();
      unmount();
    }
  });

  it("leaves an unreadable client secret's checks to what it says of that", async () => {
    open({
      connections: [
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
      ],
    });
    const c = await card();
    expect(within(c).queryByText(/^Failing since/)).not.toBeInTheDocument();
    // Nothing was tested, whenever its last check was.
    expect(within(c).queryByText("Last tested")).not.toBeInTheDocument();
    expect(within(c).getByText("Checks").nextElementSibling).toHaveTextContent(
      /^Lookout can’t check this connection until its client secret is entered again\.$/,
    );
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
    expect(form).toHaveTextContent(
      /Lookout can rotate this client secret itself.*if the tenant is registered.*you replace it by hand/,
    );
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
    expect(await screen.findByText("Added Vault writer.")).toBeInTheDocument();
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

  it("says who'll rotate the client secret of the Entra tenant that's entered", async () => {
    open({ connections: [] });
    server.use(
      handlers.entraTenants({
        entraTenants: [
          {
            tenantId: id(10),
            displayName: "Contoso workforce",
            usersMaySignIn: false,
            connection: {
              clientId: id(12),
              clientSecretSetAt: "2026-11-20T09:00:00Z",
              clientSecretUnreadable: null,
            },
            writeMode: { mode: "tenant_wide", grantedPermissions: [], checkedAt: null },
            passwordLifetime: { status: "not_set", maxLifetime: null, days: null },
            sync: {
              inProgress: false,
              lastStartedAt: null,
              lastFinishedAt: null,
              lastSucceededAt: null,
              lastFullSyncAt: null,
              lastError: null,
              lastErrorAt: null,
              lagSeconds: null,
            },
            selfRotation: selfRotation(),
            appRegistrationCount: 0,
            createdAt: "2026-11-20T09:00:00Z",
          },
        ],
      }),
    );
    await userEvent.click(
      await screen.findByRole("button", { name: "Add a Key Vault connection" }),
    );
    const form = screen.getByRole("form", { name: "Add a Key Vault connection" });
    const tenant = within(form).getByLabelText("Tenant ID");
    await userEvent.type(tenant, id(10).toUpperCase());
    expect(
      await within(form).findByText(/through Contoso workforce’s Entra connection/),
    ).toBeInTheDocument();
    expect(form).toHaveTextContent(
      /when that connection may write to this app registration.*before the client secret expires or, if that connection can’t read the app registration, every week/,
    );
    // Half of one is nobody's yet.
    await userEvent.type(tenant, "{Backspace}");
    expect(form).toHaveTextContent(/if the tenant is registered/);
    expect(form).not.toHaveTextContent("Contoso workforce");
    await userEvent.type(tenant, "9");
    expect(form).toHaveTextContent(
      /You replace this client secret by hand.*isn’t registered, so Lookout can’t rotate the client secret, or warn you before it expires.*reminds Organization admins every week/,
    );
    expect(form).not.toHaveTextContent("Lookout can rotate this client secret itself");
  });

  it("claims nothing of an Entra tenant while it doesn't know which are registered", async () => {
    open({ connections: [] });
    server.use(handlers.entraTenantsFails());
    await userEvent.click(
      await screen.findByRole("button", { name: "Add a Key Vault connection" }),
    );
    const form = screen.getByRole("form", { name: "Add a Key Vault connection" });
    await userEvent.type(within(form).getByLabelText("Tenant ID"), id(10));
    expect(form).toHaveTextContent(/if the tenant is registered/);
    expect(form).not.toHaveTextContent(/The tenant isn’t registered/);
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
    const button = within(await card()).getByRole("button", {
      name: "Turn off self-rotation of the Key Vault connection Vault writer",
    });
    server.use(
      handlers.keyVaultConnections({
        connections: [writer({ selfRotation: off })],
        entraConnections: [],
      }),
    );
    await userEvent.click(button);
    expect(
      await within(await card()).findByRole("button", {
        name: "Turn on self-rotation of the Key Vault connection Vault writer",
      }),
    ).toBeInTheDocument();
    expect(sent).toEqual([{ enabled: false }]);
    expect(connectionId).toBe(id(1));
    expect(await card()).toHaveTextContent("Self-rotation: Off");
    expect(await card()).not.toHaveTextContent(/Lookout rotates it through/);
  });

  it("shows why the last self-rotation failed, and the client secrets it replaced", async () => {
    open({
      connections: [
        writer({
          selfRotation: selfRotation({
            status: "rotation_failing",
            consecutiveFailures: 5,
            lastError: "Entra didn't issue a token with the new client secret.",
            supersededClientSecrets: [{ keyId: id(60), expiresAt: "2027-01-01T00:00:00Z" }],
          }),
        }),
      ],
    });
    const first = await card();
    expect(first).toHaveTextContent(
      "The last self-rotation failed (5 in a row): Entra didn't issue a token",
    );
    expect(within(first).getByText(id(60))).toBeInTheDocument();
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
    expect(await screen.findByText("Saved Vault writer.")).toBeInTheDocument();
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
    expect(await screen.findByText("Removed Vault writer.")).toBeInTheDocument();
    expect(removed).toEqual(["Vault writer"]);
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Key Vault connections" })).toHaveFocus();
    });
  });
});
