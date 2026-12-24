import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, delay, http } from "msw";
import { beforeEach, describe, expect, it } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  EntraTenant,
  SelfRotation,
} from "../../api/client";
import { CSRF_HEADER } from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { id, writer } from "../../test/keyVaultConnections";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso",
  usersMaySignIn: false,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-01T00:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "owned_only",
    grantedPermissions: ["Application.Read.All", "Application.ReadWrite.OwnedBy"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "not_set", maxLifetime: null, days: null },
  sync: {
    inProgress: false,
    lastStartedAt: "2026-11-15T12:00:00Z",
    lastFinishedAt: "2026-11-15T12:00:02Z",
    lastSucceededAt: "2026-11-15T12:00:02Z",
    lastFullSyncAt: "2026-11-15T02:00:05Z",
    lastError: null,
    lastErrorAt: null,
    failingSince: null,
    lagSeconds: 5,
    mode: "delta",
    intervalSeconds: 60,
    modeChangedAt: null,
  },
  selfRotation: selfRotation({
    lastRotatedAt: "2026-11-10T00:00:00Z",
    supersededClientSecrets: [
      { keyId: "6d6d6d6d-0000-4000-8000-000000000001", expiresAt: "2026-12-01T00:00:00Z" },
    ],
  }),
  appRegistrationCount: 3,
  createdAt: "2026-11-01T00:00:00Z",
};

const notOwner =
  "The Entra connection is Owned-only, and isn't an Entra owner of the Entra connection's own app registration. Add it as an owner.";

const connectionApp: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: tenant.tenantId,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: tenant.connection.clientId,
  displayName: "Lookout Entra connection",
  createdInEntraAt: null,
  ownerObjectIds: [],
  isEntraConnection: true,
  isMailConnection: false,
  isKeyVaultConnection: false,
  selfRotation: selfRotation({ status: "blocked", problem: notOwner }),
  lookoutIsOwner: false,
  writeAccess: false,
  teamId: null,
  teamName: null,
  claimedAt: null,
  // Its self-rotation is on.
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
  nextExpiryAt: "2027-05-01T00:00:00Z",
  clientSecrets: [],
  certificates: [],
};

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: connectionApp,
    note: { body: "", version: 0, updatedAt: null, updatedBy: null },
    clientSecretNotes: [],
    canEditNotes: true,
    claimRequests: [],
    bindings: [],
    // Even if the API said so, a connection's app registration gets no
    // binding UI.
    canManageBindings: true,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: false,
    pendingTransfer: null,
    ...over,
  };
}

function useOrg() {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
  );
}

