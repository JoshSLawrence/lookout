import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  ClientSecret,
  EntraTenant,
} from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, selfRotation, testMeWithOrgs } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

// Cleaning up an app registration's Expired client secrets from its Client
// secrets tab (#400, slice 1 of docs/design/proposals/bulk-actions.md):
// Clean up on each expired, unmanaged row, Clean up expired… in the header
// for two or more, one dialog, and a line where Lookout can't.

const minutes = (n: number) => new Date(Date.now() + n * 60_000).toISOString();
const days = (n: number) => minutes(n * 24 * 60);
const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso",
  usersMaySignIn: true,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-01T00:00:00Z",
    clientSecretUnreadable: null,
  },
  writeMode: {
    mode: "tenant_wide",
    grantedPermissions: ["Application.ReadWrite.All"],
    checkedAt: "2026-11-15T12:00:00Z",
  },
  passwordLifetime: { status: "set", maxLifetime: "P365D", days: 365 },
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
  appRegistrationCount: 1,
  createdAt: "2026-11-01T00:00:00Z",
};

let n = 0;
function secret(
  displayName: string | null,
  endAt: string | null,
  over: Partial<ClientSecret> = {},
): ClientSecret {
  n++;
  const i = String(n).padStart(2, "0");
  return {
    id: `5c5c5c5c-0000-4000-8000-0000000000${i}`,
    keyId: `6d6d6d6d-0000-4000-8000-0000000000${i}`,
    displayName,
    hint: `h${i}`,
    startAt: null,
    endAt,
    managed: false,
    superseded: false,
    orphaned: false,
    exemption: null,
    ...over,
  };
}

const legacy = secret("legacy-deploy-2024", days(-200));
const ciRunner = secret("ci-runner", days(-1));
const unnamed = secret(null, days(-3));
const exempt = secret("vendor-portal", days(-10), {
  exemption: {
    reason: "The vendor rotates it by hand.",
    expiryWarnings: true,
    setBy: { id: "b1b1b1b1-0000-4000-8000-000000000001", displayName: "Blake Member" },
    setAt: "2026-11-12T15:31:00Z",
    inherited: false,
  },
});
const working = secret("working", days(30));
const recent = secret("just-now", minutes(-1));
const orphaned = secret("Lookout: orphan", days(-5), { orphaned: true });
const superseded = secret("Lookout: superseded", days(-5), { managed: true, superseded: true });

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: tenant.tenantId,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "billing-api",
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
  management: "partially_managed",
  unmanagedClientSecrets: 1,
  exemptClientSecrets: 1,
  exemption: null,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 8,
  rotationBindings: { total: 0, needingAttention: 0, rotating: 0 },
  nextExpiryAt: working.endAt,
  clientSecrets: [legacy, ciRunner, unnamed, exempt, working, recent, orphaned, superseded],
  certificates: [],
};

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: app,
    note: emptyNote,
    clientSecretNotes: [],
    clientSecretCleanups: [],
    canEditNotes: true,
    claimRequests: [],
    bindings: [],
    canManageBindings: true,
    canExempt: false,
    rotationPropagationWaitSeconds: 600,
    canSeeActivity: false,
    ...over,
  };
}

async function show(over: Partial<AppRegistrationDetail> = {}, entraTenant: EntraTenant = tenant) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [entraTenant] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults([]),
    handlers.appRegistration(detail(over)),
  );
  renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
  return screen.findByRole("table", { name: "Client secrets of billing-api" });
}

function rowOf(table: HTMLElement, s: ClientSecret): HTMLElement {
  const found = within(table)
    .getAllByRole("row")
    .find((r) => r.textContent.includes(s.keyId));
  if (!found) throw new Error(`no row for ${s.keyId}`);
  return found;
}

const header = () => {
  const found = screen.getByRole("heading", { level: 1 }).closest("header");
  if (!found) throw new Error("no page header");
  return within(found);
};
const panel = () => screen.getByRole("tabpanel", { name: /^Client secrets/ });

