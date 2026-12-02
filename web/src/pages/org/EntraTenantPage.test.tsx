import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { describe, expect, it, vi } from "vitest";

import type { AppRegistration, AuditEntry, EntraTenant } from "../../api/client";
import { contoso, fabrikam, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { orgQuery } from "../../api/queries";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const adminConsentUrl =
  "https://login.microsoftonline.com/aaaaaaaa-1111-4111-8111-111111111111/v2.0/adminconsent?client_id=dddddddd-4444-4444-8444-444444444444&redirect_uri=https%3A%2F%2Flookout.contoso.example%2Fapi%2Fv1%2Fauth%2Fcallback&scope=openid%20profile%20email";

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
  signInApproval: {
    status: "not_approved",
    checkedAt: "2026-11-15T12:00:00Z",
    signInClientId: "dddddddd-4444-4444-8444-444444444444",
    adminConsentUrl,
  },
  appRegistrationCount: 17,
  createdAt: "2026-11-10T09:00:00Z",
};

const path = `/o/contoso/entra-tenants/${synced.tenantId}`;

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

const payroll: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: synced.tenantId,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Payroll API",
  createdInEntraAt: null,
  ownerObjectIds: [],
  isEntraConnection: false,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: null,
  teamName: null,
  claimedAt: null,
  managed: false,
  management: "unmanaged",
  unmanagedClientSecrets: 0,
  exemptClientSecrets: 0,
  exemption: null,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 0,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: null,
  clientSecrets: [],
  certificates: [],
};

/** The page's header, once the page has loaded. */
async function pageHeader() {
  const title = await screen.findByRole("heading", { level: 1, name: /Contoso production/ });
  const header = title.closest("header");
  if (!header) throw new Error("the page's title isn't in a header");
  return header;
}

/** What every admin's view of the page loads. */
function tenantHandlers(tenant: EntraTenant = synced) {
  return [
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.entraTenant(tenant),
  ];
}