describe("self-rotation", () => {
  it("shows Organization admins a Key Vault connection's on its app registration", async () => {
    useOrg();
    const kvConnectionId = "bbbbbbbb-0000-4000-8000-000000000001";
    server.use(
      handlers.keyVaultConnections({
        connections: [
          // Another one of the same app registration, in another Entra tenant.
          writer({
            id: "bbbbbbbb-0000-4000-8000-000000000009",
            tenantId: "bbbbbbbb-0000-4000-8000-000000000099",
            clientId: connectionApp.appId,
          }),
          writer({
            id: kvConnectionId,
            tenantId: connectionApp.entraTenantId,
            clientId: connectionApp.appId,
          }),
        ],
        entraConnections: [],
      }),
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...connectionApp,
            isEntraConnection: false,
            isKeyVaultConnection: true,
            selfRotation: selfRotation({ status: "blocked", problem: "Add it as an owner." }),
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${connectionApp.id}`);
    const group = await screen.findByRole("group", {
      name: "Self-rotation of the Key Vault connection",
    });
    expect(group).toHaveTextContent("Add it as an owner.");
    // It's turned on and off with the connection.
    expect(within(group).queryByRole("button")).not.toBeInTheDocument();
    // It's managed on its Key Vault connection's page, which it links to.
    expect(await screen.findByText(/manage it on its/)).toBeInTheDocument();
    expect(
      await screen.findByRole("link", { name: "Key Vault connection’s page" }),
    ).toHaveAttribute("href", `/o/contoso/key-vaults/connections/${kvConnectionId}`);
  });

  it("says nothing of where to manage a Key Vault connection's until it knows which", async () => {
    useOrg();
    server.use(
      http.get("*/api/v1/orgs/:orgSlug/key-vault-connections", async () => {
        await delay("infinite");
        return HttpResponse.json({});
      }),
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...connectionApp,
            isEntraConnection: false,
            isKeyVaultConnection: true,
            selfRotation: selfRotation(),
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${connectionApp.id}`);
    await screen.findByRole("group", { name: "Self-rotation of the Key Vault connection" });
    expect(screen.queryByText(/manage it on/)).toBeNull();
    expect(screen.queryByRole("link", { name: "Connections" })).toBeNull();
  });

  it("shows an Entra connection's self-rotation, and lets an admin turn it off", async () => {
    const sent: { csrf: string | null; body: unknown; tenantId: string | undefined }[] = [];
    useOrg();
    server.use(
      handlers.entraTenant(tenant),
      handlers.setEntraSelfRotation(
        selfRotation({ enabled: false, status: "disabled" }),
        (request, params) => {
          void request
            .clone()
            .json()
            .then((body: unknown) => {
              sent.push({
                csrf: request.headers.get(CSRF_HEADER),
                body,
                tenantId: params.tenantId,
              });
            });
        },
      ),
    );
    // On its Entra tenant's page, which is the Entra connection's.
    renderApp(`/o/contoso/entra-tenants/${tenant.tenantId}`);

    const section = await screen.findByRole("group", {
      name: "Self-rotation of the Entra connection of Contoso",
    });
    expect(within(section).getByText("On", { exact: true })).toBeInTheDocument();
    expect(within(section).getByText("6d6d6d6d-0000-4000-8000-000000000001")).toBeInTheDocument();
    expect(within(section).queryByRole("alert")).not.toBeInTheDocument();
    await userEvent.click(
      within(section).getByRole("button", {
        name: "Turn off self-rotation of the Entra connection of Contoso",
      }),
    );
    // It asks first.
    const dialog = screen.getByRole("dialog", { name: "Turn off self-rotation?" });
    expect(sent).toEqual([]);
    await userEvent.click(within(dialog).getByRole("button", { name: "Turn off self-rotation" }));
    await waitFor(() => {
      expect(sent).toEqual([
        { csrf: testMeWithOrgs.csrfToken, body: { enabled: false }, tenantId: tenant.tenantId },
      ]);
    });
  });

  it("shows the Mail connection's self-rotation and why it can't rotate", async () => {
    useOrg();
    server.use(
      handlers.mailConnection({
        tenantId: tenant.tenantId,
        clientId: "22222222-2222-4222-8222-222222222222",
        senderMailbox: "lookout@contoso.example",
        clientSecretSetAt: "2026-11-15T12:00:00Z",
        clientSecretUnreadable: null,
        updatedAt: "2026-11-15T12:00:00Z",
        updatedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
        selfRotation: selfRotation({
          status: "rotation_failing",
          lastError: "Entra didn't issue a token with the new client secret.",
          consecutiveFailures: 5,
        }),
      }),
      handlers.deliveries({ deliveries: [] }),
    );
    renderApp("/o/contoso/email");

    const section = await screen.findByRole("group", {
      name: "Self-rotation of the Mail connection",
    });
    expect(within(section).getByText("Failing", { exact: true })).toBeInTheDocument();
    expect(within(section).getByRole("alert")).toHaveTextContent(
      "The last self-rotation failed (5 in a row): Entra didn't issue a token",
    );
    expect(
      within(section).getByRole("button", {
        name: "Turn off self-rotation of the Mail connection",
      }),
    ).toBeInTheDocument();
  });

  it("shows a connection app registration's self-rotation in the master list", async () => {
    useOrg();
    server.use(
      handlers.appRegistrations({ appRegistrations: [connectionApp], nextCursor: null, total: 1 }),
    );
    renderApp("/o/contoso/app-registrations");

    const row = (await screen.findByRole("link", { name: "Lookout Entra connection" })).closest(
      "tr",
    );
    if (!row) throw new Error("the connection app registration has no row");
    expect(within(row).getByText("Self-rotation: Can’t rotate")).toBeInTheDocument();
    // It's a Lookout connection, managed by its self-rotation: the less
    // severe pills are behind "+2".
    expect(
      within(row).getByRole("button", { name: "2 more: Lookout connection, Managed" }),
    ).toHaveTextContent("+2");
    expect(within(row).queryByText("Lookout connection")).toBeNull();
    expect(within(row).getByText("Can’t be claimed")).toBeInTheDocument();
    expect(within(row).queryByText(/^(Managed|Unmanaged)$/)).toBeNull();
    // The row stays one line: the summary is in its expanded details, and
    // doesn't repeat the self-rotation status.
    expect(within(row).queryByText(/needs attention/)).toBeNull();
    await userEvent.click(
      within(row).getByRole("button", {
        name: "Show the client secrets of Lookout Entra connection",
      }),
    );
    const details = row.nextElementSibling;
    if (!(details instanceof HTMLElement)) throw new Error("the row didn't expand");
    expect(within(details).getByText(/needs attention/)).toBeInTheDocument();
    expect(within(details).getByText(/^Entra connection/)).not.toHaveTextContent(/self-rotation/i);
  });

  it.each([
    {
      managed: true,
      management: "managed" as const,
      status: "scheduled" as const,
      shown: "Managed",
      not: "Unmanaged",
    },
    {
      managed: false,
      management: "unmanaged" as const,
      status: "disabled" as const,
      shown: "Unmanaged",
      not: "Managed",
    },
  ])(
    "shows a connection app registration as $shown while its self-rotation is $status",
    async ({ managed, management, status, shown, not }) => {
      useOrg();
      server.use(
        handlers.appRegistration(
          detail({
            appRegistration: {
              ...connectionApp,
              managed,
              management,
              selfRotation: selfRotation({ status }),
            },
          }),
        ),
      );
      renderApp(`/o/contoso/app-registrations/${connectionApp.id}`);
      expect(await screen.findByText("Lookout connection")).toBeInTheDocument();
      expect(screen.getByText(shown)).toBeInTheDocument();
      expect(screen.queryByText(not)).toBeNull();
    },
  );

  it("badges the connection's own client secret as self-rotated, not unmanaged", async () => {
    useOrg();
    const secret = (keyId: string, displayName: string) => ({
      id: keyId.replace("5e5e5e5e", "5f5f5f5f"),
      keyId,
      displayName,
      hint: "abc",
      startAt: null,
      endAt: "2027-05-01T00:00:00Z",
      cleanupAt: null,
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    });
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...connectionApp,
            selfRotation: selfRotation(),
            clientSecrets: [
              secret("5e5e5e5e-0000-4000-8000-000000000001", "the connection’s own"),
              secret("5e5e5e5e-0000-4000-8000-000000000002", "added by hand"),
            ],
          },
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${connectionApp.id}?tab=client-secrets`);
    const own = (await screen.findByText("the connection’s own")).closest("tr");
    if (!own) throw new Error("no row for the connection's client secret");
    expect(within(own).getByText("Self-rotated")).toBeInTheDocument();
    const other = screen.getByText("added by hand").closest("tr");
    if (!other) throw new Error("no row for the other client secret");
    expect(within(other).getByText("Unmanaged")).toBeInTheDocument();
  });

  it("says who manages a connection's, with no card for what isn't known of it", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({ appRegistration: { ...connectionApp, selfRotation: null } }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${connectionApp.id}`);
    const manage = await screen.findByText(
      "Organization admins manage it on the Entra tenants page.",
    );
    expect(manage).toBeVisible();
    expect(manage.closest("section")).toBeNull();
    expect(screen.getByText(/keeps it encrypted/)).toBeVisible();
  });

  it("never offers a Rotation binding on a connection's app registration", async () => {
    useOrg();
    server.use(handlers.appRegistration(detail()));
    renderApp(`/o/contoso/app-registrations/${connectionApp.id}`);

    // Its first tab, in place of Rotation bindings.
    expect(
      (await screen.findAllByRole("tab")).map((t) => t.getAttribute("aria-label") ?? t.textContent),
    ).toEqual(["Client secret rotation", "Client secrets, 0", "Certificates, 0", "Details"]);
    expect(screen.getByRole("tab", { name: "Client secret rotation" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    expect(screen.getByText(notOwner)).toBeVisible();
    expect(
      screen.getByText(
        "Lookout rotates its client secret itself and keeps it encrypted, so it can’t be bound to a Key Vault.",
      ),
    ).toBeVisible();
    expect(
      screen.getByText("Organization admins manage it on the Entra tenants page."),
    ).toBeVisible();
    expect(screen.queryByRole("tab", { name: /^Rotation bindings/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();
    expect(screen.queryByRole("button", { name: /app registration default/ })).toBeNull();
    // Only Organization admins on the connection's page turn it off.
    expect(screen.queryByRole("button", { name: /self-rotation/ })).toBeNull();
  });
});

// Turning self-rotation on or off is an action, not a setting: on each of the
// three pages it's on, it asks first in a dialog, and sends nothing until
// its verb is pressed (#388, D11).
interface Place {
  /** The page, for the tests' names. */
  page: string;
  path: string;
  /** How its trigger and group name the connection. */
  label: string;
  /** What the dialog says of when Lookout can rotate it, if anything. */
  when: string;
  /** The PUT that turns it on or off. */
  put: string;
  /** Answers the page's GETs, with the connection's self-rotation as given. */
  use: (sr: SelfRotation) => void;
}

const places: Place[] = [
  {
    page: "the Mail connection",
    path: "/o/contoso/email",
    label: "the Mail connection",
    when: "when the Entra connection of its Entra tenant can, ",
    put: "*/api/v1/orgs/:orgSlug/mail-connection/self-rotation",
    use: (sr) => {
      server.use(
        handlers.mailConnection({
          tenantId: tenant.tenantId,
          clientId: "22222222-2222-4222-8222-222222222222",
          senderMailbox: "lookout@contoso.example",
          clientSecretSetAt: "2026-11-15T12:00:00Z",
          clientSecretUnreadable: null,
          updatedAt: "2026-11-15T12:00:00Z",
          updatedBy: { id: testMeWithOrgs.account.id, displayName: "Avery Operator" },
          selfRotation: sr,
        }),
        handlers.deliveries({ deliveries: [] }),
      );
    },
  },
  {
    page: "an Entra tenant",
    path: `/o/contoso/entra-tenants/${tenant.tenantId}`,
    label: "the Entra connection of Contoso",
    // It rotates its own client secret.
    when: "",
    put: "*/api/v1/orgs/:orgSlug/entra-tenants/:tenantId/self-rotation",
    use: (sr) => {
      server.use(handlers.entraTenant({ ...tenant, selfRotation: sr }));
    },
  },
  {
    page: "a Key Vault connection",
    path: `/o/contoso/key-vaults/connections/${id(1)}`,
    label: "the Key Vault connection Vault writer",
    when: "when the Entra connection of its Entra tenant can, ",
    put: "*/api/v1/orgs/:orgSlug/key-vault-connections/:connectionId/self-rotation",
    use: (sr) => {
      const c = writer({ selfRotation: sr });
      server.use(
        handlers.keyVaultConnection(c),
        handlers.keyVaultConnections({ connections: [c], entraConnections: [] }),
        handlers.registeredVaults([]),
      );
    },
  },
];

const on = selfRotation();
const off = selfRotation({ enabled: false, status: "disabled" });

/**
 * Opens place with self-rotation on or off, recording each PUT's body. The
 * PUT answers with what fail says, or else 200, after a short wait, so a
 * second press of the verb would land while the first is out.
 */
function openPlace(place: Place, enabled: boolean, fail?: string, sr?: SelfRotation) {
  const sent: unknown[] = [];
  place.use(sr ?? (enabled ? on : off));
  server.use(
    http.put(place.put, async ({ request }) => {
      sent.push(await request.json());
      await delay(50);
      if (fail !== undefined) {
        return HttpResponse.json({ code: "conflict", message: fail }, { status: 409 });
      }
      return HttpResponse.json(enabled ? off : on);
    }),
  );
  renderApp(place.path);
  return sent;
}

const trigger = async (place: Place, verb: "on" | "off") =>
  await screen.findByRole("button", { name: `Turn ${verb} self-rotation of ${place.label}` });

/** Long enough for a request that was sent to have arrived. */
const settle = () => new Promise((resolve) => setTimeout(resolve, 200));

describe.each(places)("self-rotation on $page", (place) => {
  beforeEach(() => {
    useOrg();
  });

  it("asks before turning it off, and Cancel or Escape sends nothing", async () => {
    const sent = openPlace(place, true);
    const button = await trigger(place, "off");

    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", { name: "Turn off self-rotation?" });
    expect(dialog).toHaveAccessibleDescription(
      `Lookout will stop replacing the client secret of ${place.label}, and email Organization admins Expiry warnings before it expires instead. Turn it back on here at any time.`,
    );
    // The way out says what stays.
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep self-rotation on" }));
    expect(dialog).not.toBeInTheDocument();
    expect(button).toHaveFocus();

    await userEvent.click(button);
    expect(screen.getByRole("dialog", { name: "Turn off self-rotation?" })).toBeInTheDocument();
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(button).toHaveFocus();

    await settle();
    expect(sent).toEqual([]);
    expect(button).toHaveAccessibleName(`Turn off self-rotation of ${place.label}`);
  });

  it("asks before turning it on, and Cancel sends nothing", async () => {
    const sent = openPlace(place, false);
    const button = await trigger(place, "on");

    await userEvent.click(button);
    const dialog = screen.getByRole("dialog", { name: "Turn on self-rotation?" });
    expect(dialog).toHaveAccessibleDescription(
      `Lookout itself will replace the client secret of ${place.label} before it expires, ${place.when}and remove the old one once it expires. Turn it off here at any time.`,
    );
    // With no problem, it has nothing more to say: no callout, empty or not.
    expect(within(dialog).queryByRole("alert")).toBeNull();
    expect(dialog.querySelector("svg.lucide-triangle-alert")).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    expect(dialog).not.toBeInTheDocument();
    expect(button).toHaveFocus();
    await settle();
    expect(sent).toEqual([]);
  });

  it("says what stops Lookout rotating it, as the dialog opens", async () => {
    const problem = "Add the Entra connection as an owner of this app registration.";
    openPlace(
      place,
      false,
      undefined,
      selfRotation({ enabled: false, status: "disabled", problem }),
    );
    await userEvent.click(await trigger(place, "on"));
    const dialog = screen.getByRole("dialog", { name: "Turn on self-rotation?" });
    // In a warning callout, with its icon.
    expect(within(dialog).getByText(problem)).toBeInTheDocument();
    expect(dialog.querySelector("svg.lucide-triangle-alert")).not.toBeNull();
  });

  it.each([
    { from: true, verb: "off", then: "on" },
    { from: false, verb: "on", then: "off" },
  ] as const)(
    "turns it $verb with one request once it's confirmed",
    async ({ from, verb, then }) => {
      const sent = openPlace(place, from);
      await userEvent.click(await trigger(place, verb));
      const dialog = screen.getByRole("dialog", { name: `Turn ${verb} self-rotation?` });
      expect(sent).toEqual([]);
      // What the page reloads once it's done.
      place.use(from ? off : on);
      // A second press, while the first is out, sends nothing more.
      await userEvent.dblClick(
        within(dialog).getByRole("button", { name: `Turn ${verb} self-rotation` }),
      );
      await waitFor(() => {
        expect(dialog).not.toBeInTheDocument();
      });
      // Focus goes back to the button, which now does the opposite.
      const button = await trigger(place, then);
      expect(button).toHaveFocus();
      await settle();
      expect(sent).toEqual([{ enabled: !from }]);
    },
  );

  it("shows a failure in the dialog, which stays open", async () => {
    const sent = openPlace(
      place,
      true,
      "Lookout couldn't turn off self-rotation. Try again in a minute.",
    );
    await userEvent.click(await trigger(place, "off"));
    const dialog = screen.getByRole("dialog", { name: "Turn off self-rotation?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Turn off self-rotation" }));
    // Escape while it's being sent leaves the dialog, to say how it ends.
    await userEvent.keyboard("{Escape}");
    expect(dialog).toBeInTheDocument();
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Lookout couldn't turn off self-rotation. Try again in a minute.",
    );
    expect(dialog).toBeInTheDocument();
    expect(sent).toEqual([{ enabled: false }]);
    // Closed and opened again, it starts without the old error.
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep self-rotation on" }));
    await userEvent.click(await trigger(place, "off"));
    expect(
      within(screen.getByRole("dialog", { name: "Turn off self-rotation?" })).queryByRole("alert"),
    ).toBeNull();
    await settle();
    expect(sent).toEqual([{ enabled: false }]);
  });
});
