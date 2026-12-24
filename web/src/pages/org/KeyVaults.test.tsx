import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type {
  EntraTenant,
  KeyVaultConnection,
  KeyVaultConnectionList,
  KeyVaultSettings,
  RegisteredVault,
  RegisteredVaultBinding,
  RegisteredVaultDetail,
  Team,
  UnregisteredVault,
  UnregisteredVaultList,
  VaultConnectionUses,
} from "../../api/client";
import { registeredVaultQuery } from "../../api/queries";
import { formatTimeOfDay } from "../../rotation";
import { contoso, fabrikam, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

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

const team = (n: number, name: string): Team => ({
  id: id(n),
  name,
  memberCount: 1,
  myRole: null,
  canManage: true,
  owners: [],
  createdAt: "2026-11-10T09:00:00Z",
  myMembershipRequest: null,
});
const payments = team(31, "Payments");
const platform = team(32, "Platform");
const identity = team(33, "Identity");
const storefront = team(34, "Storefront");
const ref = (t: Team) => ({ id: t.id, name: t.name });

const vault = (overrides: Partial<RegisteredVault> = {}): RegisteredVault => ({
  id: id(1),
  version: 3,
  name: "Payments production",
  vaultUri: "https://kv-contoso-pay.vault.azure.net/",
  connection: {
    kind: "entra",
    id: workforce.tenantId,
    entraTenantId: workforce.tenantId,
    displayName: workforce.displayName,
    clientId: workforce.connection.clientId,
  },
  sharing: { allTeams: false, teams: [ref(payments), ref(platform)] },
  bindingCount: 41,
  failingBindingCount: 0,
  unregisteredBindingCount: 0,
  health: "healthy",
  failingSince: null,
  lastTest: {
    ok: true,
    problem: null,
    message: "Lookout reached the vault and may read it. Only a rotation proves it may write.",
    testedAt: "2026-11-23T09:12:00Z",
  },
  lastWrittenAt: "2026-11-22T02:00:00Z",
  createdAt: "2026-11-20T09:00:00Z",
  ...overrides,
});

const binding = (
  n: number,
  name: string,
  overrides: Partial<RegisteredVaultBinding> = {},
): RegisteredVaultBinding => ({
  id: id(100 + n),
  appRegistrationId: id(200 + n),
  appRegistrationName: name,
  entraTenantId: workforce.tenantId,
  entraTenantName: workforce.displayName,
  teamId: payments.id,
  teamName: payments.name,
  keyVaultSecretName: `${name}-client-secret`,
  state: "active",
  failingSince: null,
  consecutiveFailures: 0,
  rotationQueued: false,
  rotation: null,
  schedule: {
    lifetimeDays: 180,
    rotationThresholdDays: 30,
    headsUpOffsetDays: 40,
    deletionWarningOffsetDays: 15,
    gracePeriodDays: 0,
  },
  invalidReason: null,
  currentClientSecret: {
    keyId: id(300 + n),
    clientSecretId: id(400 + n),
    displayName: `Lookout: ${name}-client-secret`,
    hint: "abc",
    endAt: "2099-04-02T09:00:00Z",
    cleanupAt: null,
    addedAt: "2026-11-01T09:00:00Z",
    supersededAt: null,
    cleanupQueued: false,
    cleanupError: null,
    interruptedRotation: false,
  },
  registered: true,
  ...overrides,
});

/** A Registered vault's detail, with the first page of its Rotation bindings and their total. */
type DetailWithBindings = RegisteredVaultDetail & {
  bindings: RegisteredVaultBinding[];
  bindingsTotal: number;
};

const detail = (overrides: Partial<DetailWithBindings> = {}): DetailWithBindings => ({
  vault: vault(),
  teamDefaults: [],
  teamBindings: [
    { teamId: payments.id, teamName: payments.name, bindings: 38 },
    { teamId: platform.id, teamName: platform.name, bindings: 3 },
  ],
  bindings: [binding(1, "checkout-api"), binding(2, "ledger-sync", { state: "failing" })],
  bindingsTotal: 41,
  ...overrides,
});

/**
 * A Registered vault's page: the vault, and its Rotation bindings, which
 * are a list of their own, one page of them.
 */
function vaultPage({ bindings, bindingsTotal, ...vaultDetail }: DetailWithBindings) {
  return [
    handlers.registeredVault(vaultDetail),
    handlers.registeredVaultBindings({
      bindings,
      total: bindingsTotal,
      nextCursor: bindings.length < bindingsTotal ? "next" : null,
    }),
  ];
}

/** Unregistered vaults allowed, as in an Organization from before the setting. */
const allowed: KeyVaultSettings = {
  unregisteredVaults: "allowed",
  unregisteredVaultConnection: null,
  teamDefaultVaultUris: [],
  version: 4,
  unregisteredBindingCount: 19,
};

/** The unregistered vaults in use. */
const inUse = (
  vaults: UnregisteredVault[] = [],
  totals: Partial<UnregisteredVaultList> = {},
): UnregisteredVaultList => ({
  vaults,
  total: vaults.length,
  bindingsTotal: vaults.reduce((n, v) => n + v.bindings, 0),
  nextCursor: null,
  ...totals,
});

/** Signs in to Contoso, as its Organization admin. */
function asAdmin() {
  server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(contoso));
  server.use(handlers.entraTenants({ entraTenants: [workforce, b2c] }));
  server.use(handlers.keyVaultConnections(connectionsOf([workforce, b2c], [writer])));
  server.use(handlers.teams({ teams: [payments, platform, identity, storefront] }));
  server.use(handlers.keyVaultSettings(allowed), handlers.unregisteredVaults(inUse()));
}

/** The line above a Registered vault's Rotation bindings that counts them. */
function countLine(): HTMLElement {
  const line = screen
    .getAllByRole("status")
    .find((s) => /^[\d,]+ Rotation bindings?\b/.test(s.textContent));
  if (!line) throw new Error("There's no line counting the Rotation bindings");
  return line;
}

