import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type {
  EntraTenant,
  KeyVaultConnection,
  KeyVaultConnectionList,
  KeyVaultSettings,
  UnregisteredVault,
  UnregisteredVaultList,
  VaultConnectionUses,
} from "../../api/client";
import { contoso, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// The Key Vaults page's unregistered vaults: the setting, and those in use.

const id = (n: number) => `aaaaaaaa-0000-4000-8000-${String(n).padStart(12, "0")}`;

const tenant = (n: number, displayName: string): EntraTenant => ({
  tenantId: id(n),
  displayName,
  usersMaySignIn: false,
  connection: {
    clientId: id(n + 1),
    clientSecretSetAt: "2026-11-10T09:00:00Z",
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
    failingSince: null,
    lagSeconds: null,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 3,
  createdAt: "2026-11-10T09:00:00Z",
});
const workforce = tenant(10, "Contoso workforce");
const b2c = tenant(20, "Contoso B2C");
const noUses: VaultConnectionUses = {
  vaults: [],
  vaultBindingCount: 0,
  unregisteredVaults: false,
  unregisteredBindingCount: 0,
};
const writer: KeyVaultConnection = {
  id: id(50),
  version: 2,
  displayName: "Vault writer",
  tenantId: workforce.tenantId,
  entraTenantName: workforce.displayName,
  clientId: id(51),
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
};
/** The connections there are to choose: these Entra tenants', and Key Vault connections. */
const connectionsOf = (
  tenants: EntraTenant[],
  keyVault: KeyVaultConnection[] = [],
): KeyVaultConnectionList => ({
  connections: keyVault,
  entraConnections: tenants.map((t) => ({
    entraTenantId: t.tenantId,
    displayName: t.displayName,
    clientId: t.connection.clientId,
    writeMode: t.writeMode.mode,
    uses: noUses,
  })),
});
const ref = (t: EntraTenant) =>
  ({
    kind: "entra",
    id: t.tenantId,
    entraTenantId: t.tenantId,
    displayName: t.displayName,
  }) as const;
const writerRef = {
  kind: "key_vault",
  id: writer.id,
  entraTenantId: writer.tenantId,
  displayName: writer.displayName,
} as const;

const settings = (over: Partial<KeyVaultSettings> = {}): KeyVaultSettings => ({
  unregisteredVaults: "allowed",
  unregisteredVaultConnection: null,
  teamDefaultVaultUris: [],
  version: 4,
  unregisteredBindingCount: 19,
  ...over,
});

const vault = (over: Partial<UnregisteredVault> = {}): UnregisteredVault => ({
  vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
  registeredVault: null,
  connections: [ref(workforce)],
  teams: [
    { id: id(33), name: "Identity" },
    { id: id(31), name: "Payments" },
  ],
  bindings: 17,
  ...over,
});

const list = (
  vaults: UnregisteredVault[] = [],
  over: Partial<UnregisteredVaultList> = {},
): UnregisteredVaultList => ({
  vaults,
  total: vaults.length,
  bindingsTotal: vaults.reduce((n, v) => n + v.bindings, 0),
  nextCursor: null,
  ...over,
});

function open(s: KeyVaultSettings = settings(), l: UnregisteredVaultList = list()) {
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
    handlers.keyVaultConnections(connectionsOf([workforce, b2c], [writer])),
    handlers.teams({ teams: [] }),
    handlers.registeredVaults([]),
    handlers.keyVaultSettings(s),
    handlers.unregisteredVaults(l),
    handlers.updateKeyVaultSettings(settings({ version: s.version + 1 }), record),
  );
  return { sent, ...renderApp("/o/contoso/key-vaults") };
}

const card = () => screen.findByRole("region", { name: "New bindings to unregistered vaults" });
const change = "Change the setting for unregistered vaults";
async function openSettings() {
  await userEvent.click(await screen.findByRole("button", { name: change }));
  return screen.findByRole("form", { name: "Unregistered vaults" });
}
const connection = (form: HTMLElement) =>
  within(form).getByLabelText("Connection for unregistered vaults");
const only = (form: HTMLElement) =>
  within(form).getByRole("radio", { name: "Registered vaults only" });
const any = (form: HTMLElement) =>
  within(form).getByRole("radio", { name: "Registered vaults, or any vault URI" });

describe("the setting for unregistered vaults", () => {
  it("says they're allowed, with the app registration's own Entra tenant's connection", async () => {
    open();
    const c = await card();
    expect(within(c).getByText("Allowed")).toBeInTheDocument();
    expect(c).toHaveTextContent(
      "Connection for new bindings: the app registration’s own Entra tenant’s Entra connection.",
    );
    expect(c).toHaveTextContent(
      "Any Team owner can bind to any unregistered vault that connection can write to.",
    );
    expect(within(c).queryByRole("link")).toBeNull();
  });

  it("names the connection chosen, a link to its Entra tenant", async () => {
    open(settings({ unregisteredVaultConnection: ref(workforce) }));
    const c = await card();
    expect(c).toHaveTextContent(
      "Connection for new bindings: Contoso workforce’s Entra connection.",
    );
    expect(within(c).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
  });

  it("says only Registered vaults are allowed, and which connection is kept", async () => {
    open(settings({ unregisteredVaults: "registered_only" }));
    const c = await card();
    expect(within(c).getByText("Registered vaults only")).toBeInTheDocument();
    expect(c).toHaveTextContent("Those on unregistered vaults keep rotating, as they are.");
    expect(c).not.toHaveTextContent("If you allow them again");
    expect(c).not.toHaveTextContent("Any Team owner");
  });

  it("says which connection is kept while it has no effect", async () => {
    open(
      settings({
        unregisteredVaults: "registered_only",
        unregisteredVaultConnection: ref(workforce),
      }),
    );
    expect(await card()).toHaveTextContent(
      "If you allow them again, the connection is Contoso workforce’s Entra connection.",
    );
  });

  it("allows only Registered vaults, keeping the connection", async () => {
    const { sent } = open(settings({ unregisteredVaultConnection: ref(workforce) }));
    const form = await openSettings();
    expect(any(form)).toBeChecked();
    expect(connection(form)).toHaveDisplayValue("Contoso workforce");
    await userEvent.click(only(form));
    // Nothing to warn of, and the connection has no effect.
    expect(form).not.toHaveTextContent("Any Team owner can then write");
    expect(connection(form)).toHaveAccessibleDescription(
      "It has no effect while only Registered vaults are allowed.",
    );
    expect(form).toHaveTextContent(
      "Nothing changes for the 19 Rotation bindings on unregistered vaults.",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          unregisteredVaults: "registered_only",
          unregisteredVaultConnection: { kind: "entra", id: workforce.tenantId },
          version: 4,
        },
      ]);
    });
    expect(
      await screen.findByText("Saved the setting for unregistered vaults."),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    expect(screen.getByRole("button", { name: change })).toHaveFocus();
  });

  it("says whose default Key Vault allowing only Registered vaults clears", async () => {
    open(
      settings({
        teamDefaultVaultUris: [
          {
            teamId: "t1",
            team: "Identity",
            vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
            locked: true,
          },
          {
            teamId: "t2",
            team: "Payments",
            vaultUri: "https://kv-contoso-old.vault.azure.net/",
            locked: false,
          },
        ],
      }),
    );
    const form = await openSettings();
    expect(form).not.toHaveTextContent("clears the default Key Vault");
    await userEvent.click(only(form));
    expect(form).toHaveTextContent(
      "Allowing only Registered vaults clears the default Key Vault of 2 Teams.",
    );
    expect(form).toHaveTextContent(
      "Identity (kv-contoso-legacy.vault.azure.net, Locked), Payments (kv-contoso-old.vault.azure.net). Each Team’s Activity records it.",
    );
  });

  it("allows them with one connection, warning what that lets Team owners do", async () => {
    const { sent } = open(
      settings({ unregisteredVaults: "registered_only", unregisteredBindingCount: 0 }),
    );
    const form = await openSettings();
    expect(only(form)).toBeChecked();
    expect(within(form).queryByLabelText("Connection for unregistered vaults")).toBeNull();
    expect(form).not.toHaveTextContent("Nothing changes for");
    await userEvent.click(any(form));
    // It isn't "as today": they aren't allowed today.
    expect(connection(form)).toHaveDisplayValue("The app registration’s own Entra tenant’s");
    expect(form).toHaveTextContent(
      "Any Team owner can then write to any vault the Entra connection of their app registration’s own Entra tenant can write to",
    );
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(connection(form), "Contoso B2C");
    expect(form).toHaveTextContent(
      "Any Team owner can then write to any vault Contoso B2C’s Entra connection can write to",
    );
    expect(form).toHaveTextContent(
      "Whichever Entra tenant their app registration is in, except for Registered vaults that aren’t shared with their Team.",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          unregisteredVaults: "allowed",
          unregisteredVaultConnection: { kind: "entra", id: b2c.tenantId },
          version: 4,
        },
      ]);
    });
  });

  it("goes back to each app registration's own Entra tenant's, even while it has no effect", async () => {
    const { sent } = open(
      settings({
        unregisteredVaults: "registered_only",
        unregisteredVaultConnection: ref(workforce),
        unregisteredBindingCount: 1,
      }),
    );
    const form = await openSettings();
    expect(form).toHaveTextContent(
      "Nothing changes for the 1 Rotation binding on unregistered vaults.",
    );
    expect(form).toHaveTextContent("It keeps rotating, with the connection it has");
    await userEvent.selectOptions(connection(form), "The app registration’s own Entra tenant’s");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        { unregisteredVaults: "registered_only", unregisteredVaultConnection: null, version: 4 },
      ]);
    });
  });

  it("marks what it is today", async () => {
    open();
    const form = await openSettings();
    expect(connection(form)).toHaveDisplayValue(
      "The app registration’s own Entra tenant’s (as today)",
    );
  });

  it("names a Key Vault connection, a link to it, and chooses one", async () => {
    const { sent } = open(settings({ unregisteredVaultConnection: writerRef }));
    const c = await card();
    expect(c).toHaveTextContent(
      "Connection for new bindings: the Key Vault connection Vault writer.",
    );
    expect(within(c).getByRole("link", { name: "Vault writer" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/connections/${writer.id}`,
    );
    const form = await openSettings();
    await within(form).findByRole("option", { name: "Contoso B2C" });
    expect(connection(form)).toHaveDisplayValue("Vault writer");
    expect(
      within(form).getByText(
        "Any Team owner can then write to any vault the Key Vault connection Vault writer can write to",
      ),
    ).toBeInTheDocument();
    await userEvent.selectOptions(connection(form), "Contoso workforce");
    await userEvent.selectOptions(connection(form), "Vault writer");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          unregisteredVaults: "allowed",
          unregisteredVaultConnection: { kind: "key_vault", id: writer.id },
          version: 4,
        },
      ]);
    });
  });

  it("keeps the connection chosen while the list loads again without it, and one saved that isn't in it", async () => {
    const { sent, queryClient } = open(settings({ unregisteredVaultConnection: ref(workforce) }));
    server.use(handlers.keyVaultConnections(connectionsOf([b2c])));
    const form = await openSettings();
    await within(form).findByRole("option", { name: "Contoso B2C" });
    expect(connection(form)).toHaveDisplayValue("Contoso workforce");
    await userEvent.selectOptions(connection(form), "Contoso B2C");
    // Its Entra tenant is removed, and the list loads again.
    server.use(handlers.keyVaultConnections(connectionsOf([tenant(40, "Contoso new")])));
    await queryClient.invalidateQueries({
      queryKey: ["orgs", "contoso", "key-vaults", "connections"],
    });
    await within(form).findByRole("option", { name: "Contoso new" });
    expect(connection(form)).toHaveDisplayValue("Contoso B2C");
    expect(form).toHaveTextContent("any vault Contoso B2C’s Entra connection can write to");
    expect(within(form).getByRole("option", { name: "Contoso workforce" })).toBeInTheDocument();
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([
        expect.objectContaining({
          unregisteredVaultConnection: { kind: "entra", id: b2c.tenantId },
        }),
      ]);
    });
  });

  it("loads the setting again when it's refused, so the page shows what it is now", async () => {
    open();
    const form = await openSettings();
    server.use(
      handlers.keyVaultSettings(settings({ unregisteredVaults: "registered_only", version: 5 })),
      handlers.updateKeyVaultSettingsFails(409, "settings_changed", "It changed."),
    );
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("It changed.");
    await waitFor(() => {
      expect(
        screen.getByText("A new Rotation binding, or one that moves, needs", { exact: false }),
      ).toBeInTheDocument();
    });
    expect(any(form)).toBeChecked();
  });

  it("keeps what it opened with while it changes behind it, and says so when it's refused", async () => {
    const { sent, queryClient } = open();
    const form = await openSettings();
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(connection(form), "Contoso B2C");
    // Another Organization admin turns it off.
    const message = "Another Organization admin changed this setting since you opened it.";
    server.use(
      handlers.keyVaultSettings(
        settings({
          unregisteredVaults: "registered_only",
          version: 5,
          unregisteredBindingCount: 3,
        }),
      ),
      handlers.updateKeyVaultSettingsFails(409, "settings_changed", message, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    // Behind the dialog.
    await waitFor(() => {
      expect(
        screen.getByText("Registered vaults only", { ignore: "label *, label" }),
      ).toBeInTheDocument();
    });
    expect(any(form)).toBeChecked();
    expect(connection(form)).toHaveDisplayValue("Contoso B2C");
    expect(form).toHaveTextContent("Nothing changes for the 19 Rotation bindings");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(message);
    expect(sent).toEqual([expect.objectContaining({ version: 4 })]);
    // Reopened, it starts from the setting as it is now.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    const again = await openSettings();
    expect(only(again)).toBeChecked();
    expect(within(again).queryByRole("alert")).toBeNull();
  });
});

describe("the unregistered vaults in use", () => {
  const rows = async () => {
    await screen.findByText(/unregistered vaults? · /);
    return within(screen.getByRole("table", { name: "Unregistered vaults" }))
      .getAllByRole("row")
      .slice(1);
  };

  it("are listed with what reaches them, whose they are, and what to do", async () => {
    open(
      settings(),
      list([
        vault(),
        vault({
          vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
          registeredVault: { id: id(1), name: "Payments production" },
          connections: [ref(b2c), ref(workforce)],
          teams: [{ id: id(33), name: "Identity" }],
          bindings: 2,
        }),
      ]),
    );
    const status = await screen.findByText("unregistered vaults · 19 Rotation bindings");
    expect(status).toHaveRole("status");
    expect(status).toHaveTextContent(/^2 unregistered vaults · 19 Rotation bindings$/);
    const [first, second] = (await rows()) as [HTMLElement, HTMLElement];
    expect(first).toHaveTextContent("kv-contoso-legacy.vault.azure.net");
    expect(first).toHaveTextContent("Reached with Contoso workforce");
    expect(first).not.toHaveTextContent("Registered as");
    expect(within(first).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
    expect(within(first).getByRole("link", { name: "Identity" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${id(33)}`,
    );
    expect(within(first).getByRole("link", { name: "Payments" })).toBeInTheDocument();
    expect(within(first).getByText("17")).toBeInTheDocument();
    expect(
      within(first).getByRole("button", { name: "Register kv-contoso-legacy.vault.azure.net" }),
    ).toBeInTheDocument();

    expect(second).toHaveTextContent("Reached with Contoso B2C, Contoso workforce");
    expect(second).toHaveTextContent("Registered as Payments production");
    expect(within(second).getByRole("link", { name: "Payments production" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${id(1)}`,
    );
    expect(
      within(second).getByRole("link", {
        name: "Review the Rotation bindings on kv-contoso-pay-prod.vault.azure.net",
      }),
    ).toHaveAttribute("href", `/o/contoso/key-vaults/${id(1)}#bindings`);
    expect(within(second).queryByRole("button")).toBeNull();
  });

  it("say when there are none, and when there are more than are listed", async () => {
    const { unmount } = open();
    expect(
      await screen.findByText("No Rotation binding writes to an unregistered vault."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: "Unregistered vaults" })).toBeNull();
    unmount();
    open(settings(), list([vault()], { total: 252, bindingsTotal: 1254, nextCursor: "next" }));
    // The count is of them all, and the foot says how many are shown.
    expect(
      await screen.findByText("unregistered vaults · 1,254 Rotation bindings"),
    ).toHaveTextContent(/^252 unregistered/);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 1 of 252");
    expect(screen.getByRole("button", { name: "Show 25 more" })).toBeInTheDocument();
  });

  it("open the Register dialog with their URI, and go back to the list once it's registered", async () => {
    open(settings(), list([vault()]));
    const sent: unknown[] = [];
    server.use(
      handlers.registerKeyVault(
        {
          id: id(1),
          version: 1,
          name: "Legacy",
          vaultUri: vault().vaultUri,
          connection: { ...ref(workforce), clientId: id(11) },
          sharing: { allTeams: false, teams: [] },
          bindingCount: 0,
          failingBindingCount: 0,
          unregisteredBindingCount: 17,
          health: "not_tested",
          failingSince: null,
          lastTest: null,
          lastWrittenAt: null,
          createdAt: "2026-11-24T09:00:00Z",
        },
        (r) => {
          void r
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    const name = "Register kv-contoso-legacy.vault.azure.net";
    await userEvent.click(await screen.findByRole("button", { name }));
    let form = screen.getByRole("form", { name: "Register a vault" });
    expect(within(form).getByLabelText("Vault URI")).toHaveValue(vault().vaultUri);
    expect(within(form).getByLabelText("Name")).toHaveValue("");
    await userEvent.type(within(form).getByLabelText("Name"), "Left behind");
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.getByRole("button", { name })).toHaveFocus();
    });

    // The page's own action starts with none, and nothing left behind.
    await userEvent.click(screen.getByRole("button", { name: "Register a vault" }));
    form = screen.getByRole("form", { name: "Register a vault" });
    expect(within(form).getByLabelText("Vault URI")).toHaveValue("");
    expect(within(form).getByLabelText("Name")).toHaveValue("");
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Register a vault" })).toHaveFocus();
    });

    await userEvent.click(screen.getByRole("button", { name }));
    form = screen.getByRole("form", { name: "Register a vault" });
    await userEvent.type(within(form).getByLabelText("Name"), "Legacy");
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso workforce");
    server.use(
      handlers.unregisteredVaults(
        list([vault({ registeredVault: { id: id(1), name: "Legacy" } })]),
      ),
    );
    await userEvent.click(within(form).getByRole("button", { name: "Test and register" }));
    expect(await screen.findByText("Registered as")).toBeInTheDocument();
    expect(sent).toEqual([expect.objectContaining({ name: "Legacy", vaultUri: vault().vaultUri })]);
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
    // What opened it has gone, as it's registered now.
    expect(screen.queryByRole("button", { name })).toBeNull();
    expect(screen.getByRole("heading", { name: "Unregistered vaults" })).toHaveFocus();
  });
});
