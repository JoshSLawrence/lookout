import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it } from "vitest";

import type { EntraTenant } from "../../api/client";
import { CSRF_HEADER } from "../../api/client";
import { contoso, fabrikam, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { orgQuery } from "../../api/queries";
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
    failingSince: null,
    lagSeconds: 42,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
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
    failingSince: "2026-11-15T11:40:00Z",
  },
};

/** One whose last sync failed, once: the worker doesn't count it as failing yet. */
const once: EntraTenant = {
  ...synced,
  tenantId: "ffffffff-6666-4666-8666-666666666666",
  displayName: "Alpine Ski House",
  sync: {
    ...synced.sync,
    lastError: "Microsoft Graph throttled the request. Lookout tries again.",
    lastErrorAt: "2026-11-15T12:01:00Z",
    failingSince: null,
  },
};

/** Fails the Organization's reload with a 503, as the window regaining focus would send it. */
async function failOrganizationReload(queryClient: ReturnType<typeof renderApp>["queryClient"]) {
  server.use(
    http.get("*/api/v1/orgs/:orgSlug", () =>
      HttpResponse.json(
        { code: "internal", message: "Lookout couldn’t reach its database. Try again." },
        { status: 503 },
      ),
    ),
  );
  await queryClient
    .refetchQueries({ queryKey: orgQuery("contoso").queryKey, exact: true })
    .catch(() => undefined);
}

/** Checks the page says why once, inside its main, under its title. */
async function expectOneAlertUnderTitle(title: string) {
  await waitFor(() => {
    expect(screen.getAllByText(/couldn’t reach its database/)).toHaveLength(1);
  });
  const [why] = screen.getAllByText(/couldn’t reach its database/);
  const main = screen.getByRole("main", { hidden: true });
  const h1 = within(main).getByRole("heading", { level: 1, name: title, hidden: true });
  expect(main).toContainElement(why ?? null);
  expect(h1.compareDocumentPosition(why as Node) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
}

/** The rows of the table, in order, by the Entra tenant each names. */
async function rowNames() {
  const table = await screen.findByRole("table", { name: "Entra tenants" });
  return within(table)
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("link")[0]?.textContent);
}

function row(name: string) {
  const link = screen.getByRole("link", { name });
  const tr = link.closest("tr");
  if (!tr) throw new Error(`${name} isn't in a row`);
  return tr;
}

/** Opens a row's ⋯ and picks item from it. */
async function rowAction(name: string, item: string) {
  await userEvent.click(await screen.findByRole("button", { name: `Actions for ${name}` }));
  await userEvent.click(await screen.findByRole("menuitem", { name: item }));
}

/** n Entra tenants that sync, named Tenant 01 to Tenant n. */
function many(n: number): EntraTenant[] {
  return Array.from({ length: n }, (_, i) => ({
    ...synced,
    tenantId: `aaaaaaaa-1111-4111-8111-${String(i).padStart(12, "0")}`,
    displayName: `Tenant ${String(i + 1).padStart(2, "0")}`,
  }));
}

const never: EntraTenant = {
  ...synced,
  tenantId: "dddddddd-4444-4444-8444-444444444444",
  displayName: "Adatum",
  usersMaySignIn: false,
  writeMode: { mode: null, grantedPermissions: [], checkedAt: null },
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
  appRegistrationCount: 0,
};

const insufficient: EntraTenant = {
  ...synced,
  tenantId: "eeeeeeee-5555-4555-8555-555555555555",
  displayName: "Tailspin Toys",
  writeMode: { mode: "insufficient", grantedPermissions: [], checkedAt: "2026-11-15T12:00:00Z" },
  // As the server records it: a sync it stops keeps its error and counts no
  // failure; failingSince stays as it was, null here.
  sync: {
    ...synced.sync,
    lastError: "Microsoft Graph refused the request (403). Grant Application.Read.All.",
    lastErrorAt: "2026-11-15T12:01:00Z",
    failingSince: null,
  },
};

