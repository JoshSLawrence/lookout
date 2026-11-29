import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, delay, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type { KeyVaultConnectionList } from "../../api/client";
import { contoso, fabrikam, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { entra, id, noUses, vaults, writer } from "../../test/keyVaultConnections";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// The Key Vaults page's Connections tab: a table of the Key Vault
// connections, each a link to its page, and the Entra connections, read-only.

const path = "/o/contoso/key-vaults/connections";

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

const table = () => screen.findByRole("table", { name: "Key Vault connections" });
const row = async (name = "Vault writer") =>
  within(await table()).findByRole("row", { name: new RegExp(`^${name}`) });
const menu = async (name = "Vault writer") => {
  await userEvent.click(
    within(await row(name)).getByRole("button", { name: `Actions for ${name}` }),
  );
  return screen.getByRole("menu", { name: `Actions for ${name}` });
};

describe("The Connections tab", () => {
  it("is a tab of its own, between which focus stays on the tabs", async () => {
    open();
    server.use(
      handlers.registeredVaults([]),
      handlers.keyVaultSettings({
        unregisteredVaults: "allowed",
        unregisteredVaultConnection: null,
        teamDefaultVaultUris: [],
        version: 1,
        unregisteredBindingCount: 0,
      }),
      handlers.unregisteredVaults({ vaults: [], total: 0, bindingsTotal: 0 }),
    );
    await table();
    const tabs = screen.getByRole("navigation", { name: "Key Vaults" });
    expect(within(tabs).getByRole("link", { name: "Connections" })).toHaveAttribute(
      "aria-current",
      "page",
    );
    expect(within(tabs).getByRole("link", { name: "Connections" })).toHaveAttribute("href", path);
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

  it("lists each Key Vault connection, how it's doing and what uses it, as a row", async () => {
    const soon = new Date(Date.now() + 20.5 * 24 * 60 * 60 * 1000).toISOString();
    open({
      connections: [
        writer({
          selfRotation: selfRotation({ expiresAt: soon, lastRotatedAt: "2026-11-21T09:00:00Z" }),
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
          health: "failing",
          failingSince: "2026-11-22T21:40:00Z",
          selfRotation: selfRotation({
            status: "blocked",
            expiryStatus: "unseen",
            expiresAt: null,
            clientSecretKeyId: null,
            problem: "This Organization has no Entra tenant registered. Register it.",
          }),
        }),
        writer({
          id: id(3),
          displayName: "Unchecked",
          health: "not_tested",
          lastTest: null,
          selfRotation: selfRotation({
            enabled: false,
            status: "disabled",
            expiryStatus: "unchecked",
            expiresAt: null,
          }),
        }),
      ],
    });
    await waitFor(() => {
      expect(
        screen.getAllByRole("status").find((s) => /Key Vault connection/.test(s.textContent)),
      ).toHaveTextContent(/^3 Key Vault connections · 1 failing$/);
    });
    const first = await row();
    expect(within(first).getByRole("link", { name: "Vault writer" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/connections/${id(1)}`,
    );
    expect(within(first).getByText(id(11))).toBeInTheDocument();
    expect(within(first).getByText("Healthy")).toBeInTheDocument();
    expect(within(first).getByText("Expires in 20 days")).toBeInTheDocument();
    expect(first).toHaveTextContent(/Self-rotation on · rotated/);
    expect(within(first).getByRole("link", { name: "3 vaults use Vault writer" })).toHaveAttribute(
      "href",
      `/o/contoso/key-vaults/connections/${id(1)}?tab=vaults`,
    );
    expect(first).toHaveTextContent("and unregistered vaults");

    const other = await row("Elsewhere");
    expect(within(other).getByText("Failing")).toBeInTheDocument();
    expect(other).toHaveTextContent(/Since/);
    expect(within(other).getByText("Expiry unknown")).toBeInTheDocument();
    expect(within(other).getByText("Can’t rotate")).toBeInTheDocument();
    expect(within(other).queryByRole("link", { name: /vaults? use/ })).not.toBeInTheDocument();

    const unchecked = await row("Unchecked");
    expect(within(unchecked).getAllByText("Not checked yet")).toHaveLength(2);
    expect(unchecked).toHaveTextContent("Self-rotation off");
  });

  it("lists those failing or retrying first, then the rest, each by name", async () => {
    open({
      connections: [
        writer({ id: id(1), displayName: "Archive reader" }),
        writer({ id: id(2), displayName: "Vault writer", health: "retrying" }),
        writer({ id: id(3), displayName: "Billing writer", health: "failing" }),
        writer({ id: id(4), displayName: "Unchecked", health: "not_tested" }),
      ],
    });
    await row("Unchecked");
    const names = within(await table())
      .getAllByRole("row")
      .slice(1)
      .map((r) => within(r).getAllByRole("link")[0]?.textContent);
    expect(names).toEqual(["Billing writer", "Vault writer", "Archive reader", "Unchecked"]);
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
    const entraTable = screen.getByRole("table", { name: "Entra connections" });
    const [, first, second] = within(entraTable).getAllByRole("row") as [
      HTMLElement,
      HTMLElement,
      HTMLElement,
    ];
    expect(within(first).getByRole("link", { name: "Contoso workforce" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${id(10)}`,
    );
    expect(within(first).getByText("Tenant-wide")).toBeInTheDocument();
    expect(within(first).getByRole("link", { name: "Shared platform" })).toBeInTheDocument();
    expect(first).toHaveTextContent("· 46 Rotation bindings");
    expect(first).toHaveTextContent("19 Rotation bindings to unregistered vaults");
    expect(second).toHaveTextContent("Not checked yet");
    expect(second).toHaveTextContent("No vaults");
    expect(within(entraTable).queryByRole("button")).not.toBeInTheDocument();
  });

  it("says when there are no Entra connections", async () => {
    open({ connections: [], entraConnections: [] });
    expect(await screen.findByText("No Entra tenant is registered.")).toBeInTheDocument();
  });

  it("sends a link to a connection, as emails have, to its page", async () => {
    server.use(handlers.keyVaultConnection(writer()), handlers.registeredVaults([]));
    open({}, `${path}#${id(1)}`);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Vault writer" }),
    ).toBeInTheDocument();
    expect(window.location.pathname).toBe(`/o/contoso/key-vaults/connections/${id(1)}`);
    expect(window.location.hash).toBe("");
  });

  it("opens a row's connection from its menu", async () => {
    open();
    const items = within(await menu()).getAllByRole("menuitem");
    expect(items.map((i) => i.textContent)).toEqual([
      "Open",
      "Test the connection",
      "Edit…",
      "Remove…",
    ]);
    expect(items[0]).toHaveAttribute("href", `/o/contoso/key-vaults/connections/${id(1)}`);
  });

  it("tests a row's connection, and says what it found above the table", async () => {
    open();
    server.use(
      handlers.testKeyVaultConnection({
        ok: false,
        problem: "secret_expired",
        message: "The client secret has expired.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await waitFor(() => {
      expect(
        screen.getByText(/^Vault writer: Connection failed\. The client secret has expired\./),
      ).toBeInTheDocument();
    });
    expect(
      screen
        .getByText(/^Vault writer: Connection failed\. The client secret has expired\./)
        .closest("[role]"),
    ).toHaveAttribute("role", "status");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    server.use(
      handlers.testKeyVaultConnection({
        ok: true,
        problem: null,
        message: "The connection works: Lookout got a Key Vault token with it.",
        testedAt: "2026-11-23T10:00:00Z",
      }),
    );
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await waitFor(() => {
      expect(screen.getByText(/^Vault writer: The connection works/)).toBeInTheDocument();
    });
  });

  it("edits a row's connection, and gives focus back to its menu", async () => {
    const { sent, record } = open();
    server.use(
      handlers.updateKeyVaultConnection(writer({ version: 4, displayName: "Renamed" }), record),
    );
    await userEvent.click(within(await menu()).getByRole("menuitem", { name: "Edit…" }));
    const form = screen.getByRole("form", { name: "Edit Vault writer" });
    const name = within(form).getByLabelText("Display name");
    await userEvent.clear(name);
    await userEvent.type(name, "Renamed");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Saved Renamed.")).toBeInTheDocument();
    expect(sent).toEqual([{ version: 3, displayName: "Renamed" }]);
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Actions for Vault writer" })).toHaveFocus();
    });
  });

  it("removes a row's connection once its name is typed, and then focuses the list", async () => {
    const removed: (string | null)[] = [];
    open();
    await userEvent.click(within(await menu()).getByRole("menuitem", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Vault writer?" });
    const confirm = within(dialog).getByRole("button", { name: "Remove connection" });
    await userEvent.type(
      within(dialog).getByLabelText("Type Vault writer to confirm"),
      "Vault writer",
    );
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

  it("says a row's connection is in use rather than removing it", async () => {
    open({
      connections: [
        writer({ uses: { ...noUses, vaults: vaults.slice(0, 1), vaultBindingCount: 4 } }),
      ],
    });
    await userEvent.click(within(await menu()).getByRole("menuitem", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Vault writer is in use" });
    expect(dialog).toHaveTextContent("A Registered vault uses it: Payments production.");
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
    await row();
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
              failingSince: null,
              lagSeconds: null,
              mode: "delta",
              intervalSeconds: 60,
              modeChangedAt: null,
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

  it("says when Lookout can't read a connection's client secret, however it last checked", async () => {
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
    const first = await row();
    expect(within(first).getByText("Healthy")).toBeInTheDocument();
    expect(within(first).getByText("Can’t read its client secret")).toBeInTheDocument();
  });

  it("says a connection reaches only unregistered vaults", async () => {
    open({
      connections: [
        writer({ uses: { ...noUses, unregisteredBindingCount: 2 } }),
        writer({
          id: id(2),
          displayName: "Chosen",
          uses: { ...noUses, unregisteredVaults: true },
        }),
      ],
    });
    for (const name of ["Vault writer", "Chosen"]) {
      const r = await row(name);
      expect(r).toHaveTextContent("Unregistered vaults only");
      expect(r).not.toHaveTextContent(/No vaults|\b0\b/);
    }
  });

  it("names the connection a row's test couldn't run for, in the status region", async () => {
    open();
    const limited =
      "Lookout checks each Key Vault connection at most once every 10 seconds. Try again in 10 seconds.";
    server.use(handlers.testKeyVaultConnectionFails(429, "rate_limited", limited));
    await row();
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    expect(region).toBeDefined();
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await waitFor(() => {
      expect(region).toHaveTextContent(`Vault writer: ${limited}`);
    });
  });

  it("drops a connection removed on its page from the list at once, and focuses the list once", async () => {
    open();
    server.use(handlers.keyVaultConnection(writer()), handlers.registeredVaults([]));
    await userEvent.click(within(await row()).getByRole("link", { name: "Vault writer" }));
    await screen.findByRole("heading", { level: 1, name: "Vault writer" });
    server.use(
      handlers.removeKeyVaultConnection(),
      // The list loads again slowly: what's shown meanwhile is without it.
      http.get("*/api/v1/orgs/:orgSlug/key-vault-connections", async () => {
        await delay("infinite");
        return HttpResponse.json({});
      }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Vault writer?" });
    await userEvent.type(
      within(dialog).getByLabelText("Type Vault writer to confirm"),
      "Vault writer",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove connection" }));
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Key Vault connections" })).toHaveFocus();
    });
    expect(screen.queryByRole("link", { name: "Vault writer" })).not.toBeInTheDocument();
    // A reload doesn't focus it again.
    await waitFor(() => {
      expect(
        (window.history.state as { focusConnections?: boolean } | null)?.focusConnections,
      ).toBeFalsy();
    });
  });

  it("says what the last test a row's menu started found, whichever answers last", async () => {
    open({ connections: [writer(), writer({ id: id(2), displayName: "Other writer" })] });
    let answerFirst: () => void = () => undefined;
    const firstAnswered = new Promise<void>((resolve) => {
      answerFirst = resolve;
    });
    server.use(
      http.post(
        "*/api/v1/orgs/:orgSlug/key-vault-connections/:connectionId/test",
        async ({ params }) => {
          if (params.connectionId === id(1)) await firstAnswered;
          return HttpResponse.json({
            ok: true,
            problem: null,
            message: `Tested ${String(params.connectionId)}.`,
            testedAt: "2026-11-23T10:00:00Z",
          });
        },
      ),
    );
    await row();
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await userEvent.click(
      within(await menu("Other writer")).getByRole("menuitem", { name: "Test the connection" }),
    );
    await waitFor(() => {
      expect(region).toHaveTextContent(`Other writer: Tested ${id(2)}.`);
    });
    answerFirst();
    // Vault writer's answer arrives, and changes nothing.
    await waitFor(() => {
      expect(
        within(screen.getByRole("row", { name: /^Vault writer/ })).getByRole("button", {
          name: "Actions for Vault writer",
        }),
      ).not.toHaveAttribute("aria-busy", "true");
    });
    expect(region).toHaveTextContent(`Other writer: Tested ${id(2)}.`);
  });

  /** Answers each connection's test once it's told to, with what it found. */
  function heldTests() {
    const answer: Record<string, () => void> = {};
    server.use(
      http.post(
        "*/api/v1/orgs/:orgSlug/key-vault-connections/:connectionId/test",
        async ({ params }) => {
          const connectionId = String(params.connectionId);
          await new Promise<void>((resolve) => {
            answer[connectionId] = resolve;
          });
          return HttpResponse.json({
            ok: true,
            problem: null,
            message: `Tested ${connectionId}.`,
            testedAt: "2026-11-23T10:00:00Z",
          });
        },
      ),
    );
    return answer;
  }

  /** Waits until a row's test has been answered and its menu is idle again. */
  async function answered(name: string) {
    await waitFor(() => {
      expect(screen.getByRole("button", { name: `Actions for ${name}` })).not.toHaveAttribute(
        "aria-busy",
        "true",
      );
    });
  }

  it("still says what a row's test found when another row is edited meanwhile", async () => {
    open({ connections: [writer(), writer({ id: id(2), displayName: "Other writer" })] });
    const answer = heldTests();
    await row();
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await userEvent.click(
      within(await menu("Other writer")).getByRole("menuitem", { name: "Edit…" }),
    );
    await userEvent.click(
      within(screen.getByRole("form", { name: "Edit Other writer" })).getByRole("button", {
        name: "Cancel",
      }),
    );
    await waitFor(() => {
      expect(answer[id(1)]).toBeDefined();
    });
    answer[id(1)]?.();
    await waitFor(() => {
      expect(region).toHaveTextContent(`Vault writer: Tested ${id(1)}.`);
    });
  });

  it("says nothing of a row's test that answers after the row is edited", async () => {
    open();
    const answer = heldTests();
    await row();
    const region = screen.getAllByRole("status").find((s) => s.textContent === "");
    await userEvent.click(
      within(await menu()).getByRole("menuitem", { name: "Test the connection" }),
    );
    await userEvent.click(within(await menu()).getByRole("menuitem", { name: "Edit…" }));
    await userEvent.click(
      within(screen.getByRole("form", { name: "Edit Vault writer" })).getByRole("button", {
        name: "Cancel",
      }),
    );
    await waitFor(() => {
      expect(answer[id(1)]).toBeDefined();
    });
    answer[id(1)]?.();
    await answered("Vault writer");
    expect(region).toHaveTextContent(/^$/);
  });

  it("keeps the connections it loaded when loading them again fails, and says so", async () => {
    const { queryClient } = open();
    await row();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/key-vault-connections", () =>
        HttpResponse.json(
          { code: "forbidden", message: "Lookout couldn't list the connections. Try again." },
          { status: 403 },
        ),
      ),
    );
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "key-vaults"] });
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Lookout couldn't list the connections. Try again.",
    );
    expect(within(await table()).getByRole("link", { name: "Vault writer" })).toBeInTheDocument();
  });

  it("doesn't let a load of the list that was under way bring back a connection removed on its page", async () => {
    const { queryClient } = open();
    server.use(handlers.keyVaultConnection(writer()), handlers.registeredVaults([]));
    await userEvent.click(within(await row()).getByRole("link", { name: "Vault writer" }));
    await screen.findByRole("heading", { level: 1, name: "Vault writer" });
    // A load of the list, from before the removal, that answers after it.
    let release: () => void = () => undefined;
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    let loads = 0;
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/key-vault-connections", async () => {
        loads++;
        if (loads === 1) {
          await held;
          return HttpResponse.json({ connections: [writer()], entraConnections: [entra()] });
        }
        await delay("infinite");
        return HttpResponse.json({});
      }),
      handlers.removeKeyVaultConnection(),
    );
    // It answers as soon as the list has been rewritten without the
    // connection. By then it must have been cancelled, or what it answers
    // would put the connection back.
    const setQueryData = queryClient.setQueryData.bind(queryClient);
    const loadingWhenWritten: string[] = [];
    vi.spyOn(queryClient, "setQueryData").mockImplementation((key, updater) => {
      if (key.join("/") === "orgs/contoso/key-vaults/connections") {
        loadingWhenWritten.push(queryClient.getQueryState(key)?.fetchStatus ?? "none");
      }
      const data = setQueryData(key, updater);
      if (key.join("/") === "orgs/contoso/key-vaults/connections") release();
      return data;
    });
    void queryClient.refetchQueries({
      queryKey: ["orgs", "contoso", "key-vaults", "connections"],
      exact: true,
    });
    await userEvent.click(screen.getByRole("button", { name: "Remove…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove Vault writer?" });
    await userEvent.type(
      within(dialog).getByLabelText("Type Vault writer to confirm"),
      "Vault writer",
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove connection" }));
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Key Vault connections" })).toHaveFocus();
    });
    expect(loadingWhenWritten).toEqual(["idle"]);
    await held;
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(screen.queryByRole("link", { name: "Vault writer" })).not.toBeInTheDocument();
  });
});