describe("an Entra tenant's page", () => {
  it("opens on its Entra connection: its client secret and what it may do", async () => {
    server.use(...tenantHandlers());
    renderApp(path);

    expect(
      await screen.findByRole("heading", { name: "Contoso production", level: 1 }),
    ).toBeInTheDocument();
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(within(crumbs).getByRole("link", { name: "Entra tenants" })).toHaveAttribute(
      "href",
      "/o/contoso/entra-tenants",
    );
    expect(within(crumbs).getByText("Contoso production")).toHaveAttribute("aria-current", "page");

    const header = await pageHeader();
    expect(within(header).getByText("Owned-only")).toBeInTheDocument();
    expect(within(header).getByText("Users may sign in")).toBeInTheDocument();
    expect(within(header).getByText("Self-rotation: On")).toBeInTheDocument();
    expect(within(header).queryByText("Can’t sync")).not.toBeInTheDocument();
    // The line under the title: its ID, how many, and when it last synced.
    expect(within(header).getByText(synced.tenantId)).toBeVisible();
    expect(within(header).getByText(/17 app registrations · synced 42 s ago/)).toBeInTheDocument();

    const tabs = screen.getByRole("tablist", { name: "Contoso production" });
    expect(
      within(tabs)
        .getAllByRole("tab")
        .map((t) => t.textContent),
    ).toEqual(["Connection", "App registrations 17", "Details", "Activity"]);
    expect(within(tabs).getByRole("tab", { name: "Connection" })).toHaveAttribute(
      "aria-selected",
      "true",
    );

    const panel = screen.getByRole("tabpanel", { name: "Connection" });
    const secret = within(panel).getByRole("region", { name: "Client secret" });
    expect(within(secret).getByRole("group", { name: /Self-rotation of/ })).toBeInTheDocument();
    expect(
      within(secret).getByRole("button", {
        name: "Turn off self-rotation of the Entra connection of Contoso production",
      }),
    ).toBeInTheDocument();
    const access = within(panel).getByRole("region", { name: "Access" });
    expect(access).toHaveTextContent("Lookout can rotate client secrets only on app registrations");
    expect(within(access).getByText("Application.ReadWrite.OwnedBy")).toBeInTheDocument();
    expect(within(access).getByText("180 days (app management policy)")).toBeInTheDocument();
    expect(within(panel).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("keeps the page, and an open Edit dialog, when a reload of the Organization fails, saying why once", async () => {
    server.use(...tenantHandlers());
    const { queryClient } = renderApp(path);
    await screen.findByRole("heading", { name: "Contoso production", level: 1 });
    await userEvent.click(screen.getByRole("button", { name: "Edit Contoso production" }));
    const dialog = screen.getByRole("dialog", { name: "Edit Contoso production" });
    await failOrganizationReload(queryClient);
    await expectOneAlertUnderTitle("Contoso production");
    expect(screen.getByRole("dialog", { name: "Edit Contoso production" })).toBe(dialog);
    expect(screen.queryByText("Couldn’t load the Entra tenant")).toBeNull();
  });

  it("opens the tab a link names, and keeps the open tab in the URL", async () => {
    const asked: URL[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }, (r) => {
        asked.push(new URL(r.url));
      }),
    );
    renderApp(`${path}?tab=details`);

    const details = await screen.findByRole("tabpanel", { name: "Details" });
    expect(within(details).getByText(synced.connection.clientId)).toBeInTheDocument();
    const signIn = within(details).getByRole("region", { name: "Sign-in" });
    expect(within(signIn).getByText("Not yet approved")).toBeInTheDocument();
    expect(within(signIn).getByRole("link", { name: adminConsentUrl })).toHaveAttribute(
      "href",
      adminConsentUrl,
    );
    // The App registrations tab loads only once it's opened.
    expect(asked).toEqual([]);

    await userEvent.click(screen.getByRole("tab", { name: /App registrations/ }));
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=app-registrations");
    });
    await waitFor(() => {
      expect(asked.map((u) => u.searchParams.get("entraTenantId"))).toContain(synced.tenantId);
    });

    await userEvent.click(screen.getByRole("tab", { name: "Connection" }));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("lists the tenant's own app registrations, read-only", async () => {
    server.use(
      ...tenantHandlers(),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    );
    renderApp(`${path}?tab=app-registrations`);
    const panel = await screen.findByRole("tabpanel", { name: /App registrations/ });
    expect(
      await within(panel).findByText("No app registrations in Contoso production"),
    ).toBeInTheDocument();
    expect(panel).toHaveTextContent("Its last sync found none.");
  });

  // The page is the Entra tenant, so its rows don't name it
  // (ui-review-at-scale.md §5.1); they name the Team, or Unclaimed.
  it("lists its app registrations without naming the Entra tenant on each row", async () => {
    server.use(
      ...tenantHandlers(),
      // A claimed row's Release asks which Teams the person manages.
      handlers.teams({ teams: [] }),
      handlers.appRegistrations({
        appRegistrations: [
          payroll,
          {
            ...payroll,
            id: "c1c1c1c1-0000-4000-8000-000000000002",
            displayName: "Ledger Export",
            teamId: "0a0a0a0a-0000-4000-8000-000000000001",
            teamName: "Payments",
            claimedAt: "2026-11-10T00:00:00Z",
          },
        ],
        nextCursor: null,
        total: 2,
      }),
    );
    renderApp(`${path}?tab=app-registrations`);
    const panel = await screen.findByRole("tabpanel", { name: /App registrations/ });
    const ledger = await within(panel).findByRole("row", { name: /Ledger Export/ });
    const headings = within(panel)
      .getAllByRole("columnheader")
      .map((h) => h.textContent);
    expect(headings).toContain("Team");
    expect(headings).not.toContain("Entra tenant");
    expect(within(ledger).getByRole("link", { name: "Payments" })).toBeInTheDocument();
    for (const row of [ledger, within(panel).getByRole("row", { name: /Payroll API/ })]) {
      expect(within(row).queryByText("Contoso production")).toBeNull();
    }
  });

  it("shows its Activity, the audit entries related to it", async () => {
    const asked: URL[] = [];
    const entry: AuditEntry = {
      id: "1",
      at: "2026-11-16T09:46:00Z",
      action: "entra_tenant.registered",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "entra_tenant", id: synced.tenantId },
      organizationId: contoso.id,
      appRegistrationId: null,
      teamId: null,
      entraTenantId: synced.tenantId,
      details: { displayName: "Contoso production" },
    };
    server.use(
      ...tenantHandlers(),
      handlers.auditActions({ groups: [] }),
      handlers.members({ members: [] }),
      handlers.orgAudit([{ entries: [entry], nextCursor: null }], (url) => {
        asked.push(url);
      }),
    );
    renderApp(`${path}?tab=activity`);
    const panel = await screen.findByRole("tabpanel", { name: "Activity" });
    expect(await within(panel).findByRole("table")).toBeInTheDocument();
    expect(asked.map((u) => u.searchParams.get("entraTenantId"))).toEqual([synced.tenantId]);
  });

  it("links a Key Vault connection in its Activity to that connection's page", async () => {
    const connectionId = "bbbbbbbb-0000-4000-8000-000000000001";
    const entry: AuditEntry = {
      id: "1",
      at: "2026-11-16T09:46:00Z",
      action: "key_vault_connection.created",
      actor: { type: "system", account: null },
      actingRole: "organization_admin",
      target: { type: "key_vault_connection", id: connectionId },
      organizationId: contoso.id,
      appRegistrationId: null,
      teamId: null,
      entraTenantId: synced.tenantId,
      details: { displayName: "Vault writer", clientId: "c0c0c0c0-0000-4000-8000-000000000001" },
    };
    server.use(
      ...tenantHandlers(),
      handlers.auditActions({ groups: [] }),
      handlers.members({ members: [] }),
      handlers.orgAudit([
        {
          entries: [entry],
          nextCursor: null,
          objects: [
            { type: "key_vault_connection", id: connectionId },
            { type: "entra_tenant", id: synced.tenantId },
          ],
        },
      ]),
    );
    renderApp(`${path}?tab=activity`);
    const panel = await screen.findByRole("tabpanel", { name: "Activity" });
    expect(
      await within(panel).findByRole("link", { name: "Vault writer, Key Vault connection" }),
    ).toHaveAttribute("href", `/o/contoso/key-vaults/connections/${connectionId}`);
  });

  it("doesn't link itself in its own Activity", async () => {
    const entry: AuditEntry = {
      id: "1",
      at: "2026-11-16T09:46:00Z",
      action: "connection.rotated",
      actor: { type: "system", account: null },
      actingRole: "system",
      target: { type: "entra_tenant", id: synced.tenantId },
      organizationId: contoso.id,
      appRegistrationId: null,
      teamId: null,
      entraTenantId: synced.tenantId,
      details: { connection: "entra", displayName: "Contoso production" },
    };
    server.use(
      ...tenantHandlers(),
      handlers.auditActions({ groups: [] }),
      handlers.members({ members: [] }),
      handlers.orgAudit([
        {
          entries: [entry],
          nextCursor: null,
          objects: [{ type: "entra_tenant", id: synced.tenantId }],
        },
      ]),
    );
    renderApp(`${path}?tab=activity`);
    const panel = await screen.findByRole("tabpanel", { name: "Activity" });
    const row = await within(panel).findByRole("row", {
      name: /Rotated the client secret of the Entra connection of Contoso production/,
    });
    expect(within(row).queryByRole("link")).not.toBeInTheDocument();
  });

  it("filters its Activity by one of its own app registrations", async () => {
    const asked: URL[] = [];
    const searched: URL[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.auditActions({ groups: [] }),
      handlers.members({ members: [] }),
      handlers.appRegistrations(
        { appRegistrations: [payroll], nextCursor: null, total: 1 },
        (r) => {
          searched.push(new URL(r.url));
        },
      ),
      handlers.orgAudit([{ entries: [], nextCursor: null }], (url) => {
        asked.push(url);
      }),
      // The filter's chip loads the one chosen, to name it.
      handlers.appRegistration({
        appRegistration: payroll,
        note: { body: "", version: 0, updatedAt: null, updatedBy: null },
        clientSecretNotes: [],
        clientSecretCleanups: [],
        canEditNotes: false,
        claimRequests: [],
        bindings: [],
        canManageBindings: false,
        canExempt: false,
        rotationPropagationWaitSeconds: 600,
        canSeeActivity: true,
      }),
    );
    renderApp(`${path}?tab=activity`);
    const filters = await screen.findByRole("search", {
      name: "Filter the Activity of Contoso production",
    });
    await userEvent.click(within(filters).getByRole("button", { name: "More filters" }));
    await userEvent.type(
      within(filters).getByRole("combobox", { name: "App registration" }),
      "Pay",
    );
    // It searches this Entra tenant's app registrations only.
    await waitFor(() => {
      expect(searched.some((u) => u.searchParams.get("name") === "Pay")).toBe(true);
    });
    expect(
      searched.find((u) => u.searchParams.get("name") === "Pay")?.searchParams.get("entraTenantId"),
    ).toBe(synced.tenantId);
    await userEvent.click(await within(filters).findByRole("option", { name: "Payroll API" }));
    await waitFor(() => {
      expect(asked.at(-1)?.searchParams.get("appRegistrationId")).toBe(payroll.id);
    });
    expect(asked.at(-1)?.searchParams.get("entraTenantId")).toBe(synced.tenantId);
  });

  it("reloads its Activity after a test of its connection, which the audit log records", async () => {
    const asked: URL[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.auditActions({ groups: [] }),
      handlers.members({ members: [] }),
      handlers.orgAudit([{ entries: [], nextCursor: null }], (url) => {
        asked.push(url);
      }),
      handlers.testEntraConnection({
        ok: true,
        problem: null,
        message: "The connection works.",
        writeMode: "owned_only",
        grantedPermissions: [],
      }),
    );
    renderApp(`${path}?tab=activity`);
    await screen.findByRole("tabpanel", { name: "Activity" });
    await waitFor(() => {
      expect(asked).toHaveLength(1);
    });
    await userEvent.click(
      screen.getByRole("button", { name: "Test the connection to Contoso production" }),
    );
    await waitFor(() => {
      expect(asked).toHaveLength(2);
    });
  });

  it("says, on the Connection tab, that an Insufficient connection can't sync", async () => {
    const insufficient: EntraTenant = {
      ...synced,
      writeMode: {
        mode: "insufficient",
        grantedPermissions: [],
        checkedAt: synced.sync.lastErrorAt,
      },
      // As the server records it, in the usual case: a sync that lost consent
      // failed before the permission check found Insufficient, so
      // failingSince is set; a sync it stops keeps its error and counts no
      // failure.
      sync: {
        ...synced.sync,
        lastError: "Microsoft Graph refused the request (403). Grant Application.Read.All.",
        lastErrorAt: "2026-11-15T12:01:00Z",
        failingSince: "2026-11-15T11:40:00Z",
      },
    };
    server.use(...tenantHandlers(insufficient));
    renderApp(path);

    const header = await pageHeader();
    expect(within(header).getByText("Can’t sync")).toBeInTheDocument();
    expect(within(header).queryByText("Last sync failed")).not.toBeInTheDocument();
    expect(
      // It synced before: when, still.
      within(header).getByText(
        /17 app registrations · stopped: write mode Insufficient · last synced 42 s ago$/,
      ),
    ).toBeVisible();
    const panel = screen.getByRole("tabpanel", { name: "Connection" });
    expect(
      within(panel).getByText(
        "The connection can’t read every app registration. Grant it Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy, then Test the connection.",
      ),
    ).toBeVisible();
    // It isn't an alert: it was so when the page loaded.
    expect(within(panel).queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says a failing sync between the header and the tabs, whichever tab is open", async () => {
    const failing: EntraTenant = {
      ...synced,
      sync: {
        ...synced.sync,
        lastError: "Entra rejected the client secret. Check that you copied its value.",
        lastErrorAt: "2026-11-15T12:01:00Z",
        failingSince: "2026-11-15T11:40:00Z",
      },
    };
    server.use(...tenantHandlers(failing));
    renderApp(`${path}?tab=details`);

    const header = await pageHeader();
    expect(within(header).getByText("Can’t sync")).toBeInTheDocument();
    expect(within(header).getByText(/17 app registrations · failing since/)).toBeVisible();
    expect(header.querySelector("time")).toHaveAttribute("datetime", "2026-11-15T11:40:00Z");
    const notice = screen.getByText(/The last sync failed/).closest("p");
    expect(notice).toHaveTextContent("Entra rejected the client secret");
    expect(notice?.closest(".bg-danger-soft")).not.toBeNull();
    // Above the tabs, not in one, and not an alert.
    expect(screen.getByRole("tabpanel", { name: "Details" })).not.toContainElement(notice);
    expect(screen.getByRole("tablist").compareDocumentPosition(notice as Node)).toBe(
      Node.DOCUMENT_POSITION_PRECEDING,
    );
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("says on App registrations what to do while Insufficient stops its first sync", async () => {
    const stopped: EntraTenant = {
      ...synced,
      writeMode: { mode: "insufficient", grantedPermissions: [], checkedAt: null },
      sync: {
        ...synced.sync,
        lastSucceededAt: null,
        lastFullSyncAt: null,
        lagSeconds: null,
        lastError: "Microsoft Graph refused the request (403). Grant Application.Read.All.",
        lastErrorAt: "2026-11-15T12:01:00Z",
        failingSince: null,
      },
      appRegistrationCount: 0,
    };
    server.use(
      ...tenantHandlers(stopped),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    );
    renderApp(`${path}?tab=app-registrations`);
    const header = await pageHeader();
    expect(within(header).getByText(/^· stopped: write mode Insufficient$/)).toBeVisible();
    // No count on its tab, which isn't known to be 0.
    expect(screen.getByRole("tab", { name: /App registrations/ })).toHaveTextContent(
      /^App registrations$/,
    );
    const panel = screen.getByRole("tabpanel", { name: /App registrations/ });
    expect(await within(panel).findByText("Lookout can’t sync it yet")).toBeInTheDocument();
    expect(panel).toHaveTextContent(
      "Grant its Entra connection Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy, then Test the connection.",
    );
    expect(panel).not.toHaveTextContent("within a minute");
  });

  it("says a sync that failed once above the tabs, but not that it can't sync", async () => {
    const once: EntraTenant = {
      ...synced,
      sync: {
        ...synced.sync,
        lastError: "Microsoft Graph throttled the request. Lookout tries again.",
        lastErrorAt: "2026-11-15T12:01:00Z",
        failingSince: null,
      },
    };
    server.use(...tenantHandlers(once));
    renderApp(path);

    const header = await pageHeader();
    expect(within(header).queryByText("Can’t sync")).not.toBeInTheDocument();
    // A warning, as a Rotation binding's last failed rotation is.
    expect(within(header).getByText("Last sync failed").className).toMatch(/warning/);
    expect(
      within(header).getByText(/17 app registrations · synced 42 s ago · last sync failed/),
    ).toBeVisible();
    const notice = screen.getByText(/The last sync failed/).closest("p");
    expect(notice).toHaveTextContent("Microsoft Graph throttled the request");
    expect(notice?.closest(".bg-warning-soft")).not.toBeNull();
    expect(notice?.closest(".bg-danger-soft")).toBeNull();
  });

  it("says when it has never synced, and that its app registrations are on their way", async () => {
    const never: EntraTenant = {
      ...synced,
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
    server.use(
      ...tenantHandlers(never),
      handlers.appRegistrations({ appRegistrations: [], nextCursor: null, total: 0 }),
    );
    renderApp(`${path}?tab=app-registrations`);

    const header = await pageHeader();
    // No count before it has synced: none isn't known to be 0.
    expect(within(header).getByText(/^· never synced$/)).toBeVisible();
    expect(header).not.toHaveTextContent("app registrations");
    expect(within(header).getByText("Write mode not checked yet")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /App registrations/ })).toHaveTextContent(
      /^App registrations$/,
    );
    const panel = screen.getByRole("tabpanel", { name: /App registrations/ });
    expect(await within(panel).findByText("Nothing synced yet")).toBeInTheDocument();
    expect(panel).toHaveTextContent("Lookout syncs within a minute of registering.");
  });

  it("says above the tabs when Lookout can't decrypt its connection's client secret", async () => {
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
    server.use(...tenantHandlers(unreadable));
    renderApp(path);
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(
      "Lookout can’t decrypt the client secret of the Entra connection of Contoso production",
    );
    expect(alert).toHaveTextContent("lists master key version 7");
    expect(screen.getByRole("tabpanel", { name: "Connection" })).not.toContainElement(alert);
  });

  it.each([
    ["approved", "Sign-in approved", "so its people can sign in without asking an admin"],
    ["not_approved", "Not yet approved", "Need admin approval"],
    ["unknown", "Unknown", "Lookout can’t tell whether this Entra tenant has approved it"],
  ] as const)("says on Details whether it has approved sign-in: %s", async (status, pill, says) => {
    const tenant: EntraTenant = {
      ...synced,
      signInApproval: {
        status,
        checkedAt: status === "unknown" ? null : "2026-11-15T12:00:00Z",
        signInClientId: "dddddddd-4444-4444-8444-444444444444",
        adminConsentUrl,
      },
    };
    server.use(...tenantHandlers(tenant));
    renderApp(`${path}?tab=details`);
    const signIn = await screen.findByRole("region", { name: "Sign-in" });
    expect(within(signIn).getByText(pill)).toBeInTheDocument();
    expect(signIn).toHaveTextContent(
      "People from this tenant may need an admin to approve Lookout’s sign-in first.",
    );
    expect(signIn).toHaveTextContent(says);
    expect(within(signIn).getByRole("link", { name: adminConsentUrl })).toBeInTheDocument();
    if (status === "unknown")
      expect(within(signIn).getByText("Not checked yet")).toBeInTheDocument();
  });

  it("says when there's no such Entra tenant", async () => {
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [] }),
      handlers.entraTenantError(404, "not_found", "No such Entra tenant in this Organization."),
    );
    renderApp(path);
    expect(
      await screen.findByRole("heading", { name: "Entra tenant not found", level: 1 }),
    ).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("No such Entra tenant");
  });

  it("is for Organization admins only, and asks the API for nothing of it", async () => {
    const asked = vi.fn();
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(fabrikam),
      handlers.entraTenants({ entraTenants: [synced] }),
      handlers.entraTenant(synced, asked),
    );
    renderApp(`/o/fabrikam/entra-tenants/${synced.tenantId}`);
    expect(await screen.findByText(/^Only Organization admins can see/)).toBeInTheDocument();
    expect(screen.queryByRole("tablist")).not.toBeInTheDocument();
    expect(asked).not.toHaveBeenCalled();
  });

  it("says on the Access card that a delta tenant syncs by delta query, and how often", async () => {
    server.use(...tenantHandlers());
    renderApp(path);
    const access = await screen.findByRole("region", { name: "Access" });
    const sync = within(access).getByText("Sync").nextElementSibling;
    expect(sync).toHaveTextContent(/^Delta query, every 60 seconds$/);
  });

  it("says on the Access card that a list sync tenant has no delta queries, since when, and how to undo it", async () => {
    const listed: EntraTenant = {
      ...synced,
      sync: {
        ...synced.sync,
        mode: "list",
        intervalSeconds: 600,
        modeChangedAt: "2026-11-14T08:30:00Z",
      },
    };
    server.use(...tenantHandlers(listed));
    renderApp(path);
    const access = await screen.findByRole("region", { name: "Access" });
    const sync = within(access).getByText("Sync").nextElementSibling;
    // The interval it really gets: the Organization's list sync interval.
    expect(sync).toHaveTextContent("List sync, every 10 minutes");
    expect(sync).toHaveTextContent(
      "This Entra tenant has no delta queries, so Lookout reads every app registration each time.",
    );
    expect(sync).toHaveTextContent(/Switched to list sync .*2026/);
    expect(sync).toHaveTextContent("Test the connection, or save it, to try a delta query again.");
    expect(document.body).not.toHaveTextContent(/B2C/);
  });

  it("tests a list sync tenant's connection, and says it switched back to delta query", async () => {
    const listed: EntraTenant = {
      ...synced,
      sync: {
        ...synced.sync,
        mode: "list",
        intervalSeconds: 300,
        modeChangedAt: "2026-11-14T08:30:00Z",
      },
    };
    let tested = false;
    server.use(
      handlers.getMe(testMeWithOrgs),
      handlers.getOrganization(contoso),
      handlers.entraTenants({ entraTenants: [listed] }),
      // Once tested, it reloads as a delta tenant.
      http.get(`/api/v1/orgs/contoso/entra-tenants/${synced.tenantId}`, () =>
        HttpResponse.json(tested ? synced : listed),
      ),
      http.post(`/api/v1/orgs/contoso/entra-tenants/${synced.tenantId}/test`, () => {
        tested = true;
        return HttpResponse.json({
          ok: true,
          problem: null,
          message:
            "The connection works. Microsoft Graph accepted a delta query, so Lookout switched this Entra tenant back to delta query.",
          writeMode: "owned_only",
          grantedPermissions: ["Application.Read.All", "Application.ReadWrite.OwnedBy"],
        });
      }),
    );
    renderApp(path);
    const access = await screen.findByRole("region", { name: "Access" });
    expect(within(access).getByText("Sync").nextElementSibling).toHaveTextContent(
      "List sync, every 5 minutes",
    );
    await userEvent.click(
      screen.getByRole("button", { name: "Test the connection to Contoso production" }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent(
      "switched this Entra tenant back to delta query",
    );
    await waitFor(() => {
      expect(within(access).getByText("Sync").nextElementSibling).toHaveTextContent(
        /^Delta query, every 60 seconds$/,
      );
    });
  });

  it("tests its connection from the header, and says what it found", async () => {
    server.use(
      ...tenantHandlers(),
      handlers.testEntraConnection({
        ok: false,
        problem: "consent_missing",
        message: "Grant Application.ReadWrite.All, with admin consent.",
        writeMode: "insufficient",
        grantedPermissions: [],
      }),
    );
    renderApp(path);
    await userEvent.click(
      await screen.findByRole("button", { name: "Test the connection to Contoso production" }),
    );
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Connection failed. Grant Application.ReadWrite.All",
    );
  });

  it("edits it in a dialog", async () => {
    const sent: unknown[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.updateEntraTenant({ ...synced, displayName: "Contoso prod" }, (request) => {
        void request
          .clone()
          .json()
          .then((body: unknown) => {
            sent.push(body);
          });
      }),
    );
    renderApp(path);
    await userEvent.click(await screen.findByRole("button", { name: "Edit Contoso production" }));
    const form = screen.getByRole("form", { name: "Edit Contoso production" });
    await userEvent.clear(within(form).getByLabelText("Display name"));
    await userEvent.type(within(form).getByLabelText("Display name"), "Contoso prod");
    await userEvent.click(within(form).getByRole("button", { name: "Save" }));
    await waitFor(() => {
      expect(sent).toEqual([{ displayName: "Contoso prod", usersMaySignIn: true }]);
    });
  });

  it("copies the admin-consent link from the header's menu", async () => {
    const writeText = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
    server.use(...tenantHandlers());
    renderApp(path);
    await userEvent.click(
      await screen.findByRole("button", { name: "More actions for Contoso production" }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Copy the admin-consent link" }));
    expect(writeText).toHaveBeenCalledWith(adminConsentUrl);
    expect(await screen.findByText("Copied the admin-consent link.")).toBeInTheDocument();
  });

  it("turns self-rotation off from the Connection tab", async () => {
    const sent: unknown[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.setEntraSelfRotation(selfRotation({ enabled: false, status: "disabled" }), (r) => {
        void r
          .clone()
          .json()
          .then((body: unknown) => {
            sent.push(body);
          });
      }),
    );
    renderApp(path);
    await userEvent.click(
      await screen.findByRole("button", {
        name: "Turn off self-rotation of the Entra connection of Contoso production",
      }),
    );
    // It asks first.
    const dialog = screen.getByRole("dialog", { name: "Turn off self-rotation?" });
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Turn off self-rotation" }));
    await waitFor(() => {
      expect(sent).toEqual([{ enabled: false }]);
    });
  });

  it("removes it once its name is typed, and goes back to Entra tenants", async () => {
    const removed: (string | null)[] = [];
    server.use(
      ...tenantHandlers(),
      handlers.removeEntraTenant((request) => {
        removed.push(new URL(request.url).searchParams.get("confirm"));
      }),
    );
    const { queryClient } = renderApp(path);
    // What the audit log holds, as its Activity tab loaded it.
    queryClient.setQueryData(["orgs", "contoso", "audit", { entraTenantId: synced.tenantId }], {
      pages: [{ entries: [], nextCursor: null, objects: [] }],
      pageParams: [""],
    });
    await userEvent.click(await screen.findByRole("button", { name: "Remove Contoso production" }));
    const form = screen.getByRole("form", { name: "Remove Contoso production" });
    expect(within(form).getByText(/17 app registrations/)).toBeInTheDocument();
    const confirm = within(form).getByRole("button", { name: "Remove Entra tenant" });
    expect(confirm).toBeDisabled();
    // The list it goes back to no longer has it, though the API is slow to say so.
    server.use(handlers.entraTenantsAfter(2_000, { entraTenants: [] }));
    await userEvent.type(within(form).getByRole("textbox"), "Contoso production");
    await userEvent.click(confirm);
    await waitFor(() => {
      expect(window.location.pathname).toBe("/o/contoso/entra-tenants");
    });
    expect(removed).toEqual(["Contoso production"]);
    expect(await screen.findByText("No Entra tenants yet")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Contoso production" })).not.toBeInTheDocument();
    // The audit log records the removal: what it held is out of date.
    const audit = queryClient.getQueryCache().findAll({ queryKey: ["orgs", "contoso", "audit"] });
    expect(audit.length).toBeGreaterThan(0);
    expect(audit.every((q) => q.state.isInvalidated)).toBe(true);
    // Focus goes to the list's title, as what opened the dialog has gone.
    await waitFor(() => {
      expect(screen.getByRole("heading", { name: "Entra tenants", level: 1 })).toHaveFocus();
    });
  });
});
