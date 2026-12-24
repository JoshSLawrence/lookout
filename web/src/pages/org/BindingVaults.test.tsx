import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, onTestFinished, vi } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  MyOrganization,
  RotationBinding,
  TeamKeyVault,
  TeamKeyVaultList,
} from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, organizationSources, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Which vault a Rotation binding writes to: choosing one in its dialogs, and
// what its card says.

const production: TeamKeyVault = {
  id: "aaaa0000-0000-4000-8000-000000000001",
  name: "Payments production",
  vaultUri: "https://kv-contoso-pay-prod.vault.azure.net/",
  allTeams: false,
};
const platform: TeamKeyVault = {
  id: "aaaa0000-0000-4000-8000-000000000002",
  name: "Shared platform",
  vaultUri: "https://kv-contoso-platform.vault.azure.net/",
  allTeams: true,
};

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Storefront",
  createdInEntraAt: null,
  ownerObjectIds: [],
  isEntraConnection: false,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: "7e7e7e7e-0000-4000-8000-000000000001",
  teamName: "Payments",
  claimedAt: "2026-11-10T00:00:00Z",
  managed: true,
  management: "managed",
  unmanagedClientSecrets: 0,
  exemptClientSecrets: 0,
  exemption: null,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 1,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: "2027-01-01T00:00:00Z",
  clientSecrets: [
    {
      id: "5c5c5c5c-0000-4000-8000-000000000001",
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      displayName: "web-2026",
      hint: "abc",
      startAt: null,
      endAt: "2027-01-01T00:00:00Z",
      cleanupAt: null,
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    },
  ],
  certificates: [],
};

const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const unregistered: RotationBinding = {
  id: "b1b1b1b1-0000-4000-8000-000000000001",
  appRegistrationId: app.id,
  registeredVault: null,
  vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
  keyVaultSecretName: "storefront",
  overrides: {},
  effective: null,
  invalidReason: null,
  sources: organizationSources(),
  extraRecipients: [],
  blockedExtraRecipients: [],
  state: "active",
  failingSince: null,
  brokenAt: null,
  pausedAt: null,
  consecutiveFailures: 0,
  lastError: null,
  lastAttemptAt: null,
  lastRotatedAt: null,
  rotationQueued: false,
  rotation: null,
  currentClientSecret: null,
  awaitingFirstClientSecret: false,
  interruptedClientSecrets: 0,
  pendingClientSecrets: 0,
  keyVaultSecretWritten: true,
  supersededClientSecrets: [],
  note: emptyNote,
  warning: null,
  createdAt: "2026-11-16T09:59:00Z",
  updatedAt: "2026-11-16T10:00:00Z",
};

const registered: RotationBinding = {
  ...unregistered,
  registeredVault: { id: production.id, name: production.name },
  vaultUri: production.vaultUri,
};

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: app,
    note: emptyNote,
    clientSecretNotes: [],
    canEditNotes: false,
    claimRequests: [],
    bindings: [],
    canManageBindings: true,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: false,
    pendingTransfer: null,
    ...over,
  };
}

const member: MyOrganization = { ...contoso, role: "member" };