describe("Entra tenants", () => {
  it("lists each Entra tenant as a row, those that can't sync first, then those never synced", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced, never, failing] }),
    );
    renderApp("/o/contoso/entra-tenants");

    expect(await rowNames()).toEqual(["Fabrikam", "Adatum", "Contoso production"]);
    expect(screen.getByRole("link", { name: "Contoso production" })).toHaveAttribute(
      "href",
      `/o/contoso/entra-tenants/${synced.tenantId}`,
    );

    const ok = within(row("Contoso production"));
    expect(ok.getByText(synced.tenantId)).toBeInTheDocument();
    expect(ok.getByText("Owned-only")).toBeInTheDocument();
    expect(ok.getByText("17")).toBeInTheDocument();
    expect(ok.getByText("Synced")).toBeInTheDocument();
    expect(ok.getByText(/^42 s ago · full sync/)).toBeInTheDocument();
    expect(ok.getByText("Allowed")).toBeInTheDocument();

    const broken = within(row("Fabrikam"));
    expect(broken.getByText("Not checked yet")).toBeInTheDocument();
    expect(broken.getByText("Failing")).toBeInTheDocument();
    // Since when, as the Overview says it.
    expect(broken.getByText(/^Since/)).toBeInTheDocument();
    expect(row("Fabrikam").querySelector("time")).toHaveAttribute(
      "datetime",
      "2026-11-15T11:40:00Z",
    );
    expect(broken.getAllByText("—")).toHaveLength(2);

    const waiting = within(row("Adatum"));
    expect(waiting.getByText("Never synced")).toBeInTheDocument();
    expect(waiting.getByText(/^Registered/)).toBeInTheDocument();

    expect(screen.getByRole("status")).toHaveTextContent(
      /^3 Entra tenants · 1 can’t sync · 1 never synced$/,
    );
  });

  it("says under Synced that a tenant has list syncs, with no new column or Pill", async () => {
    const listed: EntraTenant = {
      ...synced,
      tenantId: "ffffffff-6666-4666-8666-666666666666",
      displayName: "Contoso Customers",
      sync: {
        ...synced.sync,
        lagSeconds: 180,
        mode: "list",
        intervalSeconds: 300,
        modeChangedAt: "2026-11-14T08:30:00Z",
      },
    };
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced, listed] }),
    );
    renderApp("/o/contoso/entra-tenants");

    expect(await rowNames()).toEqual(["Contoso Customers", "Contoso production"]);
    const list = within(row("Contoso Customers"));
    expect(list.getByText("Synced")).toBeInTheDocument();
    expect(list.getByText(/^3 min ago · list sync$/)).toBeInTheDocument();
    expect(list.queryByText(/full sync/)).not.toBeInTheDocument();
    // A delta tenant's line is as it was.
    expect(
      within(row("Contoso production")).getByText(/^42 s ago · full sync/),
    ).toBeInTheDocument();
    expect(
      screen
        .getAllByRole("columnheader")
        .map((h) => h.textContent)
        .filter((h) => /list sync|sync mode|delta/i.test(h)),
    ).toEqual([]);
    expect(list.queryByText(/^list sync$/i)).not.toBeInTheDocument();
    expect(document.body).not.toHaveTextContent(/B2C/);
  });

  it("doesn't count a sync that failed once as can't sync, and says it failed", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced, once] }),
    );
    renderApp("/o/contoso/entra-tenants");

    // By name, not first.
    expect(await rowNames()).toEqual(["Alpine Ski House", "Contoso production"]);
    expect(screen.queryByText(/can’t sync/)).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/^2 Entra tenants$/);
    const r = within(row("Alpine Ski House"));
    expect(r.getByText("Synced")).toBeInTheDocument();
    expect(r.queryByText("Failing")).not.toBeInTheDocument();
    expect(r.getByText(/^Last sync failed/)).toBeInTheDocument();
  });

  it("says how many can't sync, Insufficient ones too, and shows only those", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced, insufficient, failing] }),
    );
    renderApp("/o/contoso/entra-tenants");

    expect(await rowNames()).toEqual(["Fabrikam", "Tailspin Toys", "Contoso production"]);
    expect(screen.getByText("2 Entra tenants can’t sync.")).toBeInTheDocument();
    // Its write mode stops its syncs: that's what its row says, not a failed sync.
    const stopped = within(row("Tailspin Toys"));
    expect(stopped.getByText("Stopped")).toBeInTheDocument();
    // It synced before: when, still.
    expect(stopped.getByText("Write mode Insufficient · last synced 42 s ago")).toBeInTheDocument();
    expect(stopped.queryByText(/Last sync failed/)).not.toBeInTheDocument();
    expect(stopped.queryByText("Synced")).not.toBeInTheDocument();
    // It isn't an alert: it was so when the page loaded.
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(await rowNames()).toEqual(["Fabrikam", "Tailspin Toys"]);
    expect(screen.getByRole("status")).toHaveTextContent(/^2 of 3 Entra tenants · 2 can’t sync$/);

    await userEvent.click(screen.getByRole("button", { name: "Show all" }));
    expect(await rowNames()).toHaveLength(3);
  });

  it("is the same table for one Entra tenant, three and ten", async () => {
    for (const n of [1, 3, 10]) {
      server.use(
        handlers.getMe(testMeWithOrgs),
        handlers.getOrganization(contoso),
        handlers.entraTenants({ entraTenants: many(n).reverse() }),
      );
      const { unmount } = renderApp("/o/contoso/entra-tenants");
      expect(await rowNames()).toEqual(many(n).map((t) => t.displayName));
      expect(screen.getByRole("status")).toHaveTextContent(
        new RegExp(`^${String(n)} Entra tenants?$`),
      );
      expect(screen.queryByText(/can’t sync/)).not.toBeInTheDocument();
      unmount();
    }
  });

  it("says when there are none yet", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [] }),
    );
    renderApp("/o/contoso/entra-tenants");
    expect(await screen.findByText("No Entra tenants yet")).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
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

  it("tests a connection from its row, and says which and what's wrong", async () => {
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
    await rowAction("Contoso production", "Test the connection");
    expect(
      await screen.findByText(/Connection failed\. Grant Application\.ReadWrite\.All/),
    ).toBeInTheDocument();
    const result = screen
      .getAllByRole("status")
      .find((s) => /Connection failed/.test(s.textContent));
    expect(result).toHaveTextContent(
      /^Contoso production: Connection failed\. Grant Application\.ReadWrite\.All/,
    );
  });

  it("says once that a connection works, as the API puts it", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.testEntraConnection({
        ok: true,
        problem: null,
        message: "The connection works. It has Application.ReadWrite.All.",
        writeMode: "tenant_wide",
        grantedPermissions: ["Application.ReadWrite.All"],
      }),
    );
    renderApp("/o/contoso/entra-tenants");
    await rowAction("Contoso production", "Test the connection");
    const result = await screen.findByText(/The connection works/);
    expect(result.closest("[role=status]")).toHaveTextContent(
      /^Contoso production: The connection works\. It has Application\.ReadWrite\.All\.$/,
    );
  });

  it("doesn't call a new client secret that Entra doesn't accept everywhere yet a failure", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.testEntraConnection({
        ok: false,
        problem: "secret_propagating",
        message: "Entra refused the client secret Lookout rotated to less than an hour ago.",
        writeMode: null,
        grantedPermissions: [],
      }),
    );
    renderApp("/o/contoso/entra-tenants");
    await rowAction("Contoso production", "Test the connection");
    const result = await screen.findByText(/Entra refused the client secret/);
    expect(result.closest("[role=status]")).toHaveTextContent(
      /^Contoso production: Entra refused the client secret Lookout rotated to/,
    );
  });

  it("keeps the list, and an open Edit dialog, when a reload of the Organization fails, saying why once", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
    );
    const { queryClient } = renderApp("/o/contoso/entra-tenants");
    await rowAction("Contoso production", "Edit…");
    const form = screen.getByRole("form", { name: "Edit Contoso production" });
    await failOrganizationReload(queryClient);
    await expectOneAlertUnderTitle("Entra tenants");
    expect(screen.getByRole("form", { name: "Edit Contoso production" })).toBe(form);
    expect(screen.getByRole("table", { name: "Entra tenants", hidden: true })).toBeInTheDocument();
  });

  it("edits an Entra tenant from its row", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
    );
    renderApp("/o/contoso/entra-tenants");
    await rowAction("Contoso production", "Edit…");
    const form = screen.getByRole("form", { name: "Edit Contoso production" });
    expect(within(form).getByLabelText("Display name")).toHaveValue("Contoso production");
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    await waitFor(() => {
      expect(screen.getByRole("button", { name: "Actions for Contoso production" })).toHaveFocus();
    });
  });

  it("removes an Entra tenant from its row only once its name is typed", async () => {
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
    await rowAction("Contoso production", "Remove…");
    const form = screen.getByRole("form", { name: "Remove Contoso production" });
    expect(within(form).getByText(/17 app registrations/)).toBeInTheDocument();
    const confirm = within(form).getByRole("button", { name: "Remove Entra tenant" });
    expect(confirm).toBeDisabled();
    await userEvent.type(within(form).getByRole("textbox"), "Contoso");
    expect(confirm).toBeDisabled();
    await userEvent.type(within(form).getByRole("textbox"), " production");
    server.use(handlers.entraTenants({ entraTenants: [] }));
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(removed).toEqual([{ tenantId: synced.tenantId, confirm: "Contoso production" }]);
    });
    // Its row, and what opened the dialog, are gone: focus goes to the title.
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Entra tenants", level: 1 })).toHaveFocus();
    });
  });

  it("says what reaches vaults with its Entra connection, and links to Key Vaults", async () => {
    const message = "The Registered vault Payments production uses this Entra tenant's connection.";
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.removeEntraTenantFails("connection_in_use", message),
    );
    renderApp("/o/contoso/entra-tenants");
    await rowAction("Contoso production", "Remove…");
    const dialog = screen.getByRole("dialog");
    await userEvent.type(within(dialog).getByLabelText(/to confirm/), "Contoso production");
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove Entra tenant" }));
    const alert = await within(dialog).findByRole("alert");
    expect(alert).toHaveTextContent(message);
    // A Registered vault isn't the only thing that may.
    expect(alert).toHaveTextContent("Lookout reaches vaults with its Entra connection");
    expect(within(alert).getByRole("link", { name: "Open Key Vaults" })).toHaveAttribute(
      "href",
      "/o/contoso/key-vaults",
    );
  });

  it("is for Organization admins only", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({ entraTenants: [synced] }),
    );
    renderApp("/o/fabrikam/entra-tenants");
    expect(await screen.findByText(/^Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("table")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Register an Entra tenant" }),
    ).not.toBeInTheDocument();
  });

  it("shows the tab to Organization admins only", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      // The Overview it opens, with nothing in it.
      handlers.teams({ teams: [] }),
      handlers.emptySummary(),
    );
    renderApp("/o/fabrikam");
    expect(await screen.findByRole("heading", { name: "Fabrikam" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Entra tenants" })).not.toBeInTheDocument();
  });
});