/** Has the page measure the width of what it measures, which it does with a ResizeObserver, as width. */
function stubWidth(width: number) {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private readonly callback: ResizeObserverCallback) {}
      observe() {
        this.callback(
          [{ contentRect: { width } } as ResizeObserverEntry],
          this as unknown as ResizeObserver,
        );
      }
      disconnect() {
        // Nothing to stop.
      }
    },
  );
}

/** Collects the bodies a handler was sent. */
function bodies() {
  const sent: unknown[] = [];
  return {
    sent,
    record: (request: Request) => {
      void request
        .clone()
        .json()
        .then((body: unknown) => sent.push(body));
    },
  };
}

describe("Key Vaults", () => {
  it("lists how each Registered vault is doing, and counts those failing", async () => {
    asAdmin();
    const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
    const tested = (ok: boolean, minutes: number) => ({
      ok,
      problem: ok ? null : ("unreachable" as const),
      message: "What it found.",
      testedAt: ago(minutes),
    });
    server.use(
      handlers.registeredVaults([
        vault({ lastTest: tested(true, 121) }),
        vault({
          id: id(2),
          name: "B",
          health: "failing",
          failingSince: "2026-11-24T21:40:00Z",
          lastTest: tested(false, 5),
        }),
        vault({ id: id(3), name: "C", health: "retrying", lastTest: tested(false, 4) }),
        vault({ id: id(4), name: "D", health: "unknown", lastTest: tested(true, 3 * 24 * 60 + 1) }),
        vault({ id: id(5), name: "E", health: "not_tested", lastTest: null }),
      ]),
    );
    renderApp("/o/contoso/key-vaults");
    const status = await screen.findByText("Registered vaults · 205 Rotation bindings · 1 failing");
    expect(status).toHaveRole("status");
    expect(status).toHaveTextContent(/^5 Registered vaults · 205 Rotation bindings · 1 failing$/);
    const rows = within(screen.getByRole("table", { name: "Registered vaults" }))
      .getAllByRole("row")
      .slice(1);
    const health = rows.map((r) => within(r).getAllByRole("cell")[3]?.textContent);
    expect(health[0]).toBe("HealthyChecked 2 h ago");
    expect(health[1]).toMatch(/^FailingSince .*2026/);
    expect(health.slice(2)).toEqual([
      "Check failed, retryingChecked 4 min ago",
      "UnknownLast checked 3 days ago",
      "Not checked yet",
    ]);
  });

  it("lists the Registered vaults, with their connection, Teams and bindings", async () => {
    asAdmin();
    server.use(
      handlers.registeredVaults([
        vault(),
        vault({
          id: id(2),
          name: "Shared platform",
          vaultUri: "https://kv-contoso-platform.vault.azure.net/",
          sharing: { allTeams: true, teams: [] },
          bindingCount: 1,
          failingBindingCount: 1,
        }),
        vault({
          id: id(3),
          name: "Storefront sign-in",
          vaultUri: "https://kv-contoso-storefront.vault.azure.net/",
          sharing: {
            allTeams: false,
            teams: [ref(identity), ref(payments), ref(platform), ref(storefront)],
          },
          bindingCount: 0,
          unregisteredBindingCount: 2,
          failingBindingCount: 1,
        }),
      ]),
    );
    renderApp("/o/contoso/key-vaults");

    const status = await screen.findByText("Registered vaults · 42 Rotation bindings");
    expect(status).toHaveRole("status");
    expect(status).toHaveTextContent(/^3 Registered vaults · 42 Rotation bindings$/);
    const rows = within(screen.getByRole("table", { name: "Registered vaults" })).getAllByRole(
      "row",
    );
    const [, first, second, third] = rows as [HTMLElement, HTMLElement, HTMLElement, HTMLElement];
    expect(within(first).getByRole("link", { name: "Payments production" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${id(1)}`,
    );
    expect(within(first).getByText("kv-contoso-pay.vault.azure.net")).toBeInTheDocument();
    expect(within(first).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
    expect(within(first).getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${payments.id}`,
    );
    expect(within(first).getByRole("button", { name: "and 1 more Team: Platform" })).toBeVisible();
    expect(
      within(first).getByRole("link", { name: "41 Rotation bindings on Payments production" }),
    ).toHaveAttribute("href", `/o/contoso/key-vaults/${id(1)}#bindings`);

    expect(within(second).getByText("All Teams")).toBeInTheDocument();
    // The Pill about the count goes before it, so every count ends at the
    // cell's edge (direction.md §3, Tables).
    const bindings = within(second).getAllByRole("cell").at(-1);
    expect(bindings).toHaveTextContent(/^1 failing1$/);
    expect(bindings?.lastElementChild).toHaveAccessibleName(
      "1 Rotation binding on Shared platform",
    );

    // One Team, then a count of the rest, which shows them. No bindings is no link.
    expect(within(third).getByRole("link", { name: "Identity" })).toBeInTheDocument();
    expect(within(third).queryByRole("link", { name: "Payments" })).not.toBeInTheDocument();
    expect(within(third).getByText("2 more as an unregistered vault")).toBeInTheDocument();
    // Failing counts those that reach it unregistered too, so it says of
    // how many in all, as the count beside it is of those on it (#491).
    expect(within(third).getAllByRole("cell").at(-1)).toHaveTextContent(
      /^1 of 2 failing02 more as an unregistered vault$/,
    );
    expect(within(third).queryByRole("link", { name: /Rotation binding/ })).not.toBeInTheDocument();
    const count = within(third).getByRole("button", {
      name: "and 3 more Teams: Payments, Platform, Storefront",
    });
    expect(count).toHaveTextContent(/^and 3 more Teams$/);
    await userEvent.click(count);
    const more = await screen.findByRole("dialog", {
      name: "More Teams Storefront sign-in is shared with",
    });
    expect(
      within(more)
        .getAllByRole("link")
        .map((l) => l.textContent),
    ).toEqual(["Payments", "Platform", "Storefront"]);
  });

  it("has both lists' status lines while they load, empty, so their counts are announced", async () => {
    let load: () => void = () => undefined;
    const loaded = new Promise<void>((resolve) => {
      load = resolve;
    });
    asAdmin();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/key-vaults", async () => {
        await loaded;
        return HttpResponse.json({ vaults: [vault()] });
      }),
      http.get("*/api/v1/orgs/:orgSlug/unregistered-vaults", async () => {
        await loaded;
        return HttpResponse.json({ vaults: [], total: 0, bindingsTotal: 0 });
      }),
    );
    renderApp("/o/contoso/key-vaults");
    await waitFor(() => {
      expect(screen.getAllByRole("status")).toHaveLength(2);
    });
    const [registered, unregistered] = screen.getAllByRole("status");
    expect(registered).toBeEmptyDOMElement();
    expect(unregistered).toBeEmptyDOMElement();
    load();
    await waitFor(() => {
      expect(registered).toHaveTextContent(/^1 Registered vault · /);
      expect(unregistered).toHaveTextContent(/^0 unregistered vaults$/);
    });
  });

  it("says when there are none", async () => {
    asAdmin();
    server.use(handlers.registeredVaults([]));
    renderApp("/o/contoso/key-vaults");
    expect(await screen.findByText("No Registered vaults yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Register a vault" })).toBeInTheDocument();
  });

  it("is in the sidebar, and open, for Organization admins only", async () => {
    server.use(handlers.getMe(testMeWithOrgs), handlers.getOrganization(fabrikam));
    renderApp("/o/fabrikam/key-vaults");
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Key Vaults" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Register a vault" })).not.toBeInTheDocument();
  });

  it("registers a vault shared with selected Teams", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(handlers.registeredVaults([]), handlers.registerKeyVault(vault(), record));
    renderApp("/o/contoso/key-vaults");
    expect(await screen.findByRole("link", { name: "Key Vaults" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    await userEvent.click(await screen.findByRole("button", { name: "Register a vault" }));
    const form = screen.getByRole("form", { name: "Register a vault" });
    await userEvent.type(within(form).getByLabelText("Name"), " Payments production ");
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://kv-contoso-pay.vault.azure.net/",
    );
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso workforce");
    expect(within(form).getByRole("radio", { name: "Selected Teams" })).toBeChecked();
    const search = within(form).getByRole("combobox", { name: "Add a Team" });
    for (const name of ["Payments", "Platform", "Identity"]) {
      await userEvent.type(search, name);
      // The list opens in a popover, outside the form.
      await userEvent.click(await screen.findByRole("option", { name }));
    }
    const chips = within(form).getByRole("list", { name: "Teams this vault is shared with" });
    await userEvent.click(within(chips).getByRole("button", { name: "Remove Platform" }));
    await userEvent.click(within(form).getByRole("button", { name: "Test and register" }));

    await waitFor(() => {
      expect(sent).toEqual([
        {
          name: "Payments production",
          vaultUri: "https://kv-contoso-pay.vault.azure.net/",
          connection: { kind: "entra", id: workforce.tenantId },
          sharing: { allTeams: false, teamIds: [payments.id, identity.id] },
        },
      ]);
    });
    expect(await screen.findByText("Registered Payments production.")).toBeInTheDocument();
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });
  });

  it("says which Teams' default Key Vault registering it changes or clears", async () => {
    asAdmin();
    server.use(
      handlers.registeredVaults([]),
      handlers.keyVaultSettings({
        ...allowed,
        teamDefaultVaultUris: [
          {
            teamId: payments.id,
            team: "Payments",
            vaultUri: "https://kv-contoso-pay.vault.azure.net/",
            locked: false,
          },
          {
            teamId: identity.id,
            team: "Identity",
            vaultUri: "https://kv-contoso-pay.vault.azure.net/",
            locked: true,
          },
          {
            teamId: platform.id,
            team: "Platform",
            vaultUri: "https://kv-contoso-other.vault.azure.net/",
            locked: false,
          },
        ],
      }),
    );
    renderApp("/o/contoso/key-vaults");
    await userEvent.click(await screen.findByRole("button", { name: "Register a vault" }));
    const form = screen.getByRole("form", { name: "Register a vault" });
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://KV-contoso-pay.vault.azure.net",
    );
    // Shared with no Team yet, it clears both.
    expect(
      await within(form).findByText(
        "It’s the default Key Vault of Payments and Identity (Locked), by its URI. Registering it clears those defaults, and the Lock, as it isn’t shared with those Teams.",
      ),
    ).toBeInTheDocument();
    const search = within(form).getByRole("combobox", { name: "Add a Team" });
    await userEvent.type(search, "Payments");
    await userEvent.click(await screen.findByRole("option", { name: "Payments" }));
    expect(form).toHaveTextContent(
      "It’s the default Key Vault of Payments and Identity (Locked), by its URI. Registering it makes the Payments Team’s default this Registered vault, and clears the Identity Team’s, which it isn’t shared with, and the Lock.",
    );
    // Named once.
    expect(form.textContent.match(/It’s the default Key Vault of/g)).toHaveLength(1);
    expect(form).not.toHaveTextContent("Platform");
    // Shared with Identity too, both become it.
    await userEvent.type(search, "Identity");
    await userEvent.click(await screen.findByRole("option", { name: "Identity" }));
    expect(form).toHaveTextContent(
      "It’s the default Key Vault of Payments and Identity, by its URI. Registering it makes their defaults this Registered vault.",
    );
  });

  it("shows why a vault failed its check, and shares it with All Teams", async () => {
    asAdmin();
    const { sent, record } = bodies();
    const message =
      "Lookout checked the vault before saving, and the check failed. Grant Contoso workforce's Entra connection Key Vault Secrets Officer on this vault.";
    server.use(
      handlers.registeredVaults([]),
      handlers.registerKeyVaultFails("key_vault_forbidden", message),
    );
    renderApp("/o/contoso/key-vaults");
    await userEvent.click(await screen.findByRole("button", { name: "Register a vault" }));
    const form = screen.getByRole("form", { name: "Register a vault" });
    await userEvent.type(within(form).getByLabelText("Name"), "Payments");
    await userEvent.type(within(form).getByLabelText("Vault URI"), "https://kv.vault.azure.net/");
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso B2C");
    await userEvent.click(within(form).getByRole("radio", { name: "All Teams" }));
    expect(within(form).queryByRole("combobox", { name: "Add a Team" })).not.toBeInTheDocument();
    await userEvent.click(within(form).getByRole("button", { name: "Test and register" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(message);

    server.use(handlers.registerKeyVault(vault(), record));
    await userEvent.click(within(form).getByRole("button", { name: "Test and register" }));
    await waitFor(() => {
      expect(sent).toEqual([
        expect.objectContaining({
          connection: { kind: "entra", id: b2c.tenantId },
          sharing: { allTeams: true },
        }),
      ]);
    });
  });

  it("registers one reached with a Key Vault connection, chosen apart from an Entra connection", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(handlers.registeredVaults([]), handlers.registerKeyVault(vault(), record));
    renderApp("/o/contoso/key-vaults");
    await userEvent.click(await screen.findByRole("button", { name: "Register a vault" }));
    const form = screen.getByRole("form", { name: "Register a vault" });
    await userEvent.type(within(form).getByLabelText("Name"), "Payments");
    await userEvent.type(within(form).getByLabelText("Vault URI"), "https://kv.vault.azure.net/");
    const own = await within(form).findByRole("group", { name: "Key Vault connections" });
    expect(
      within(own)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Vault writer"]);
    const entra = within(form).getByRole("group", { name: "Entra connections" });
    expect(
      within(entra)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual(["Contoso workforce", "Contoso B2C"]);
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Vault writer");
    await userEvent.click(within(form).getByRole("button", { name: "Test and register" }));
    await waitFor(() => {
      expect(sent).toEqual([
        expect.objectContaining({ connection: { kind: "key_vault", id: writer.id } }),
      ]);
    });
  });

  it("links a vault's Key Vault connection to its page", async () => {
    asAdmin();
    const connection = {
      kind: "key_vault" as const,
      id: writer.id,
      entraTenantId: writer.tenantId,
      displayName: "Vault writer",
      clientId: writer.clientId,
    };
    server.use(handlers.registeredVaults([vault({ connection })]));
    const { unmount } = renderApp("/o/contoso/key-vaults");
    const href = `/o/contoso/key-vaults/connections/${writer.id}`;
    expect(await screen.findByRole("link", { name: "Vault writer" })).toHaveAttribute("href", href);
    const table = screen.getByRole("table", { name: "Registered vaults" });
    expect(within(table).getByText("Key Vault connection")).toBeInTheDocument();
    expect(within(table).queryByText("Entra connection")).not.toBeInTheDocument();
    unmount();
    server.use(...vaultPage(detail({ vault: vault({ connection }) })));
    renderApp(`/o/contoso/key-vaults/${id(1)}`);
    expect(await screen.findByRole("link", { name: "Vault writer" })).toHaveAttribute("href", href);
    expect(screen.getByText("Key Vault connection")).toBeInTheDocument();
    expect(screen.getByText(writer.clientId)).toBeInTheDocument();
    // Edited, it starts from it, even while the list loads without it, and
    // another connection of the same Entra tenant is another connection.
    const { sent, record } = bodies();
    server.use(
      handlers.keyVaultConnections(connectionsOf([workforce])),
      handlers.updateRegisteredVault(vault(), record),
    );
    await userEvent.click(screen.getByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    await within(form).findByRole("option", { name: "Contoso workforce" });
    expect(within(form).getByLabelText("Connection")).toHaveDisplayValue("Vault writer");
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso workforce");
    await userEvent.click(within(form).getByRole("button", { name: "Test and save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ version: 3, connection: { kind: "entra", id: workforce.tenantId } }]);
    });
  });

  it("says what to do with no connection to reach a vault with", async () => {
    asAdmin();
    server.use(handlers.registeredVaults([]), handlers.keyVaultConnections(connectionsOf([])));
    renderApp("/o/contoso/key-vaults");
    await userEvent.click(await screen.findByRole("button", { name: "Register a vault" }));
    expect(await screen.findByText("There’s no connection to choose")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Test and register" })).toBeDisabled();
  });
});

describe("A Registered vault", () => {
  const path = `/o/contoso/key-vaults/${id(1)}`;

  it("shows what it is, who it's shared with and its bindings", async () => {
    asAdmin();
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ sharing: { allTeams: false, teams: [ref(payments)] } }),
        }),
      ),
    );
    renderApp(path);

    expect(
      await screen.findByRole("heading", { level: 1, name: "Payments production" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Healthy")).toBeInTheDocument();
    const main = within(screen.getByRole("main"));
    expect(main.getByText("https://kv-contoso-pay.vault.azure.net/")).toBeInTheDocument();
    expect(main.getByText(workforce.connection.clientId)).toBeInTheDocument();
    expect(main.getByText(/No longer shared with Platform \(3 Rotation bindings\)/)).toBeVisible();
    expect(main.getByText(/A rotation last wrote here/)).toBeVisible();
    expect(main.queryByText(/without using it as a Registered vault/)).not.toBeInTheDocument();
    // The bindings are a list of their own, loaded beside the vault.
    await main.findByRole("link", { name: "checkout-api" });
    const table = within(
      main.getByRole("table", { name: "Rotation bindings on Payments production" }),
    );
    expect(table.getByRole("link", { name: "checkout-api" })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${id(201)}`,
    );
    expect(table.getByText("Failing")).toBeInTheDocument();
    // The count above, with the Teams' on it, each a link; the foot,
    // what's shown.
    expect(countLine()).toHaveTextContent(/^41 Rotation bindings · Payments 38 · Platform 3$/);
    // A Team's count never wraps away from its name.
    expect(countLine().textContent).toContain("Platform\u00a03");
    expect(within(countLine()).getByRole("link", { name: "Platform" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${platform.id}`,
    );
    expect(main.getByText(/^Showing/)).toHaveTextContent("Showing 2 of 41");
    expect(table.queryByText("Unregistered vault")).not.toBeInTheDocument();
  });

  it("counts its failing bindings, and its Teams once there are more than three, which the count opens", async () => {
    asAdmin();
    const teams = [payments, platform, identity, storefront];
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ failingBindingCount: 8 }),
          teamBindings: teams.map((t, i) => ({
            teamId: t.id,
            teamName: t.name,
            bindings: [20, 12, 6, 3][i] ?? 0,
          })),
        }),
      ),
    );
    renderApp(path);
    await screen.findByRole("link", { name: "checkout-api" });
    expect(countLine()).toHaveTextContent(/^41 Rotation bindings · 8 failing · 4 Teams$/);
    expect(within(countLine()).queryByRole("link")).toBeNull();

    await userEvent.click(
      screen.getByRole("button", { name: "4 Teams with Rotation bindings on this vault" }),
    );
    const dialog = within(
      screen.getByRole("dialog", { name: "Teams with Rotation bindings on this vault" }),
    );
    const rows = () => dialog.getAllByRole("row").slice(1);
    expect(rows().map((r) => r.textContent)).toEqual([
      "Payments20",
      "Platform12",
      "Identity6",
      "Storefront3",
    ]);
    expect(dialog.getByRole("link", { name: "Identity" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${identity.id}`,
    );
    await userEvent.type(dialog.getByRole("searchbox", { name: "Search Teams" }), "store");
    expect(rows().map((r) => r.textContent)).toEqual(["Storefront3"]);
  });

  it("says nothing of Teams when every binding reaches it unregistered", async () => {
    asAdmin();
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ bindingCount: 0, unregisteredBindingCount: 2 }),
          teamBindings: [],
          bindings: [
            binding(3, "old-job", { registered: false }),
            binding(4, "old-sync", { registered: false }),
          ],
          bindingsTotal: 2,
        }),
      ),
    );
    renderApp(path);
    await screen.findByRole("link", { name: "old-job" });
    expect(countLine()).toHaveTextContent(/^2 Rotation bindings · 2 unregistered$/);
  });

  it("puts each binding's Key Vault secret on one line where the table is wide, and each binding in a block where it's narrow", async () => {
    asAdmin();
    server.use(...vaultPage(detail()));
    const table = () =>
      within(screen.getByRole("table", { name: "Rotation bindings on Payments production" }));
    const secret = () =>
      table().getByRole("link", { name: "ledger-sync-client-secret" }).closest("[data-name]");
    try {
      stubWidth(900);
      renderApp(path);
      await screen.findByRole("link", { name: "checkout-api" });
      expect(
        table()
          .getAllByRole("columnheader")
          .map((h) => h.textContent),
      ).toEqual(["App registration", "Key Vault secret", "Team", "State"]);
      expect(secret()).toHaveAttribute("data-lines", "1");
      cleanup();

      stubWidth(859);
      renderApp(path);
      await screen.findByRole("link", { name: "checkout-api" });
      expect(
        table()
          .getAllByRole("columnheader")
          .map((h) => h.textContent),
      ).toEqual(["Rotation binding"]);
      expect(secret()).toHaveAttribute("data-lines", "3");
      const row = secret()?.closest("tr") as HTMLTableRowElement;
      expect(row.cells).toHaveLength(1);
      // Its name, its state, then its app registration, Entra tenant and Team.
      expect(row).toHaveTextContent(
        new RegExp(
          `^ledger-sync-client-secretFailing.*ledger-sync${workforce.displayName} · Payments$`,
        ),
      );
      expect(within(row).getByRole("link", { name: "ledger-sync" })).toHaveAttribute(
        "href",
        `/o/contoso/app-registrations/${id(202)}`,
      );
      const team = within(row).getByRole("link", { name: "Payments" });
      expect(team).toHaveAttribute("href", `/o/contoso/teams/${payments.id}`);
      // The Entra tenant and Team are one 12px line, cut.
      expect(team.closest("[data-name]")).toHaveAttribute("data-lines", "1");
      expect(team.closest("[data-name]")).toHaveTextContent(`${workforce.displayName} · Payments`);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("links each binding to its page, and says how it's doing in a line", async () => {
    asAdmin();
    const rotation = {
      startedAt: "2026-11-24T14:01:59Z",
      createdAt: "2026-11-24T14:02:00Z",
      writesAt: "2026-11-24T14:12:00Z",
      writeNow: null,
    };
    const atOnce = { ...rotation, writesAt: null };
    server.use(
      ...vaultPage(
        detail({
          bindings: [
            binding(1, "healthy"),
            binding(2, "failing", {
              state: "failing",
              consecutiveFailures: 5,
              failingSince: "2026-11-22T02:00:00Z",
            }),
            binding(3, "broken", { state: "broken" }),
            binding(4, "paused", { state: "paused" }),
            binding(5, "waiting", { rotation }),
            binding(6, "creating", { rotation: { ...atOnce, createdAt: null } }),
            binding(7, "writing", { rotation: atOnce }),
            binding(8, "queued", { rotationQueued: true }),
            binding(9, "invalid", { invalidReason: "Its values don’t fit." }),
            // Its retry is what matters now.
            binding(10, "retrying", { state: "failing", consecutiveFailures: 1, rotation }),
            // Not failing yet.
            binding(11, "failed", { consecutiveFailures: 1 }),
            binding(12, "failed-again", { consecutiveFailures: 3, rotationQueued: true }),
            binding(13, "stuck", {
              consecutiveFailures: 2,
              invalidReason: "Its values don’t fit.",
              rotationQueued: true,
            }),
          ],
        }),
      ),
    );
    renderApp(path);
    // The bindings are a list of their own, loaded beside the vault.
    await screen.findByRole("link", { name: "healthy-client-secret" });
    const table = within(
      screen.getByRole("table", { name: "Rotation bindings on Payments production" }),
    );
    expect(table.getByRole("link", { name: "healthy-client-secret" })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${id(201)}/bindings/${id(101)}`,
    );
    const state = (name: string) => {
      const row = table.getByRole("link", { name: `${name}-client-secret` }).closest("tr");
      return (row as HTMLTableRowElement).cells[3];
    };
    expect(state("healthy")).toHaveTextContent(/^ActiveNext .*2099/);
    expect(state("failing")).toHaveTextContent(/^Failing5 in a row since \S/);
    expect(state("broken")).toHaveTextContent(/^BrokenCurrent client secret gone from Entra$/);
    expect(state("paused")).toHaveTextContent(/^PausedApp registration deleted in Entra$/);
    expect(state("waiting")).toHaveTextContent(
      `ActiveRotatingWrites to Key Vault at about ${formatTimeOfDay(rotation.writesAt)}`,
    );
    expect(state("creating")).toHaveTextContent(/Creating the new client secret$/);
    expect(state("writing")).toHaveTextContent(/Writing to Key Vault now$/);
    expect(state("queued")).toHaveTextContent(/^ActiveRotation queued$/);
    expect(state("invalid")).toHaveTextContent(/Can’t rotate until its values are fixed$/);
    expect(state("retrying")).toHaveTextContent(/^FailingRotatingWrites to Key Vault at about/);
    expect(state("failed")).toHaveTextContent(/^ActiveLast rotation failed$/);
    expect(state("failed-again")).toHaveTextContent(
      /^ActiveRotation queuedLast rotation failed, 3 in a row$/,
    );
    expect(state("stuck")).toHaveTextContent(
      /^ActiveRotation queuedCan’t rotate until its values are fixedLast rotation failed, 2 in a row$/,
    );
  });

  it("pages its Rotation bindings, 25 at a time, as a list of their own", async () => {
    asAdmin();
    const asked: URLSearchParams[] = [];
    const all = Array.from({ length: 30 }, (_, i) =>
      binding(i + 1, `app-${String(i + 1).padStart(2, "0")}`),
    );
    const { vault: v, teamBindings, teamDefaults } = detail();
    server.use(
      handlers.registeredVault({ vault: v, teamBindings, teamDefaults }),
      http.get("*/api/v1/orgs/contoso/key-vaults/:vaultId/bindings", ({ request }) => {
        const search = new URL(request.url).searchParams;
        asked.push(search);
        const from = search.get("cursor") === "at25" ? 25 : 0;
        const limit = Number(search.get("limit"));
        return HttpResponse.json({
          bindings: all.slice(from, from + limit),
          total: all.length,
          nextCursor: from + limit < all.length ? "at25" : null,
        });
      }),
    );
    renderApp(path);
    expect(await screen.findByRole("link", { name: "app-01" })).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Rotation bindings on Payments production" });
    expect(within(table).getAllByRole("row").slice(1)).toHaveLength(25);
    expect(screen.getByText(/^Showing/)).toHaveTextContent("Showing 25 of 30");
    expect(asked[0]?.toString()).toBe("limit=25");
    await userEvent.click(screen.getByRole("button", { name: "Show 5 more" }));
    await waitFor(() => {
      expect(within(table).getAllByRole("row").slice(1)).toHaveLength(30);
    });
    expect(screen.getByRole("link", { name: "app-26" })).toHaveFocus();
  });

  it("points at the bindings that still reach it as an unregistered vault", async () => {
    asAdmin();
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ unregisteredBindingCount: 2 }),
          bindings: [
            binding(3, "old-job", {
              registered: false,
              teamId: identity.id,
              teamName: identity.name,
            }),
            binding(4, "old-sync", {
              registered: false,
              teamId: identity.id,
              teamName: identity.name,
            }),
            binding(1, "checkout-api"),
          ],
          bindingsTotal: 43,
        }),
      ),
    );
    renderApp(path);
    const scrolled = vi.fn();
    Element.prototype.scrollIntoView = scrolled;
    expect(
      await screen.findByText(
        "2 Rotation bindings write to this vault without using it as a Registered vault",
      ),
    ).toBeInTheDocument();
    expect(await screen.findByText(/They belong to/)).toHaveTextContent(
      "They belong to Identity (which it isn’t shared with). They keep the connection they have.",
    );
    expect(screen.getAllByText("Unregistered vault")).toHaveLength(2);
    expect(screen.queryByText(/including/)).not.toBeInTheDocument();
    // The count's parts add up to it: 38 and 3 on the vault, and 2 that
    // reach it unregistered.
    expect(countLine()).toHaveTextContent(
      /^43 Rotation bindings · Payments 38 · Platform 3 · 2 unregistered$/,
    );
    await userEvent.click(screen.getByRole("button", { name: "Review these bindings" }));
    expect(scrolled).toHaveBeenCalled();
    expect(screen.getByRole("heading", { name: /Rotation bindings/ })).toHaveFocus();
  });

  it("doesn't claim to name every Team when it lists only some bindings", async () => {
    asAdmin();
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ unregisteredBindingCount: 250 }),
          bindings: [
            binding(3, "old-job", {
              registered: false,
              teamId: identity.id,
              teamName: identity.name,
            }),
          ],
          bindingsTotal: 291,
        }),
      ),
    );
    renderApp(path);
    expect(await screen.findByText(/They belong to/)).toHaveTextContent(
      "They belong to Teams including Identity (which it isn’t shared with). They keep",
    );
  });

  it("tests the vault and says what it found", async () => {
    asAdmin();
    const message = "Grant Contoso workforce's Entra connection Key Vault Secrets Officer.";
    server.use(
      ...vaultPage(detail()),
      handlers.testRegisteredVault({
        ok: false,
        problem: "forbidden",
        message,
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    renderApp(path);
    const test = await screen.findByRole("button", { name: "Test vault" });
    // A live region announces what's put in it, not what's added with it.
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    expect(region).toBeDefined();
    await userEvent.click(test);
    await waitFor(() => {
      expect(region).toHaveTextContent(`The test failed. ${message}`);
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    server.use(
      handlers.testRegisteredVault({
        ok: true,
        problem: null,
        message: "Lookout reached the vault and may read it.",
        testedAt: "2026-11-23T10:01:00Z",
      }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Test vault" }));
    await waitFor(() => {
      expect(region).toHaveTextContent(/^The test passed\./);
    });

    // Why it couldn't run is said there too.
    server.use(
      http.post("*/api/v1/orgs/:orgSlug/key-vaults/:vaultId/test", () =>
        HttpResponse.json(
          { code: "rate_limited", message: "Lookout tests a vault at most once a minute." },
          { status: 429 },
        ),
      ),
    );
    await userEvent.click(screen.getByRole("button", { name: "Test vault" }));
    await waitFor(() => {
      expect(region).toHaveTextContent("Lookout tests a vault at most once a minute.");
    });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it.each<[string, Partial<RegisteredVault>, string, string[]]>([
    [
      "healthy",
      {},
      "Healthy",
      [
        "Only a rotation proves it may write. Lookout checks this vault every 6 hours. A rotation last wrote here",
      ],
    ],
    [
      "failing",
      {
        health: "failing",
        failingSince: "2026-11-22T21:40:00Z",
        lastTest: {
          ok: false,
          problem: "firewall",
          message: "The vault firewall blocks Lookout.",
          testedAt: "2026-11-23T10:00:00Z",
        },
      },
      "Failing",
      [
        "Failing since",
        "Lookout’s last check failed at",
        "The vault firewall blocks Lookout.",
        "Lookout checks again every hour while it’s failing. Rotations into this vault fail until it passes.",
        "Lookout checks this vault every 6 hours, and every hour while it’s failing.",
      ],
    ],
    [
      "retrying",
      {
        health: "retrying",
        lastTest: {
          ok: false,
          problem: "unreachable",
          message: "Lookout can't reach this vault.",
          testedAt: "2026-11-23T10:00:00Z",
        },
      },
      "Check failed, retrying",
      [
        "A check failed at",
        "Lookout can't reach this vault.",
        "This may pass by itself: Lookout checks again in about 10 minutes before it counts the vault as failing.",
      ],
    ],
    [
      "unknown",
      {
        health: "unknown",
        lastTest: {
          ok: true,
          problem: null,
          message: "Lookout reached the vault.",
          testedAt: new Date(Date.now() - 3 * 24 * 60 * 60 * 1000).toISOString(),
        },
        lastWrittenAt: null,
      },
      "Unknown",
      [
        "It passed, but that was 3 days ago: Lookout checks every 6 hours, so its worker may not be running. No rotation has written here yet.",
      ],
    ],
    [
      "never tested",
      { health: "not_tested", lastTest: null },
      "Not checked yet",
      ["Not tested yet", "Lookout checks within 10 minutes, or press Test vault."],
    ],
  ])("says how a vault is doing: %s", async (_, over, label, says) => {
    asAdmin();
    server.use(...vaultPage(detail({ vault: vault(over) })));
    renderApp(path);
    // Beside the name, rather than a Rotation binding's state.
    const name = await screen.findByRole("heading", { level: 1, name: "Payments production" });
    expect(name.parentElement).toHaveTextContent(label);
    const main = screen.getByRole("main");
    for (const text of says) expect(main).toHaveTextContent(text);
    // It was so when the page loaded, so nothing is read out.
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("edits only what changed, and warns before changing the connection", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(
      ...vaultPage(detail()),
      handlers.updateRegisteredVaultFails(
        502,
        "key_vault_wrong_tenant",
        "This vault is not in the Entra tenant Contoso B2C.",
      ),
    );
    renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    expect(within(form).queryByLabelText("Vault URI")).not.toBeInTheDocument();
    expect(within(form).getByRole("button", { name: "Save" })).toBeInTheDocument();
    await within(form).findByRole("option", { name: "Contoso B2C" });
    expect(
      within(form).queryByText("This changes how Lookout reaches the vault"),
    ).not.toBeInTheDocument();
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso B2C");
    expect(within(form).getByRole("status")).toHaveTextContent(
      "It affects 41 Rotation bindings of 2 Teams: Payments 38, Platform 3.",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Test and save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "This vault is not in the Entra tenant Contoso B2C.",
    );

    server.use(handlers.updateRegisteredVault(vault({ name: "Payments" }), record));
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso workforce");
    await userEvent.clear(within(form).getByLabelText("Name"));
    await userEvent.type(within(form).getByLabelText("Name"), "Payments");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ version: 3, name: "Payments" }]);
    });
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    });

    await userEvent.click(screen.getByRole("button", { name: "Edit" }));
    const again = screen.getByRole("form", { name: "Edit Payments production" });
    await userEvent.click(within(again).getByRole("button", { name: "Remove Platform" }));
    await userEvent.click(within(again).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent[1]).toEqual({
        version: 3,
        sharing: { allTeams: false, teamIds: [payments.id] },
      });
    });
  });

  // The vault as another admin left it, since the page loaded.
  const changed = () =>
    vault({
      version: 4,
      name: "Payments live",
      connection: {
        kind: "entra",
        id: b2c.tenantId,
        entraTenantId: b2c.tenantId,
        displayName: b2c.displayName,
        clientId: b2c.connection.clientId,
      },
      sharing: { allTeams: true, teams: [] },
    });
  const conflict =
    "Another Organization admin changed this vault since you opened it. Reload it, check it, and make your change again.";

  it("sends what was edited, and the version it was edited from, after a refetch", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(...vaultPage(detail()), handlers.updateRegisteredVault(vault(), record));
    const { queryClient } = renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    await within(form).findByRole("option", { name: "Contoso B2C" });

    server.use(...vaultPage(detail({ vault: changed() })));
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(
      await screen.findByRole("heading", { level: 1, name: "Payments live", hidden: true }),
    ).toBeInTheDocument();
    expect(
      within(form).queryByText("This changes how Lookout reaches the vault"),
    ).not.toBeInTheDocument();
    await userEvent.type(within(form).getByLabelText("Name"), " EU");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ version: 3, name: "Payments production EU" }]);
    });
  });

  it("refuses sharing edited from an old version, and reopens on the new one", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(
      ...vaultPage(detail()),
      handlers.updateRegisteredVaultFails(409, "key_vault_changed", conflict, record),
    );
    renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    await userEvent.click(within(form).getByRole("button", { name: "Remove Platform" }));
    // Another admin shares it with All Teams first.
    server.use(...vaultPage(detail({ vault: changed() })));
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(conflict);
    // The dialog stays open as it was, while the page behind it catches up.
    expect(
      await screen.findByRole("heading", { level: 1, name: "Payments live", hidden: true }),
    ).toBeInTheDocument();
    expect(within(form).getByRole("radio", { name: "Selected Teams" })).toBeChecked();
    expect(within(form).queryByRole("button", { name: "Remove Platform" })).not.toBeInTheDocument();
    // Saving again is refused again: it's still from the old version.
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(2);
    });
    expect(sent[1]).toEqual({
      version: 3,
      sharing: { allTeams: false, teamIds: [payments.id] },
    });

    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const again = screen.getByRole("form", { name: "Edit Payments live" });
    expect(within(again).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(again).getByRole("radio", { name: "All Teams" })).toBeChecked();
    server.use(handlers.updateRegisteredVault(changed(), record));
    await userEvent.type(within(again).getByLabelText("Name"), " EU");
    await userEvent.click(within(again).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent[2]).toEqual({ version: 4, name: "Payments live EU" });
    });
  });

  it("edits from the saved vault the next time it opens", async () => {
    asAdmin();
    const { sent, record } = bodies();
    const saved = vault({ version: 4, name: "Payments" });
    server.use(...vaultPage(detail()), handlers.updateRegisteredVault(saved, record));
    renderApp(path);
    for (const [name, version] of [
      ["Payments production", 3],
      ["Payments", 4],
    ] as const) {
      await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
      const form = screen.getByRole("form", { name: `Edit ${name}` });
      server.use(...vaultPage(detail({ vault: saved })));
      await userEvent.type(within(form).getByLabelText("Name"), "!");
      await userEvent.click(within(form).getByRole("button", { name: "Save" }));
      await waitFor(() => {
        expect(sent.at(-1)).toEqual({ version, name: `${name}!` });
      });
      await waitFor(() => {
        expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
      });
    }
  });

  it("sends the version with a new connection", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(...vaultPage(detail()), handlers.updateRegisteredVault(vault(), record));
    renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    await within(form).findByRole("option", { name: "Contoso B2C" });
    await userEvent.selectOptions(within(form).getByLabelText("Connection"), "Contoso B2C");
    await userEvent.click(within(form).getByRole("button", { name: "Test and save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ version: 3, connection: { kind: "entra", id: b2c.tenantId } }]);
    });
  });

  it("keeps what's typed in the Team search when Enter picks nothing", async () => {
    asAdmin();
    const { sent, record } = bodies();
    server.use(...vaultPage(detail()), handlers.updateRegisteredVault(vault(), record));
    renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const form = screen.getByRole("form", { name: "Edit Payments production" });
    const search = within(form).getByRole("combobox", { name: "Add a Team" });
    await userEvent.type(search, "Nobody{Enter}");
    expect(search).toHaveValue("Nobody");
    await userEvent.clear(search);
    await userEvent.type(search, "Ident");
    await screen.findByRole("option", { name: "Identity" });
    await waitFor(() => {
      expect(screen.getByRole("listbox", { name: "Add a Team" })).not.toHaveAttribute("aria-busy");
    });
    expect(screen.getByRole("form")).toBeInTheDocument();
    expect(sent).toEqual([]);
    // The first is highlighted once the results arrive, and Enter picks it.
    await userEvent.keyboard("{Enter}");
    expect(within(form).getByRole("button", { name: "Remove Identity" })).toBeInTheDocument();
    expect(sent).toEqual([]);
    // Elsewhere in the form, Enter still saves.
    await userEvent.type(within(form).getByLabelText("Name"), "{Enter}");
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
  });

  it("can't be removed while bindings are on it", async () => {
    asAdmin();
    server.use(...vaultPage(detail()));
    renderApp(path);
    Element.prototype.scrollIntoView = vi.fn();
    await userEvent.click(await screen.findByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Payments production is in use" });
    expect(dialog).toHaveTextContent(
      "41 Rotation bindings write to it: Payments 38, Platform 3. Delete them, or move them to another vault",
    );
    expect(within(dialog).queryByRole("button", { name: "Remove vault" })).not.toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole("button", { name: "Show its bindings" }));
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: /Rotation bindings/ })).toHaveFocus();
    });
  });

  it("is removed only once its name is typed", async () => {
    asAdmin();
    const removed: (string | null)[] = [];
    server.use(
      ...vaultPage(
        detail({
          vault: vault({ bindingCount: 0, lastWrittenAt: null }),
          teamBindings: [],
          bindings: [],
          bindingsTotal: 0,
        }),
      ),
      handlers.registeredVaults([]),
      handlers.removeRegisteredVault((request) => {
        removed.push(new URL(request.url).searchParams.get("confirm"));
      }),
    );
    renderApp(path);
    expect(await screen.findByText("No Rotation bindings yet")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Remove" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Payments production?" });
    const confirm = within(dialog).getByRole("button", { name: "Remove vault" });
    await userEvent.type(within(dialog).getByLabelText(/to confirm/), "Payments");
    expect(confirm).toBeDisabled();
    await userEvent.type(within(dialog).getByLabelText(/to confirm/), " production ");
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(removed).toEqual(["Payments production"]);
    });
    expect(await screen.findByRole("heading", { name: "Key Vaults" })).toBeInTheDocument();
    expect(await screen.findByText("Removed Payments production.")).toBeInTheDocument();
  });

  it("keeps the page, and an open dialog, when a reload fails, and gives way once it's gone", async () => {
    asAdmin();
    server.use(...vaultPage(detail()));
    const { queryClient } = renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit" }));
    const dialog = screen.getByRole("dialog");
    const reload = () =>
      act(() =>
        queryClient.refetchQueries({ queryKey: registeredVaultQuery("contoso", id(1)).queryKey }),
      );

    server.use(handlers.registeredVaultError(500, "internal", "It couldn’t be reloaded."));
    await reload();
    expect(await screen.findByText("It couldn’t be reloaded.")).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { level: 1, name: /Payments production/, hidden: true }),
    ).toBeInTheDocument();
    expect(dialog).toBeInTheDocument();

    server.use(handlers.registeredVaultNotFound());
    await reload();
    expect(
      await screen.findByRole("heading", { name: "Registered vault not found" }),
    ).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("says when it isn't there, and to whom it isn't shown", async () => {
    asAdmin();
    server.use(handlers.registeredVaultNotFound());
    const { unmount } = renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Registered vault not found" }),
    ).toBeInTheDocument();
    unmount();
    server.use(handlers.getOrganization(fabrikam));
    renderApp(`/o/fabrikam/key-vaults/${id(1)}`);
    expect(await screen.findByText(/Only Organization admins can see/)).toBeInTheDocument();
  });
});