/** The app registration's page, and what saving a binding sends. */
function open(
  d: AppRegistrationDetail,
  vaults: TeamKeyVault[],
  org: MyOrganization = member,
  unregisteredAllowed = true,
  teamDefault: Partial<Pick<TeamKeyVaultList, "defaultVault" | "vaultLocked">> = {},
) {
  const sent: unknown[] = [];
  const record = (r: Request) => {
    void r
      .clone()
      .json()
      .then((b: unknown) => sent.push(b));
  };
  server.use(
    handlers.getMe({ ...testMeWithOrgs, organizations: [org] }),
    handlers.getOrganization(org),
    handlers.entraTenants({ entraTenants: [] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults(vaults, unregisteredAllowed, teamDefault),
    handlers.appRegistration(d),
    handlers.createRotationBinding(registered, record),
    handlers.saveRotationBinding(registered, record),
  );
  const { queryClient } = renderApp(`/o/contoso/app-registrations/${app.id}`);
  return { sent, queryClient };
}

async function openCreate() {
  await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
  return screen.findByRole("form", { name: "Create a Rotation binding" });
}

async function openEdit() {
  // Named by its vault, then the Key Vault secret's name, which is storefront.
  await userEvent.click(
    await screen.findByRole("button", { name: /^More actions for .+ \/ storefront$/ }),
  );
  await userEvent.click(screen.getByRole("menuitem", { name: "Edit…" }));
  return screen.findByRole("form", { name: /^Edit .+ \/ storefront$/ });
}

/** The binding's row on the app registration's page. */
async function bindingRow() {
  // Its link is named by the Key Vault secret's name, then its vault.
  const row = (
    await screen.findByRole("link", {
      name: (accessible) => accessible.startsWith("storefront, "),
    })
  ).closest("tr");
  if (!row) throw new Error("no row for storefront");
  return row;
}

const group = (form: HTMLElement) => within(form).getByRole("radiogroup", { name: "Key Vault" });
const option = (form: HTMLElement, name: RegExp) =>
  within(group(form)).getByRole("radio", { name });
const another = /Another vault…/;
const uriField = (form: HTMLElement) => within(form).getByLabelText("Vault URI");

describe("choosing a new Rotation binding's vault", () => {
  it("lists the vaults shared with the Team, and sends only the one chosen", async () => {
    const { sent } = open(detail(), [production, platform]);
    // The API answers with it as saved, on the vault chosen.
    server.use(
      handlers.createRotationBinding(
        {
          ...registered,
          registeredVault: { id: platform.id, name: platform.name },
          vaultUri: platform.vaultUri,
          keyVaultSecretName: "storefront-client-secret",
        },
        (r) => {
          void r
            .clone()
            .json()
            .then((body: unknown) => sent.push(body));
        },
      ),
    );
    const form = await openCreate();
    const options = within(group(form)).getAllByRole("radio");
    expect(options).toHaveLength(3);
    expect(options[0]).toHaveAccessibleName("Payments production");
    expect(options[0]).toHaveAccessibleDescription("kv-contoso-pay-prod.vault.azure.net");
    expect(options[1]).toHaveAccessibleName("Shared platform All Teams");
    expect(options[2]).toHaveAccessibleName("Another vault…");
    expect(form).toHaveTextContent("The vaults shared with Payments.");
    expect(within(form).queryByLabelText(/connection/i)).toBeNull();
    expect(within(form).queryByLabelText("Vault URI")).toBeNull();

    // Nothing is chosen for them.
    for (const o of options) expect(o).not.toBeChecked();
    expect(group(form)).toHaveAccessibleDescription(/Choose a Key Vault\./);
    expect(group(form)).toBeInvalid();
    const create = within(form).getByRole("button", { name: "Create and rotate" });
    expect(create).toBeDisabled();

    await userEvent.click(option(form, /Shared platform/));
    expect(group(form)).not.toHaveAccessibleDescription(/Choose a Key Vault/);
    await userEvent.click(create);
    expect(
      await screen.findByText(/^Created Shared platform \/ storefront-client-secret\./),
    ).toBeInTheDocument();
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ registeredVaultId: platform.id });
    expect(sent[0]).not.toHaveProperty("vaultUri");
  });

  it("reveals the URI of another vault, and moves focus to it", async () => {
    const { sent } = open(detail(), [production]);
    const form = await openCreate();
    await userEvent.click(option(form, another));
    expect(uriField(form)).toHaveFocus();
    expect(uriField(form)).toHaveAccessibleDescription(/Enter the vault’s URI/);
    await userEvent.type(uriField(form), " https://kv-contoso-x.vault.azure.net/");
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ vaultUri: "https://kv-contoso-x.vault.azure.net/" });
    expect(sent[0]).not.toHaveProperty("registeredVaultId");
  });

  // The API puts a URI that's a Registered vault's shared with the Team onto
  // that vault, so what's said of it is the answer's, not the form's choice
  // (#398, slice 9).
  it("names a new binding by the vault the API put it on, not the URI typed", async () => {
    const { sent } = open(detail(), [production]);
    server.use(
      handlers.createRotationBinding(
        { ...registered, keyVaultSecretName: "storefront-client-secret" },
        (r) => {
          void r
            .clone()
            .json()
            .then((body: unknown) => sent.push(body));
        },
      ),
    );
    const form = await openCreate();
    await userEvent.click(option(form, another));
    await userEvent.type(uriField(form), production.vaultUri);
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ vaultUri: production.vaultUri });
    expect(
      await screen.findByText(/^Created Payments production \/ storefront-client-secret\./),
    ).toBeInTheDocument();
    expect(screen.queryByText(/^Created kv-contoso-pay-prod/)).toBeNull();
  });

  it("never sends a URI left behind by choosing a vault after all", async () => {
    const { sent } = open(detail(), [production]);
    const form = await openCreate();
    await userEvent.click(option(form, another));
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    await userEvent.click(option(form, /Payments production/));
    expect(within(form).queryByLabelText("Vault URI")).toBeNull();
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });
    expect(sent[0]).not.toHaveProperty("vaultUri");
  });

  it("leaves focus on the radios when they're chosen with the keyboard, and Enter there saves nothing", async () => {
    const { sent } = open(detail(), [production], member, true, {
      defaultVault: {
        registeredVault: { id: production.id, name: production.name },
        vaultUri: production.vaultUri,
      },
    });
    const form = await openCreate();
    const radio = option(form, /Payments production/);
    expect(radio).toBeChecked();
    radio.focus();
    await userEvent.keyboard("{ArrowDown}");
    expect(option(form, another)).toBeChecked();
    expect(option(form, another)).toHaveFocus();
    await userEvent.tab();
    expect(uriField(form)).toHaveFocus();
    await userEvent.tab({ shift: true });
    await userEvent.keyboard("{ArrowUp}");
    expect(radio).toBeChecked();
    expect(within(form).getByRole("button", { name: "Create and rotate" })).toBeEnabled();
    await userEvent.keyboard("{Enter}");
    expect(sent).toEqual([]);
    expect(form).toBeInTheDocument();
  });

  it("starts with the shared vault at the Team default's URI, however it's written", async () => {
    open(detail(), [production, platform], member, true, {
      defaultVault: {
        registeredVault: null,
        vaultUri: "https://KV-contoso-platform.vault.azure.net",
      },
    });
    const form = await openCreate();
    expect(option(form, /Shared platform/)).toBeChecked();
    await userEvent.click(option(form, another));
    expect(uriField(form)).toHaveValue("");
  });

  it("starts with another vault at a default URI that isn't a shared vault's", async () => {
    open(detail(), [production], member, true, {
      defaultVault: {
        registeredVault: null,
        vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
      },
    });
    const form = await openCreate();
    expect(option(form, another)).toBeChecked();
    expect(option(form, another)).toHaveAccessibleName("Another vault… Team default");
    expect(uriField(form)).toHaveValue("https://kv-contoso-legacy.vault.azure.net/");
    // Another URI isn't the Team's.
    await userEvent.clear(uriField(form));
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    expect(option(form, another)).toHaveAccessibleName("Another vault…");
  });

  it("is only a vault URI with nothing shared", async () => {
    open(detail(), []);
    const form = await openCreate();
    expect(within(form).queryByRole("radiogroup", { name: "Key Vault" })).toBeNull();
    expect(uriField(form)).toHaveValue("");
  });

  it("shows why the list didn't load, and no form, until it does", async () => {
    open(detail(), [production]);
    const button = await screen.findByRole("button", { name: "Create a Rotation binding" });
    server.use(handlers.teamKeyVaultsFails("Lookout hit an error. Try again."));
    await userEvent.click(button);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("Couldn’t load the Key Vaults shared with Payments");
    expect(alert).toHaveTextContent("Lookout hit an error. Try again.");
    expect(screen.queryByRole("form")).toBeNull();
    server.use(handlers.teamKeyVaults([production]));
    await userEvent.click(within(alert).getByRole("button", { name: "Try again" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    expect(option(form, /Payments production/)).toBeInTheDocument();
    // The button that had focus has gone. The first field is the choice of
    // client secret.
    expect(within(form).getByRole("radio", { name: "An existing client secret" })).toHaveFocus();
  });

  it("loads the list as it opens, however fresh the page's copy is", async () => {
    const { queryClient } = open(detail(), [production]);
    queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
    const button = await screen.findByRole("button", { name: "Create a Rotation binding" });
    await waitFor(() => {
      const list = ["orgs", "contoso", "key-vaults", "shared-with", app.teamId];
      expect(queryClient.getQueryState(list)?.status).toBe("success");
    });
    server.use(handlers.teamKeyVaults([platform]));
    await userEvent.click(button);
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    expect(option(form, /Shared platform/)).toBeInTheDocument();
    expect(within(form).queryByRole("radio", { name: /Payments production/ })).toBeNull();
  });

  it("scrolls the vault it starts with into view", async () => {
    // jsdom has no layout: each row is 60px tall, in a list that shows 288.
    // The dialog is mid-animation, so all of it is drawn smaller than that.
    const listOf = (el: Element) => el.closest("[role=radiogroup]");
    const rowOf = (el: Element) =>
      [...(listOf(el)?.children ?? [])].findIndex((c) => c.contains(el));
    const layout = [
      vi.spyOn(HTMLElement.prototype, "offsetTop", "get").mockImplementation(function (
        this: HTMLElement,
      ) {
        return listOf(this) && listOf(this) !== this ? rowOf(this) * 60 : 0;
      }),
      vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(60),
      vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(288),
      vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(function (
        this: Element,
      ) {
        const list = listOf(this);
        if (!list) return new DOMRect();
        if (this === list) return new DOMRect(0, 0, 380, 288 * 0.95);
        return new DOMRect(0, (rowOf(this) * 60 - list.scrollTop) * 0.95, 380, 60 * 0.95);
      }),
    ];
    const many = Array.from({ length: 12 }, (_, i) => ({
      ...production,
      id: `aaaa0000-0000-4000-8000-0000000001${String(i).padStart(2, "0")}`,
      name: `Vault ${String(i)}`,
      vaultUri: `https://kv-contoso-${String(i)}.vault.azure.net/`,
    }));
    open(detail(), many, member, true, {
      defaultVault: { registeredVault: null, vaultUri: "https://kv-contoso-9.vault.azure.net/" },
    });
    const form = await openCreate();
    expect(option(form, /Vault 9/)).toBeChecked();
    // Only as far as it takes: row 9 ends at 600.
    expect(within(form).getByRole("radiogroup", { name: "Key Vault" }).scrollTop).toBe(600 - 288);
    // offsetTop is from the nearest positioned ancestor, so that's the list.
    expect(within(form).getByRole("radiogroup", { name: "Key Vault" })).toHaveClass("relative");
    for (const spy of layout) spy.mockRestore();
  });

  it("leaves focus on the radios after a click chose one, too", async () => {
    open(detail(), [production]);
    const form = await openCreate();
    await userEvent.click(option(form, /Payments production/));
    await userEvent.keyboard("{ArrowDown}");
    expect(option(form, another)).toBeChecked();
    expect(option(form, another)).toHaveFocus();
  });

  it("leaves focus where it is when it's neither clicked nor typed, after a click", async () => {
    open(detail(), [production]);
    const form = await openCreate();
    await userEvent.click(option(form, another));
    expect(uriField(form)).toHaveFocus();
    // As a screen reader chooses, with no pointer or key of its own.
    const secret = within(form).getByLabelText("The client secret to start from");
    secret.focus();
    fireEvent.click(option(form, /Payments production/));
    fireEvent.click(option(form, another));
    expect(uriField(form)).toBeInTheDocument();
    expect(secret).toHaveFocus();
  });

  it("reloads the vaults shared with the Team once one isn't available", async () => {
    const { queryClient } = open(detail({ bindings: [unregistered] }), [production]);
    // The Team's vaults as the page has them, and each time it asks for them.
    const shared = () =>
      queryClient
        .getQueriesData<TeamKeyVaultList>({
          queryKey: ["orgs", "contoso", "key-vaults", "shared-with"],
        })
        .flatMap(([, data]) => (data ? data.vaults.map((v) => v.name) : []));
    const asked: string[] = [];
    const ask = ({ request }: { request: Request }) => {
      const path = new URL(request.url).pathname;
      if (request.method === "GET" && /\/teams\/[^/]+\/key-vaults$/.test(path)) asked.push(path);
    };
    server.events.on("request:start", ask);
    onTestFinished(() => {
      server.events.removeListener("request:start", ask);
    });
    await bindingRow();
    await waitFor(() => {
      expect(shared()).toEqual(["Payments production"]);
    });
    const form = await openCreate();
    await userEvent.click(option(form, /Payments production/));
    server.use(
      handlers.createRotationBindingFails(
        403,
        "vault_not_available",
        "Payments can't bind to this vault. Ask an Organization admin.",
      ),
      handlers.teamKeyVaults([]),
    );
    const before = asked.length;
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await within(form).findByRole("alert");
    // It asks again, and now has none shared.
    await waitFor(() => {
      expect(asked.length).toBeGreaterThan(before);
      expect(shared()).toEqual([]);
    });
    // The dialog's own list stays.
    expect(option(form, /Payments production/)).toBeChecked();
  });

  it("focuses its first field once the list has loaded", async () => {
    open(detail(), [production]);
    const form = await openCreate();
    await waitFor(() => {
      expect(within(form).getByRole("radio", { name: "An existing client secret" })).toHaveFocus();
    });
  });

  it("says a vault can't be bound to with the vault, until another is chosen", async () => {
    open(detail(), [production, platform]);
    const message = "Payments can't bind to this vault. Ask an Organization admin.";
    server.use(handlers.createRotationBindingFails(403, "vault_not_available", message));
    const form = await openCreate();
    await userEvent.click(option(form, /Payments production/));
    const create = within(form).getByRole("button", { name: "Create and rotate" });
    await userEvent.click(create);
    expect(await within(form).findByRole("alert")).toHaveTextContent(message);
    expect(within(form).getAllByRole("alert")).toHaveLength(1);
    expect(group(form)).toHaveAccessibleDescription(/can't bind to this vault/);
    // Focus goes back to it, as the button is far below.
    expect(option(form, /Payments production/)).toHaveFocus();
    // It's for an Organization admin to put right, and then works as it is.
    expect(create).toBeEnabled();
    expect(within(form).queryByRole("link", { name: "Key Vaults" })).toBeNull();
    await userEvent.click(option(form, /Shared platform/));
    expect(within(form).queryByRole("alert")).toBeNull();
    expect(group(form)).not.toHaveAccessibleDescription(/can't bind to this vault/);
  });

  it("says where an Organization admin can put it right", async () => {
    open(detail(), [production], contoso);
    server.use(
      handlers.createRotationBindingFails(
        403,
        "vault_not_available",
        "Payments can't bind to this vault. Ask an Organization admin.",
      ),
    );
    const form = await openCreate();
    await userEvent.click(option(form, /Payments production/));
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    expect(await within(form).findByRole("link", { name: "Key Vaults" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults",
    );
  });

  it.each([
    ["with vaults to choose from", [production]],
    ["with nothing shared", []],
  ])("says a vault is in another Entra tenant with its URI, %s", async (_, vaults) => {
    open(detail(), vaults);
    server.use(
      handlers.createRotationBindingFails(
        502,
        "key_vault_wrong_tenant",
        "This vault is not in the app registration's Entra tenant.",
      ),
    );
    const form = await openCreate();
    if (vaults.length > 0) await userEvent.click(option(form, another));
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("not in the app registration");
    expect(uriField(form)).toHaveAccessibleDescription(
      /not in the app registration's Entra tenant/,
    );
    expect(uriField(form)).toBeInvalid();
    expect(uriField(form)).toHaveFocus();
    await userEvent.type(uriField(form), "y");
    expect(within(form).queryByRole("alert")).toBeNull();
  });

  it("asks again to overwrite once the Vault URI changes", async () => {
    const sent: unknown[] = [];
    open(detail(), []);
    server.use(
      handlers.createRotationBindingOverExisting(registered, (b) => {
        sent.push(b);
      }),
    );
    const form = await openCreate();
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    const create = within(form).getByRole("button", { name: "Create and rotate" });
    await userEvent.click(create);
    const overwrite = "Overwrite the existing Key Vault secret";
    await userEvent.click(await within(form).findByLabelText(overwrite));
    // Another vault, whose Key Vault secret of that name nobody confirmed.
    await userEvent.clear(uriField(form));
    await userEvent.type(uriField(form), "https://kv-contoso-y.vault.azure.net/");
    expect(within(form).queryByLabelText(overwrite)).toBeNull();
    await userEvent.click(create);
    expect(await within(form).findByLabelText(overwrite)).not.toBeChecked();
    expect(sent).toHaveLength(2);
    expect(sent[1]).toMatchObject({ vaultUri: "https://kv-contoso-y.vault.azure.net/" });
    expect(sent[1]).not.toHaveProperty("overwriteExisting");
  });

  it("asks again to overwrite once another vault is chosen", async () => {
    open(detail(), [production, platform]);
    server.use(handlers.createRotationBindingOverExisting(registered, () => undefined));
    const form = await openCreate();
    await userEvent.click(option(form, /Payments production/));
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await userEvent.click(
      await within(form).findByLabelText("Overwrite the existing Key Vault secret"),
    );
    await userEvent.click(option(form, /Shared platform/));
    expect(within(form).queryByLabelText("Overwrite the existing Key Vault secret")).toBeNull();
  });
});

describe("editing a Rotation binding's vault", () => {
  it("keeps the Registered vault it's on", async () => {
    const { sent } = open(detail({ bindings: [registered] }), [production, platform]);
    const form = await openEdit();
    const radio = option(form, /Payments production/);
    expect(radio).toBeChecked();
    expect(form).not.toHaveTextContent("no longer shared");
    await waitFor(() => {
      expect(radio).toHaveFocus();
    });
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved Payments production / storefront.")).toBeInTheDocument();
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });
    expect(sent[0]).not.toHaveProperty("vaultUri");
  });

  it("keeps one no longer shared with the Team, or moves to another", async () => {
    const { sent } = open(detail({ bindings: [registered] }), [platform]);
    let form = await openEdit();
    const kept = option(form, /Payments production/);
    expect(kept).toBeChecked();
    expect(kept).toHaveAccessibleName("Payments production no longer shared with Payments");
    expect(kept).toHaveAccessibleDescription(/can stay here/);
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });

    form = await openEdit();
    await userEvent.click(option(form, /Shared platform/));
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(2);
    });
    expect(sent[1]).toMatchObject({ registeredVaultId: platform.id });
  });

  it("keeps one no longer shared with nothing else shared either", async () => {
    open(detail({ bindings: [registered] }), []);
    const form = await openEdit();
    expect(option(form, /no longer shared with Payments/)).toBeChecked();
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(2);
  });

  it("says why it can't move within a vault no longer shared", async () => {
    open(detail({ bindings: [registered] }), [platform]);
    const message = "Payments can't bind to this vault. Ask an Organization admin.";
    server.use(handlers.saveRotationBindingFails(403, "vault_not_available", message));
    const form = await openEdit();
    const name = within(form).getByLabelText("Key Vault secret name");
    await userEvent.clear(name);
    await userEvent.type(name, "renamed");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(message);
    expect(group(form)).toHaveAccessibleDescription(/can't bind to this vault/);
  });

  it("leaves an unregistered vault's URI as it is, or moves onto a Registered vault", async () => {
    const { sent } = open(detail({ bindings: [unregistered] }), [production]);
    let form = await openEdit();
    expect(option(form, another)).toBeChecked();
    expect(uriField(form)).toHaveValue(unregistered.vaultUri);
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ vaultUri: unregistered.vaultUri });

    form = await openEdit();
    await userEvent.click(option(form, /Payments production/));
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(2);
    });
    expect(sent[1]).toMatchObject({ registeredVaultId: production.id });
    expect(sent[1]).not.toHaveProperty("vaultUri");
  });

  // As a new binding's is (above): a URI that's a Registered vault's shared
  // with the Team goes onto that vault, so what's said is the answer's.
  it("names an edited binding by the vault the API put it on, not the URI typed", async () => {
    // The API answers with it on Payments production, at the URI sent.
    const { sent } = open(detail({ bindings: [unregistered] }), [production]);
    const form = await openEdit();
    expect(option(form, another)).toBeChecked();
    await userEvent.clear(uriField(form));
    await userEvent.type(uriField(form), production.vaultUri);
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ vaultUri: production.vaultUri });
    expect(sent[0]).not.toHaveProperty("registeredVaultId");
    // After the row's name as it was, which a move leaves before it.
    expect(
      await screen.findByText(/Saved Payments production \/ storefront\.$/),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Saved kv-contoso/)).toBeNull();
  });

  it("keeps what it opened with while the page and the list behind it reload", async () => {
    const d = detail({ bindings: [registered] });
    const sent: unknown[] = [];
    server.use(
      handlers.getMe({ ...testMeWithOrgs, organizations: [member] }),
      handlers.getOrganization(member),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.teams({ teams: [] }),
      ...handlers.requests(),
      handlers.orgDefaults(builtinDefaults()),
      handlers.teamRotationDefaults(),
      handlers.teamKeyVaults([platform]),
      handlers.appRegistration(d),
      handlers.saveRotationBinding(registered, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    const { queryClient } = renderApp(`/o/contoso/app-registrations/${app.id}`);
    const form = await openEdit();
    await userEvent.type(within(form).getByLabelText("Extra addresses"), "a@contoso.example");
    expect(option(form, /Payments production/)).toBeChecked();
    // Someone moved it, and the other vault was unshared too.
    server.use(
      handlers.appRegistration(
        detail({
          bindings: [{ ...registered, registeredVault: { id: platform.id, name: platform.name } }],
        }),
      ),
      handlers.teamKeyVaults([]),
    );
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "app-registrations"] });
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    // The row behind it, not the dialog, which names it as it is too.
    expect(
      await screen.findByText("Shared platform", { ignore: "label *, [role=dialog] *" }),
    ).toBeInTheDocument();
    expect(option(form, /Payments production/)).toBeChecked();
    expect(option(form, /Shared platform/)).toBeInTheDocument();
    server.use(handlers.teamKeyVaultsFails("Lookout hit an error. Try again."));
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(form).toBeInTheDocument();
    expect(option(form, /Payments production/)).toBeChecked();
    expect(within(form).getByLabelText("Extra addresses")).toHaveValue("a@contoso.example");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });
  });
});