describe("cleaning up expired client secrets", () => {
  it("offers Clean up on each expired, unmanaged row, and nowhere else", async () => {
    const table = await show();
    for (const [s, name] of [
      [legacy, "legacy-deploy-2024"],
      [ciRunner, "ci-runner"],
      [unnamed, "Unnamed client secret"],
    ] as const) {
      expect(
        within(rowOf(table, s)).getByRole("button", {
          name: `Clean up the expired client secret ${name}`,
        }),
      ).toBeInTheDocument();
    }
    // Exempt, still working, expired a minute ago, orphaned, superseded.
    for (const s of [exempt, working, recent, orphaned, superseded]) {
      expect(within(rowOf(table, s)).queryByRole("button", { name: /^Clean up/ })).toBeNull();
    }
  });

  it("puts Clean up expired… in the header, before the page's own actions, for two or more", async () => {
    await show();
    const buttons = header().getAllByRole("button");
    const at = buttons.findIndex((b) => b.textContent === "Clean up expired…");
    expect(at).toBeGreaterThanOrEqual(0);
    const release = buttons.findIndex((b) => b.textContent === "Release");
    expect(release).toBeGreaterThan(at);
    // Only while its tab is open.
    await userEvent.click(screen.getByRole("tab", { name: /^Certificates/ }));
    expect(header().queryByRole("button", { name: "Clean up expired…" })).toBeNull();
  });

  it("has only the row's Clean up for one", async () => {
    const table = await show({
      appRegistration: { ...app, clientSecrets: [legacy, working, exempt] },
    });
    expect(header().queryByRole("button", { name: "Clean up expired…" })).toBeNull();
    expect(
      within(rowOf(table, legacy)).getByRole("button", { name: /^Clean up the expired/ }),
    ).toBeInTheDocument();
  });

  it("lists them in a dialog, counts the exempt one, and queues them", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.cleanUpExpiredClientSecrets(
        { queued: [legacy.keyId, ciRunner.keyId, unnamed.keyId], skipped: [], skippedSummary: "" },
        (req) => {
          void req
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    await show();
    await userEvent.click(header().getByRole("button", { name: "Clean up expired…" }));
    const dialog = screen.getByRole("dialog", {
      name: /Clean up expired client secrets billing-api/,
    });
    expect(dialog).toHaveTextContent(
      "Lookout deletes these 3 from billing-api in Entra. None of them can sign in any more, so nothing that works today stops working. This can’t be undone.",
    );
    const listed = within(dialog).getByRole("table", {
      name: "The expired client secrets to delete",
    });
    expect(within(listed).getAllByRole("row")).toHaveLength(4);
    expect(listed).toHaveTextContent("legacy-deploy-2024");
    expect(listed).toHaveTextContent("Unnamed client secret");
    expect(listed).not.toHaveTextContent("vendor-portal");
    expect(dialog).toHaveTextContent("1 more has expired and is exempt, so it stays.");
    // Nothing typed, and Enter doesn't delete: Cancel has focus.
    expect(within(dialog).queryByRole("textbox")).toBeNull();
    expect(within(dialog).getByRole("button", { name: "Cancel" })).toHaveFocus();
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete 3 client secrets" }));
    await waitFor(() => {
      expect(within(panel()).getAllByRole("status")[0]).toHaveTextContent(
        "Lookout is deleting 3 expired client secrets from Entra. Reload the app registration in a minute to see how it went.",
      );
    });
    expect(sent).toEqual([{ keyIds: [legacy.keyId, ciRunner.keyId, unnamed.keyId] }]);
  });

  it("deletes one from its row", async () => {
    const sent: unknown[] = [];
    server.use(
      handlers.cleanUpExpiredClientSecrets(
        { queued: [ciRunner.keyId], skipped: [], skippedSummary: "" },
        (req) => {
          void req
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    const table = await show();
    await userEvent.click(
      within(rowOf(table, ciRunner)).getByRole("button", {
        name: "Clean up the expired client secret ci-runner",
      }),
    );
    const dialog = screen.getByRole("dialog", {
      name: /Clean up the expired client secret billing-api/,
    });
    expect(dialog).toHaveTextContent("Lookout deletes it from billing-api in Entra.");
    expect(within(dialog).getAllByRole("row")).toHaveLength(2);
    expect(dialog).not.toHaveTextContent("exempt");
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete from Entra" }));
    await waitFor(() => {
      expect(within(panel()).getAllByRole("status")[0]).toHaveTextContent(
        "Lookout is deleting ci-runner from Entra. Reload the app registration in a minute to see how it went.",
      );
    });
    expect(sent).toEqual([{ keyIds: [ciRunner.keyId] }]);
  });

  it("says why the others were left, in the server's words", async () => {
    server.use(
      handlers.cleanUpExpiredClientSecrets({
        queued: [ciRunner.keyId],
        skipped: [
          { keyId: legacy.keyId, reason: "exempt", message: "It's exempt, so it stays." },
          { keyId: unnamed.keyId, reason: "exempt", message: "It's exempt, so it stays." },
        ],
        skippedSummary: "Of the others, 2 are exempt: remove their exemptions, then ask again.",
      }),
    );
    const table = await show();
    await userEvent.click(
      within(rowOf(table, ciRunner)).getByRole("button", {
        name: "Clean up the expired client secret ci-runner",
      }),
    );
    await userEvent.click(screen.getByRole("button", { name: "Delete from Entra" }));
    await waitFor(() => {
      expect(within(panel()).getAllByRole("status")[0]).toHaveTextContent(
        "Lookout is deleting ci-runner from Entra. Reload the app registration in a minute to see how it went. " +
          "Of the others, 2 are exempt: remove their exemptions, then ask again.",
      );
    });
  });

  it("says why, in the dialog, when the server refuses", async () => {
    server.use(
      handlers.cleanUpExpiredClientSecretsError(
        409,
        "nothing_to_clean_up",
        "This client secret can't be cleaned up. It's exempt, so it stays. Remove the exemption, then ask again.",
      ),
    );
    const table = await show();
    await userEvent.click(
      within(rowOf(table, legacy)).getByRole("button", { name: /^Clean up the expired/ }),
    );
    const dialog = screen.getByRole("dialog");
    await userEvent.click(within(dialog).getByRole("button", { name: "Delete from Entra" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "Remove the exemption, then ask again.",
    );
  });

  it("says a cleanup is queued, and why the last one failed", async () => {
    const table = await show({
      clientSecretCleanups: [
        { keyId: legacy.keyId, cleanupQueued: true, cleanupError: null, cleanupUncertain: false },
        {
          keyId: ciRunner.keyId,
          cleanupQueued: false,
          cleanupError:
            "Microsoft Graph didn't delete the client secret. If it keeps failing, check Lookout's logs.",
          cleanupUncertain: false,
        },
      ],
    });
    const queued = rowOf(table, legacy);
    expect(queued).toHaveTextContent("Cleanup queued");
    expect(within(queued).queryByRole("button", { name: /^Clean up/ })).toBeNull();
    const failed = rowOf(table, ciRunner);
    expect(failed).toHaveTextContent(
      "Last cleanup failed: Microsoft Graph didn't delete the client secret.",
    );
    // Two lines at most, and the whole of it in its title.
    const why = within(failed).getByText(/^Last cleanup failed/);
    expect(why).toHaveClass("line-clamp-2");
    expect(why).toHaveAttribute(
      "title",
      "Last cleanup failed: Microsoft Graph didn't delete the client secret. If it keeps failing, check Lookout's logs.",
    );
    expect(
      within(failed).getByRole("button", { name: /^Clean up the expired/ }),
    ).toBeInTheDocument();
    // The queued one isn't counted again.
    await userEvent.click(header().getByRole("button", { name: "Clean up expired…" }));
    expect(screen.getByRole("button", { name: "Delete 2 client secrets" })).toBeInTheDocument();
  });

  it("says Lookout can't tell yet, not that it failed, while a decision stays", async () => {
    const unsure =
      "Lookout couldn't tell whether this was deleted: Microsoft Graph didn't answer when Lookout read the app registration. Lookout will look again in a few minutes and finish the cleanup if it can.";
    const table = await show({
      clientSecretCleanups: [
        { keyId: legacy.keyId, cleanupQueued: true, cleanupError: unsure, cleanupUncertain: true },
      ],
    });
    const row = rowOf(table, legacy);
    const line = within(row).getByText(unsure);
    expect(line).toHaveClass("text-warning-soft-fg");
    expect(line).not.toHaveClass("text-danger");
    expect(line).toHaveClass("line-clamp-2");
    expect(line).toHaveAttribute("title", unsure);
    expect(row).not.toHaveTextContent("Last cleanup failed");
    expect(row).toHaveTextContent("Cleanup queued");
  });

  const readOnly: EntraTenant = {
    ...tenant,
    writeMode: {
      mode: "read_only",
      grantedPermissions: ["Application.Read.All"],
      checkedAt: tenant.writeMode.checkedAt,
    },
  };
  const ownedOnly: EntraTenant = {
    ...tenant,
    writeMode: {
      mode: "owned_only",
      grantedPermissions: ["Application.ReadWrite.OwnedBy"],
      checkedAt: tenant.writeMode.checkedAt,
    },
  };

  it.each([
    [
      "no Team claims it",
      { appRegistration: { ...app, teamId: null, teamName: null, claimedAt: null } },
      tenant,
      "Lookout cleans up expired client secrets once a Team has claimed the app registration. Claim it first.",
    ],
    [
      "Lookout can only read its Entra tenant",
      { appRegistration: { ...app, writeAccess: false } },
      readOnly,
      "Lookout can’t delete these: it can only read Contoso (Read-only). Delete them in Entra.",
    ],
    [
      "Lookout isn't one of its Entra owners, in an Owned-only tenant",
      { appRegistration: { ...app, writeAccess: false } },
      ownedOnly,
      "Lookout can’t delete these: it isn’t one of the app registration’s Entra owners in Contoso (Owned-only). Delete them in Entra.",
    ],
  ] satisfies [string, Partial<AppRegistrationDetail>, EntraTenant, string][])(
    "offers nothing, and says why, where %s",
    async (_, over, entraTenant, line) => {
      await show(over, entraTenant);
      expect(await within(panel()).findByText(line)).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /^Clean up/ })).toBeNull();
    },
  );

  it("offers nothing, and says nothing, to a Team member", async () => {
    await show({ canManageBindings: false });
    expect(screen.queryByRole("button", { name: /^Clean up/ })).toBeNull();
    expect(within(panel()).queryByText(/^Lookout (can’t|cleans up)/)).toBeNull();
  });

  it("says nothing where there's nothing to clean up", async () => {
    await show({
      appRegistration: { ...app, teamId: null, teamName: null, clientSecrets: [working, exempt] },
    });
    expect(within(panel()).queryByText(/^Lookout cleans up/)).toBeNull();
  });
});