describe("where the Organization allows only Registered vaults", () => {
  const openOnly = (
    d: AppRegistrationDetail,
    vaults: TeamKeyVault[],
    org: MyOrganization = member,
    teamDefault: Partial<Pick<TeamKeyVaultList, "defaultVault" | "vaultLocked">> = {},
  ) => open(d, vaults, org, false, teamDefault);

  it("offers no vault by its URI, whatever the default is", async () => {
    const { sent } = openOnly(detail(), [production, platform], member, {
      defaultVault: { registeredVault: null, vaultUri: "https://kv-contoso-x.vault.azure.net/" },
    });
    const form = await openCreate();
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(2);
    expect(within(form).queryByRole("radio", { name: another })).toBeNull();
    expect(within(form).queryByLabelText("Vault URI")).toBeNull();
    expect(form).toHaveTextContent("Contoso only allows Registered vaults.");
    for (const r of within(group(form)).getAllByRole("radio")) expect(r).not.toBeChecked();
    await userEvent.click(option(form, /Payments production/));
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });
    expect(sent[0]).not.toHaveProperty("vaultUri");
  });

  it("says who can help with nothing shared, and submits nothing", async () => {
    const { sent } = openOnly(detail(), []);
    const form = await openCreate();
    expect(form).toHaveTextContent("No Key Vault is shared with Payments");
    expect(form).toHaveTextContent(
      "Contoso only allows new Rotation bindings to Registered vaults. Ask an Organization admin to register your vault, or to share one with Payments.",
    );
    expect(within(form).queryByRole("link")).toBeNull();
    expect(within(form).queryByRole("radiogroup", { name: "Key Vault" })).toBeNull();
    expect(within(form).queryByLabelText("Vault URI")).toBeNull();
    expect(within(form).getByLabelText("Key Vault secret name")).toBeDisabled();
    expect(within(form).getByRole("button", { name: "Create and rotate" })).toBeDisabled();
    fireEvent.submit(form);
    expect(within(form).getByRole("button", { name: "Cancel" })).toBeEnabled();
    await Promise.resolve();
    expect(sent).toEqual([]);
  });

  it("tells an Organization admin where to register or share one", async () => {
    openOnly(detail(), [], contoso);
    const form = await openCreate();
    expect(form).toHaveTextContent("Register a vault, or share one with Payments, under");
    expect(form).not.toHaveTextContent("Ask an Organization admin");
    expect(within(form).getByRole("link", { name: "Key Vaults" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults",
    );
  });

  it("keeps a binding on its unregistered vault, with edits that don't move it", async () => {
    const { sent } = openOnly(detail({ bindings: [unregistered] }), [production]);
    const form = await openEdit();
    const kept = option(form, /kv-contoso-legacy\.vault\.azure\.net/);
    expect(kept).toBeChecked();
    expect(kept).toHaveAccessibleName(/Unregistered vault/);
    expect(kept).toHaveAccessibleDescription(
      "This Rotation binding can stay here. Giving it another Key Vault secret name moves it, which needs a vault shared with Payments.",
    );
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(2);
    expect(within(form).queryByLabelText("Vault URI")).toBeNull();
    await userEvent.type(within(form).getByLabelText("Extra addresses"), "a@contoso.example");
    // Key Vault ignores a name's case, so it's the same one.
    const name = within(form).getByLabelText("Key Vault secret name");
    await userEvent.clear(name);
    await userEvent.type(name, "Storefront");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({
      vaultUri: unregistered.vaultUri,
      keyVaultSecretName: "Storefront",
      extraRecipients: ["a@contoso.example"],
    });
    expect(sent[0]).not.toHaveProperty("registeredVaultId");
  });

  it("says why it can't have another Key Vault secret name there", async () => {
    const { sent } = openOnly(detail({ bindings: [unregistered] }), [production]);
    const form = await openEdit();
    const name = within(form).getByLabelText("Key Vault secret name");
    await userEvent.clear(name);
    await userEvent.type(name, "renamed");
    expect(name).toHaveAccessibleDescription(
      /Another name moves this Rotation binding, and Contoso only allows moving one to a Registered vault shared with Payments\. Choose one, or keep storefront\./,
    );
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();

    // On a Registered vault, any name will do.
    await userEvent.click(option(form, /Payments production/));
    expect(name).not.toHaveAccessibleDescription(/Another name moves/);
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({
      registeredVaultId: production.id,
      keyVaultSecretName: "renamed",
    });
  });

  it("says so with no vault shared to choose instead", async () => {
    openOnly(detail({ bindings: [unregistered] }), []);
    const form = await openEdit();
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(1);
    const name = within(form).getByLabelText("Key Vault secret name");
    await userEvent.clear(name);
    await userEvent.type(name, "renamed");
    expect(name).toHaveAccessibleDescription(
      /None is: keep storefront until an Organization admin shares one\./,
    );
    expect(within(form).getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("lets another name move it to the Registered vault now at its URI", async () => {
    const legacy = { ...platform, name: "Legacy", vaultUri: unregistered.vaultUri };
    const { sent } = openOnly(detail({ bindings: [unregistered] }), [legacy]);
    const form = await openEdit();
    expect(
      option(form, /kv-contoso-legacy\.vault\.azure\.net Unregistered vault/),
    ).toHaveAccessibleDescription(
      "This Rotation binding can stay here as it is. Giving it another Key Vault secret name moves it to the Registered vault Legacy.",
    );
    const name = within(form).getByLabelText("Key Vault secret name");
    await userEvent.clear(name);
    await userEvent.type(name, "renamed");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({
      vaultUri: unregistered.vaultUri,
      keyVaultSecretName: "renamed",
    });
  });

  it("shows what a save refused since it opened, by the vault, and loads the list again", async () => {
    // It opened while a vault's URI was allowed.
    open(detail(), [production], contoso);
    const message =
      "Contoso only allows Rotation bindings to be created on, or moved to, Registered vaults shared with the Team. Choose one shared with Payments, or ask an Organization admin to register this vault or share it.";
    server.use(
      handlers.createRotationBindingFails(403, "unregistered_vaults_not_allowed", message),
    );
    let form = await openCreate();
    await userEvent.click(option(form, another));
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    server.use(handlers.teamKeyVaults([production], false));
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    expect(await within(form).findAllByRole("alert")).toHaveLength(1);
    expect(uriField(form)).toHaveAccessibleDescription(
      new RegExp(`${message.replaceAll(".", "\\.")}.*under Key Vaults\\.`),
    );
    await waitFor(() => {
      expect(uriField(form)).toHaveFocus();
    });
    // Reopened, it offers no URI.
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    form = await openCreate();
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(1);
  });

  it("loads what the Team may use again when it's refused, so the rows behind it say", async () => {
    // It opened while a vault's URI was allowed, and no vault is shared.
    open(detail({ bindings: [unregistered] }), []);
    const form = await openCreate();
    expect(screen.queryByText("Unregistered vault")).toBeNull();
    server.use(
      handlers.createRotationBindingFails(403, "unregistered_vaults_not_allowed", "Not allowed."),
      handlers.teamKeyVaults([], false),
    );
    await userEvent.type(uriField(form), "https://kv-contoso-x.vault.azure.net/");
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent("Not allowed.");
    expect(await screen.findByText("Unregistered vault")).toBeInTheDocument();
    // The dialog keeps what it opened with.
    expect(uriField(form)).toHaveValue("https://kv-contoso-x.vault.azure.net/");
  });

  it("shows a refusal of the vault it keeps by the vault", async () => {
    openOnly(detail({ bindings: [unregistered] }), [production]);
    const message = "Contoso only allows Rotation bindings to be created on Registered vaults.";
    server.use(handlers.saveRotationBindingFails(403, "unregistered_vaults_not_allowed", message));
    const form = await openEdit();
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(message);
    expect(group(form)).toHaveAccessibleDescription(/only allows Rotation bindings/);
    await waitFor(() => {
      expect(option(form, /kv-contoso-legacy/)).toHaveFocus();
    });
  });

  it("marks an unregistered vault on its row, though the Team has no Registered one", async () => {
    openOnly(detail({ bindings: [unregistered] }), []);
    expect(await within(await bindingRow()).findByText("Unregistered vault")).toBeInTheDocument();
  });
});

describe("the vault on a Rotation binding's row, and its page", () => {
  /**
   * The binding's page, as open shows the app registration's: the line
   * above its title, inside its heading, that names its vault.
   */
  async function openPage(...args: Parameters<typeof open>) {
    const [d] = args;
    server.use(...d.bindings.map((b) => handlers.rotationBinding(b)));
    open(...args);
    await userEvent.click(
      await screen.findByRole("link", {
        name: (accessible) => accessible.startsWith("storefront, "),
      }),
    );
    const heading = await screen.findByRole("heading", {
      level: 1,
      name: (name) => name.endsWith(" storefront"),
    });
    return heading.firstElementChild as HTMLElement;
  }

  /** The vault's URI, which the binding page's rail starts with. */
  const uri = () => screen.getByText("Vault URI", { selector: "dt" }).nextElementSibling;

  it("links its Registered vault's name on its page for Organization admins only", async () => {
    server.use(handlers.registeredVaults([]), handlers.registeredVaultNotFound());
    const vault = await openPage(detail({ bindings: [registered] }), [production], contoso);
    expect(await within(vault).findByRole("link", { name: "Payments production" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/${production.id}`,
    );
    expect(uri()).toHaveTextContent(production.vaultUri);
  });

  it("names it, without a link, on its page for everyone else", async () => {
    const vault = await openPage(detail({ bindings: [registered] }), [production]);
    expect(await within(vault).findByText("Payments production")).toBeInTheDocument();
    expect(within(vault).queryByRole("link", { name: "Payments production" })).toBeNull();
    expect(vault).not.toHaveTextContent("Unregistered vault");
  });

  it.each([
    ["Organization admins", contoso],
    ["everyone else", member],
  ])("names it on its row, in a line above the binding's name, for %s", async (_, org) => {
    server.use(handlers.registeredVaults([]));
    open(detail({ bindings: [registered] }), [production], org);
    const row = await bindingRow();
    expect(within(row).getByText("Payments production")).toBeInTheDocument();
    // The row's one link is to the binding.
    expect(within(row).getAllByRole("link")).toHaveLength(1);
    expect(row).not.toHaveTextContent("Unregistered vault");
    expect(row).not.toHaveTextContent("vault.azure.net");
  });

  it("names an unregistered vault by its host in mono, with no Pill, where they're allowed, to a Team member with a Registered one", async () => {
    const { queryClient } = open(
      detail({ bindings: [unregistered], canManageBindings: false, canSeeActivity: true }),
      [production],
    );
    const row = await bindingRow();
    // Once the Team's vaults have loaded, as a Team member who can't manage
    // the binding sees them (the owner's option C, #398).
    await waitFor(() => {
      expect(
        queryClient
          .getQueriesData({ queryKey: ["orgs", "contoso", "key-vaults", "shared-with"] })
          .some(([, data]) => data !== undefined),
      ).toBe(true);
    });
    // Its host above its name says which vault, and, in mono, that it's an
    // unregistered one; the Pill is only where Registered vaults are all
    // that's allowed.
    expect(within(row).getByText("kv-contoso-legacy.vault.azure.net")).toHaveClass("font-mono");
    expect(row).not.toHaveTextContent("Unregistered vault");
  });

  it.each([
    ["with none shared with the Team", detail({ bindings: [unregistered] }), []],
    [
      "to those who can't see which are",
      detail({ bindings: [unregistered], canManageBindings: false }),
      [production],
    ],
  ])("doesn't mark it %s, but names its host", async (_, d, vaults) => {
    open(d, vaults);
    const row = await bindingRow();
    expect(row).toHaveTextContent("kv-contoso-legacy.vault.azure.net");
    expect(row).not.toHaveTextContent("Unregistered vault");
  });

  it.each([
    ["with none shared with the Team", detail({ bindings: [unregistered] }), []],
    [
      "to those who can't see which are",
      detail({ bindings: [unregistered], canManageBindings: false }),
      [production],
    ],
  ])("doesn't mark it on its page %s, but names its host, and its URI", async (_, d, vaults) => {
    const vault = await openPage(d, vaults);
    expect(vault).toHaveTextContent(/^Key Vault kv-contoso-legacy\.vault\.azure\.net$/);
    expect(uri()).toHaveTextContent(unregistered.vaultUri);
    expect(screen.queryByText("Unregistered vault")).toBeNull();
  });
});

// The owner's option C (#398): a row marks a binding on an unregistered
// vault "Unregistered vault" only where the Organization allows only
// Registered vaults, as it can't move within that vault; elsewhere its host,
// in mono above its name, marks it.
describe("the Unregistered vault Pill on a binding's row", () => {
  it("is there where only Registered vaults are allowed", async () => {
    open(detail({ bindings: [unregistered] }), [production], member, false);
    const row = await bindingRow();
    expect(await within(row).findByText("Unregistered vault")).toBeInTheDocument();
    expect(within(row).getByText("kv-contoso-legacy.vault.azure.net")).toHaveClass("font-mono");
  });

  it("isn't where unregistered vaults are allowed, even with a Registered vault shared", async () => {
    const { queryClient } = open(detail({ bindings: [unregistered] }), [production], member, true);
    const row = await bindingRow();
    // Once the vaults the Team may use have loaded, and said so.
    await waitFor(() => {
      expect(
        queryClient
          .getQueriesData({ queryKey: ["orgs", "contoso", "key-vaults", "shared-with"] })
          .some(([, data]) => data !== undefined),
      ).toBe(true);
    });
    expect(within(row).getByText("kv-contoso-legacy.vault.azure.net")).toHaveClass("font-mono");
    expect(row).not.toHaveTextContent("Unregistered vault");
  });
});

describe("the Team's default Key Vault", () => {
  const asDefault = {
    registeredVault: { id: production.id, name: production.name },
    vaultUri: production.vaultUri,
  };

  it("is where a new binding starts, marked Team default", async () => {
    const { sent } = open(detail(), [platform, production], member, true, {
      defaultVault: asDefault,
    });
    const form = await openCreate();
    expect(option(form, /Payments production/)).toBeChecked();
    expect(option(form, /Payments production/)).toHaveAccessibleName(
      "Payments production Team default",
    );
    // Not Locked: the person may choose another.
    expect(within(group(form)).getAllByRole("radio")).toHaveLength(3);
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
    expect(sent[0]).toMatchObject({ registeredVaultId: production.id });
  });

  it("is a vault URI a new binding starts with, where those are allowed", async () => {
    open(detail(), [platform], member, true, {
      defaultVault: {
        registeredVault: null,
        vaultUri: "https://kv-contoso-legacy.vault.azure.net/",
      },
    });
    const form = await openCreate();
    expect(option(form, another)).toBeChecked();
    expect(uriField(form)).toHaveValue("https://kv-contoso-legacy.vault.azure.net/");
  });

  it("is the only vault a new binding may choose while Locked", async () => {
    open(detail(), [platform, production], member, true, {
      defaultVault: asDefault,
      vaultLocked: true,
    });
    const form = await openCreate();
    const options = within(group(form)).getAllByRole("radio");
    expect(options).toHaveLength(1);
    expect(options[0]).toBeChecked();
    expect(form).toHaveTextContent(
      "Locked by the Payments Team’s defaults. Every new Rotation binding of Payments writes here.",
    );
  });

  it("lets a binding already elsewhere stay, or move to it, while Locked", async () => {
    const onPlatform: RotationBinding = {
      ...registered,
      registeredVault: { id: platform.id, name: platform.name },
      vaultUri: platform.vaultUri,
    };
    open(detail({ bindings: [onPlatform] }), [platform, production], member, true, {
      defaultVault: asDefault,
      vaultLocked: true,
    });
    const form = await openEdit();
    const options = within(group(form)).getAllByRole("radio");
    expect(
      options.map((o) => o.getAttribute("aria-checked") ?? (o as HTMLInputElement).checked),
    ).toEqual([true, false]);
    expect(options[0]).toHaveAccessibleName("Shared platform Where it is now All Teams");
    expect(options[1]).toHaveAccessibleName("Payments production Team default");
    expect(form).toHaveTextContent(
      "Locked by the Payments Team’s defaults. It can stay, or move to Payments production.",
    );
  });
});
