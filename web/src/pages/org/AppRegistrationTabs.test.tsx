import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  EntraTenant,
  RegisteredVault,
  RotationBinding,
  VaultHealth,
} from "../../api/client";
import { ROTATION_REFRESH_MS } from "../../rotation";
import { builtinDefaults } from "../../rotationPolicy";
import {
  contoso,
  handlers,
  organizationSources,
  selfRotation,
  testMeWithOrgs,
} from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const inDays = (n: number) => new Date(Date.now() + n * 24 * 60 * 60_000).toISOString();
const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Contoso Payroll API",
  createdInEntraAt: null,
  ownerObjectIds: ["f1f1f1f1-0000-4000-8000-000000000001"],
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
  nextExpiryAt: inDays(20),
  clientSecrets: [
    {
      id: "5c5c5c5c-0000-4000-8000-000000000001",
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      displayName: "payroll-prod",
      hint: "abc",
      startAt: null,
      endAt: inDays(20),
      cleanupAt: null,
      managed: false,
      superseded: false,
      orphaned: false,
      exemption: null,
    },
  ],
  certificates: [],
};

const tenant: EntraTenant = {
  tenantId: app.entraTenantId,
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

/** The nth Rotation binding, to the Key Vault secret named name. */
function binding(n: number, name: string, over: Partial<RotationBinding> = {}): RotationBinding {
  return {
    id: `b1b1b1b1-0000-4000-8000-00000000000${String(n)}`,
    appRegistrationId: app.id,
    registeredVault: null,
    vaultUri: "https://contoso-payments.vault.azure.net/",
    keyVaultSecretName: name,
    overrides: {},
    effective: {
      lifetimeDays: 180,
      rotationThresholdDays: 30,
      headsUpOffsetDays: 40,
      deletionWarningOffsetDays: 15,
      gracePeriodDays: 0,
    },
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
    lastRotatedAt: "2026-10-01T09:41:00Z",
    rotationQueued: false,
    rotation: null,
    currentClientSecret: {
      keyId: `7f7f7f7f-0000-4000-8000-00000000000${String(n)}`,
      clientSecretId: `5c5c5c5c-0000-4000-8000-00000000001${String(n)}`,
      displayName: `Lookout: ${name} 2026-10-01`,
      hint: "b7T",
      endAt: inDays(180),
      cleanupAt: null,
      addedAt: "2026-10-01T09:41:00Z",
      supersededAt: null,
      cleanupQueued: false,
      cleanupError: null,
      interruptedRotation: false,
    },
    awaitingFirstClientSecret: false,
    interruptedClientSecrets: 0,
    pendingClientSecrets: 0,
    keyVaultSecretWritten: true,
    supersededClientSecrets: [],
    note: emptyNote,
    warning: null,
    createdAt: "2026-09-17T09:40:00Z",
    updatedAt: "2026-10-01T09:41:00Z",
    ...over,
  };
}

const storefrontId = "aaaaaaaa-0000-4000-8000-000000000071";
const onStorefront = { id: storefrontId, name: "Storefront sign-in" };
const rotation = {
  startedAt: "2026-11-24T10:40:59Z",
  createdAt: "2026-11-24T10:41:00Z",
  writesAt: "2026-11-24T10:53:00Z",
  writeNow: null,
};
const failingState = {
  state: "failing" as const,
  failingSince: "2026-11-22T02:00:00Z",
  consecutiveFailures: 5,
  lastError: "Key Vault returned 403 Forbidden.",
};

const healthy = binding(1, "payroll-api");
const rotating = binding(2, "payroll-reporting", { rotationQueued: true, rotation });
const failing = binding(3, "payroll-ledger", { ...failingState, registeredVault: onStorefront });
const paused = binding(4, "payroll-archive", { state: "paused", pausedAt: "2026-11-20T14:10:00Z" });
const onFailingVault = binding(5, "payroll-sso", { registeredVault: onStorefront });
const broken = binding(6, "payroll-webhook", {
  state: "broken",
  brokenAt: "2026-11-23T08:15:00Z",
  currentClientSecret: null,
});
/** Two well, one on a vault that's failing, and one each failing, paused and Broken. */
const mixed = [healthy, rotating, failing, paused, onFailingVault, broken];

function vault(health: VaultHealth): RegisteredVault {
  return {
    id: storefrontId,
    version: 0,
    name: "Storefront sign-in",
    vaultUri: "https://kv-contoso-storefront.vault.azure.net/",
    connection: {
      kind: "entra",
      id: app.entraTenantId,
      entraTenantId: app.entraTenantId,
      displayName: "Contoso workforce",
      clientId: "eeeeeeee-0000-4000-8000-000000000001",
    },
    sharing: { allTeams: true, teams: [] },
    bindingCount: 2,
    failingBindingCount: 1,
    unregisteredBindingCount: 0,
    health,
    failingSince: health === "failing" ? "2026-11-22T21:40:00Z" : null,
    lastTest: null,
    lastWrittenAt: null,
    createdAt: "2026-09-01T09:00:00Z",
  };
}

/** How often the page has loaded the app registration. */
let loads = 0;
/** How often it has asked for the Registered vaults, as only an Organization admin may. */
let vaultLoads = 0;

function now(bindings: RotationBinding[], over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.appRegistration(
      {
        appRegistration: app,
        note: emptyNote,
        clientSecretNotes: [],
        canEditNotes: true,
        claimRequests: [],
        bindings,
        canManageBindings: true,
        canExempt: false,
        rotationPropagationWaitSeconds: 720,
        canSeeActivity: true,
        pendingTransfer: null,
        ...over,
      },
      () => {
        loads++;
      },
    ),
  );
}

interface Viewer {
  role?: "admin" | "member";
  health?: VaultHealth;
  search?: string;
}

async function show(
  bindings: RotationBinding[],
  over: Partial<AppRegistrationDetail> = {},
  { role = "admin", health = "healthy", search = "" }: Viewer = {},
) {
  server.use(
    handlers.getMe({ ...testMeWithOrgs, organizations: [{ ...contoso, role }] }),
    handlers.getOrganization({ ...contoso, role }),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(builtinDefaults()),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults([]),
    handlers.registeredVaults([vault(health)], () => {
      vaultLoads++;
    }),
  );
  now(bindings, over);
  renderApp(`/o/contoso/app-registrations/${app.id}${search}`);
  await screen.findByRole("heading", { level: 1, name: app.displayName });
}

const panel = () => screen.getByRole("tabpanel", { name: /^Rotation bindings/ });
const status = () => within(panel()).getByRole("status");
const names = () =>
  within(screen.getByRole("table", { name: "Rotation bindings of Contoso Payroll API" }))
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getAllByRole("link")[0]?.textContent);
function row(name: string) {
  // Its link is named by the Key Vault secret's name, then its vault.
  const found = within(panel())
    .getByRole("link", { name: (accessible) => accessible.startsWith(`${name}, `) })
    .closest("tr");
  if (!found) throw new Error(`no row for ${name}`);
  return found;
}
/** What's said of the bindings above the table. */
const attention = () => within(panel()).queryByText(/^\d+ Rotation bindings? needs? attention\.$/);
const tab = (name: string | RegExp) => screen.getByRole("tab", { name });
const header = () => {
  const found = screen.getByRole("heading", { level: 1 }).closest("header");
  if (!found) throw new Error("no page header");
  return within(found);
};

/** Lets one poll's time pass, for the page to load what the API says now. */
async function poll() {
  const before = loads;
  await act(() => vi.advanceTimersByTimeAsync(ROTATION_REFRESH_MS));
  await waitFor(() => {
    expect(loads).toBeGreaterThan(before);
  });
}

beforeEach(() => {
  loads = 0;
  vaultLoads = 0;
  // Only what polls: the rest of the page keeps real time.
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval"] });
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("the app registration page's tabs", () => {
  it("opens on Rotation bindings, counted, with its action in the header", async () => {
    await show(mixed);
    expect(
      screen.getAllByRole("tab").map((t) => t.getAttribute("aria-label") ?? t.textContent),
    ).toEqual([
      "Rotation bindings, 6",
      "Client secrets, 1",
      "Certificates, 0",
      "Details",
      "Activity",
    ]);
    expect(tab("Rotation bindings, 6")).toHaveAttribute("aria-selected", "true");
    expect(window.location.search).toBe("");
    await waitFor(() => {
      expect(
        header()
          .getAllByRole("button")
          .map((b) => b.getAttribute("aria-label") ?? b.textContent),
      ).toEqual([
        "Create a Rotation binding",
        "Transfer Contoso Payroll API",
        "Release Contoso Payroll API",
        "More actions for Contoso Payroll API",
      ]);
    });
    expect(header().getByRole("link", { name: "Payments" })).toHaveAttribute(
      "href",
      `/o/contoso/teams/${app.teamId ?? ""}`,
    );
    expect(header().getByRole("link", { name: "Payments" }).closest("p")).toHaveTextContent(
      /^Contoso · Tenant-wide · Payments · Open in the Azure portal \(opens in a new tab\)$/,
    );
  });

  it("keeps the open tab in the URL, and offers Create only on its own", async () => {
    await show(mixed);
    await userEvent.click(tab("Details"));
    expect(window.location.search).toBe("?tab=details");
    expect(screen.getByText(app.objectId)).toBeVisible();
    expect(screen.getByText(app.ownerObjectIds[0] ?? "")).toBeVisible();
    expect(screen.getByRole("region", { name: `Note on ${app.displayName}` })).toBeVisible();
    expect(header().queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();
    expect(header().getByRole("button", { name: /^More actions/ })).toBeVisible();

    await userEvent.click(tab(/^Rotation bindings/));
    expect(window.location.search).toBe("");
    expect(header().getByRole("button", { name: "Create a Rotation binding" })).toBeVisible();
  });

  it("counts them when there are none, too", async () => {
    await show([]);
    expect(tab("Rotation bindings, 0")).toHaveTextContent(/^Rotation bindings 0$/);
  });

  it.each([
    ["client-secrets", "Client secrets, 1"],
    ["certificates", "Certificates, 0"],
    ["details", "Details"],
  ])("opens ?tab=%s from a link", async (value, name) => {
    await show(mixed, {}, { search: `?tab=${value}` });
    expect(tab(name)).toHaveAttribute("aria-selected", "true");
  });

  it("opens the first from a link to one it doesn't have", async () => {
    await show(mixed, {}, { search: "?tab=notes" });
    expect(tab(/^Rotation bindings/)).toHaveAttribute("aria-selected", "true");
  });

  it("stays on the tab it opened when a link's Activity can be seen only later", async () => {
    const hidden = { canSeeActivity: false };
    await show([rotating], hidden, { search: "?tab=activity" });
    expect(tab(/^Rotation bindings/)).toHaveAttribute("aria-selected", "true");
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    now([rotating]);
    await poll();
    expect(await screen.findByRole("tab", { name: "Activity" })).toHaveAttribute(
      "aria-selected",
      "false",
    );
    expect(tab(/^Rotation bindings/)).toHaveAttribute("aria-selected", "true");
  });

  it("moves between them with the arrow keys, and opens one with Enter", async () => {
    await show(mixed);
    tab(/^Rotation bindings/).focus();
    await userEvent.keyboard("{ArrowRight}");
    expect(tab(/^Client secrets/)).toHaveFocus();
    // Passing a tab only moves focus, so it opens no history entry.
    expect(tab(/^Client secrets/)).toHaveAttribute("aria-selected", "false");
    expect(window.location.search).toBe("");
    await userEvent.keyboard("{Enter}");
    expect(tab(/^Client secrets/)).toHaveAttribute("aria-selected", "true");
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=client-secrets");
    });
    await userEvent.keyboard("{Home}");
    expect(tab(/^Rotation bindings/)).toHaveFocus();
    expect(tab(/^Client secrets/)).toHaveAttribute("aria-selected", "true");
    await userEvent.keyboard(" ");
    expect(panel()).toBeVisible();
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it("keeps a half-written Note while another tab is open", async () => {
    await show(mixed, {}, { search: "?tab=details" });
    await userEvent.click(screen.getByRole("button", { name: `Add a Note on ${app.displayName}` }));
    await userEvent.type(screen.getByLabelText("Markdown"), "Ask Payroll");
    await userEvent.click(tab(/^Rotation bindings/));
    await userEvent.click(tab("Details"));
    expect(screen.getByLabelText("Markdown")).toHaveValue("Ask Payroll");
  });

  it("has Subscribe and Refresh in the header's menu, worked with the keyboard", async () => {
    await show(mixed);
    const more = header().getByRole("button", { name: `More actions for ${app.displayName}` });
    more.focus();
    await userEvent.keyboard("{Enter}");
    const menu = screen.getByRole("menu", { name: `More actions for ${app.displayName}` });
    const subscribe = within(menu).getByRole("menuitem", {
      name: `Subscribe to ${app.displayName}`,
    });
    expect(subscribe).toHaveTextContent("Subscribe");
    expect(subscribe.getAttribute("href")).toMatch(/^\/o\/contoso\/notifications\?subscribe=true/);
    await userEvent.keyboard("{ArrowDown}");
    expect(within(menu).getByRole("menuitem", { name: "Refresh from Entra" })).toHaveFocus();
    await userEvent.keyboard("{Escape}");
    expect(more).toHaveFocus();
  });
});

describe("what needs attention", () => {
  it("is counted the same in the header, over the table and in its status line", async () => {
    await show(mixed, {}, { health: "failing" });
    // Failing, paused and Broken, and not the one on a failing vault.
    expect(header().getByText("3 need attention")).toBeInTheDocument();
    expect(attention()).toHaveTextContent("3 Rotation bindings need attention.");
    expect(status()).toHaveTextContent(/^6 Rotation bindings · 3 need attention · 1 rotating$/);
    // It was so when the page loaded, so it isn't read out.
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("is said of one", async () => {
    await show([healthy, failing]);
    expect(header().getByText("1 needs attention")).toBeInTheDocument();
    expect(attention()).toHaveTextContent("1 Rotation binding needs attention.");
    expect(status()).toHaveTextContent(/^2 Rotation bindings · 1 needs attention$/);
  });

  it("isn't mentioned when nothing does", async () => {
    await show([healthy]);
    expect(status()).toHaveTextContent(/^1 Rotation binding$/);
    expect(screen.queryByText(/attention/)).toBeNull();
  });

  it("filters the table, and shows all of it again", async () => {
    await show(mixed);
    expect(names()).toEqual(mixed.map((b) => b.keyVaultSecretName));
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(names()).toEqual(["payroll-ledger", "payroll-archive", "payroll-webhook"]);
    expect(status()).toHaveTextContent(/^3 of 6 Rotation bindings · 3 need attention$/);
    const all = screen.getByRole("button", { name: "Show all" });
    expect(all).toHaveFocus();
    await userEvent.click(all);
    expect(names()).toHaveLength(6);
  });

  it("has nothing to filter when all of them do", async () => {
    await show([failing, paused]);
    expect(attention()).toHaveTextContent("2 Rotation bindings need attention.");
    expect(screen.queryByRole("button", { name: "Show only those" })).toBeNull();
  });

  it("keeps a filtered row, and its dialog, once a reload says it's well", async () => {
    const retried = { ...failing, rotationQueued: true, rotation };
    await show([healthy, retried, broken]);
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    await userEvent.click(
      within(row("payroll-ledger")).getByRole("button", {
        name: "More actions for Storefront sign-in / payroll-ledger",
      }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit…" }));
    const form = await screen.findByRole("form", {
      name: "Edit Storefront sign-in / payroll-ledger",
    });
    now([
      healthy,
      // Rotating still, so the page reloads.
      binding(3, "payroll-ledger", { rotationQueued: true, rotation }),
      { ...broken, state: "active" },
    ]);
    await poll();
    expect(await screen.findByText("No Rotation bindings need attention now.")).toBeInTheDocument();
    expect(form).toBeInTheDocument();
    await userEvent.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(names()).toEqual(["payroll-ledger", "payroll-webhook"]);
    expect(screen.queryByText(/needs? attention$/)).toBeNull();

    await userEvent.click(screen.getByRole("button", { name: "Show all" }));
    expect(names()).toHaveLength(3);
    // The line goes once its button hasn't focus.
    await userEvent.click(tab(/^Rotation bindings/));
    expect(screen.queryByText(/need attention now/)).toBeNull();
  });

  it("shows a binding that's created while the table is filtered", async () => {
    await show([healthy, failing], {}, { role: "admin" });
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(names()).toEqual(["payroll-ledger"]);
    const made = binding(7, "payroll-new", { rotationQueued: true });
    server.use(handlers.createRotationBinding(made));
    await userEvent.click(screen.getByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    now([healthy, failing, made]);
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await waitFor(() => {
      expect(names()).toEqual(["payroll-api", "payroll-ledger", "payroll-new"]);
    });
    expect(screen.getByRole("button", { name: "Show only those" })).toBeVisible();
  });

  it("shows one that comes to need attention while the table is filtered", async () => {
    await show([healthy, rotating, failing]);
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(names()).toEqual(["payroll-ledger"]);
    now([healthy, { ...rotating, ...failingState }, failing]);
    await poll();
    await waitFor(() => {
      expect(names()).toEqual(["payroll-reporting", "payroll-ledger"]);
    });
    expect(status()).toHaveTextContent(/^2 of 3 Rotation bindings · 2 need attention$/);
  });

  it("keeps the filter's focus as a reload says nothing needs attention", async () => {
    await show([healthy, { ...failing, rotationQueued: true, rotation }]);
    const button = screen.getByRole("button", { name: "Show only those" });
    button.focus();
    now([healthy, binding(3, "payroll-ledger")]);
    await poll();
    expect(await screen.findByText("No Rotation bindings need attention now.")).toBeInTheDocument();
    expect(button).toHaveFocus();
    expect(button).toHaveAttribute("aria-disabled", "true");
    act(() => {
      button.blur();
    });
    expect(screen.queryByText(/need attention now/)).toBeNull();
  });
});

describe("a binding on a Registered vault that's failing its checks", () => {
  const line = /writes? to a vault that’s failing its health checks\.$/;

  it("is a warning to Organization admins, apart from the count", async () => {
    await show(mixed, {}, { health: "failing" });
    expect(await screen.findByText(line)).toHaveTextContent(/^1 writes to a vault/);
    expect(within(row("payroll-sso")).getByText("Active")).toBeInTheDocument();
    expect(within(row("payroll-sso")).getByText("Vault failing")).toBeInTheDocument();
    // One that's failing itself says its vault is too, and is counted once.
    expect(within(row("payroll-ledger")).getByText("Vault failing")).toBeInTheDocument();
    expect(within(row("payroll-api")).queryByText("Vault failing")).toBeNull();
    expect(status()).toHaveTextContent(/3 need attention/);
  });

  it("says what it counts when nothing needs attention", async () => {
    await show([healthy, onFailingVault], {}, { health: "failing" });
    expect(await screen.findByText(line)).toHaveTextContent(
      /^1 Rotation binding writes to a vault/,
    );
    expect(attention()).toBeNull();
    expect(header().queryByText(/attention/)).toBeNull();
  });

  it.each(["healthy", "retrying", "not_tested", "unknown"] as const)(
    "isn't one while its vault is %s",
    async (health) => {
      await show([onFailingVault], {}, { health });
      await waitFor(() => {
        expect(vaultLoads).toBe(1);
      });
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(screen.queryByText(line)).toBeNull();
      expect(screen.queryByText("Vault failing")).toBeNull();
    },
  );

  it.each([
    ["a Team owner", { canManageBindings: true }],
    ["a Team member", { canManageBindings: false }],
    ["anyone else", { canManageBindings: false, canSeeActivity: false }],
  ])("isn't said to %s, for whom the page doesn't ask", async (_, over) => {
    await show(mixed, over, { role: "member", health: "failing" });
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByText(line)).toBeNull();
    expect(screen.queryByText("Vault failing")).toBeNull();
    expect(vaultLoads).toBe(0);
    expect(status()).toHaveTextContent(/3 need attention/);
  });
});

describe("a binding's row", () => {
  it("says its state, what of it, and when its current client secret expires", async () => {
    await show(mixed);
    expect(row("payroll-api")).toHaveTextContent(/ActiveNext .*Expires in 180 days/);
    expect(row("payroll-reporting")).toHaveTextContent(
      /ActiveRotatingWrites to Key Vault at about .*Expires in 180 days.*Write now$/,
    );
    expect(row("payroll-ledger")).toHaveTextContent(/Failing5 in a row since .*Expires in/);
    expect(row("payroll-archive")).toHaveTextContent(/PausedApp registration deleted in Entra/);
    expect(row("payroll-webhook")).toHaveTextContent(
      /BrokenCurrent client secret gone from EntraNoneNo current client secret$/,
    );
  });

  it("has its whole name in its link's title only while the name is cut", async () => {
    // jsdom lays nothing out: here the second binding's name runs past its box.
    const widths = vi
      .spyOn(HTMLElement.prototype, "scrollWidth", "get")
      .mockImplementation(function (this: HTMLElement) {
        return this.textContent === "payroll-reporting" ? 400 : 0;
      });
    onTestFinished(() => {
      widths.mockRestore();
    });
    await show([healthy, rotating]);
    const link = (name: string) =>
      within(row(name)).getByRole("link", { name: (n) => n.startsWith(`${name}, `) });
    // Whole, no title, which a screen reader would hear again after its name.
    expect(link("payroll-api")).not.toHaveAttribute("title");
    // Cut, its title has all of it.
    await waitFor(() => {
      expect(link("payroll-reporting")).toHaveAttribute("title", "payroll-reporting");
    });
  });

  it("says dates, and no time of day but of a write that's soon", async () => {
    await show(mixed);
    const state = (name: string) => row(name).cells[1]?.textContent ?? "";
    const date = /(Next|in a row since) (\w+ \d{1,2}, \d{4}|\d{1,2} \w+ \d{4})$/;
    for (const name of ["payroll-api", "payroll-ledger", "payroll-sso"]) {
      expect(state(name)).toMatch(date);
    }
    expect(state("payroll-reporting")).toMatch(
      /Writes to Key Vault at about \d{1,2}:\d\d( [AP]M)?$/,
    );
  });

  it("opens the binding's page, or its dialogs, from its menu with the keyboard", async () => {
    await show(mixed);
    const more = within(row("payroll-webhook")).getByRole("button", {
      name: "More actions for contoso-payments.vault.azure.net / payroll-webhook",
    });
    more.focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual([
      "Open",
      "Repair…",
      "Force rotation…",
      "Edit…",
    ]);
    expect(screen.getByRole("menuitem", { name: "Open" })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${app.id}/bindings/${broken.id}`,
    );
    // Each dialog gives focus back to the menu it opened from.
    for (const [downs, name] of [
      [1, "Repair the Rotation binding contoso-payments.vault.azure.net / payroll-webhook"],
      [2, "Force a rotation contoso-payments.vault.azure.net / payroll-webhook"],
      [3, "Edit the Rotation binding contoso-payments.vault.azure.net / payroll-webhook"],
    ] as const) {
      if (screen.queryByRole("menu") === null) await userEvent.keyboard("{Enter}");
      await userEvent.keyboard("{ArrowDown}".repeat(downs));
      await userEvent.keyboard("{Enter}");
      const dialog = await screen.findByRole("dialog", { name });
      expect(dialog).toContainElement(document.activeElement as HTMLElement);
      await userEvent.keyboard("{Escape}");
      expect(dialog).not.toBeInTheDocument();
      await waitFor(() => {
        expect(more).toHaveFocus();
      });
    }
  });

  it.each([
    [
      "its open menu",
      async () => {
        await userEvent.click(
          within(row("payroll-api")).getByRole("button", { name: /^More actions/ }),
        );
        await userEvent.keyboard("{ArrowDown}");
      },
    ],
    [
      "a dialog of its",
      async () => {
        await userEvent.click(
          within(row("payroll-api")).getByRole("button", { name: /^More actions/ }),
        );
        await userEvent.click(screen.getByRole("menuitem", { name: "Force rotation…" }));
        await screen.findByRole("dialog");
      },
    ],
    [
      "its link",
      () => {
        within(row("payroll-api")).getByRole("link").focus();
        return Promise.resolve();
      },
    ],
  ])("sends focus to the tab's panel when it's removed with focus in %s", async (_, focusIn) => {
    await show([healthy, rotating]);
    await focusIn();
    now([rotating]);
    await poll();
    await waitFor(() => {
      expect(
        screen.queryByRole("link", { name: "payroll-api, contoso-payments.vault.azure.net" }),
      ).toBeNull();
    });
    await waitFor(() => {
      expect(panel()).toHaveFocus();
    });
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("takes no focus when it's removed without it", async () => {
    await show([healthy, rotating]);
    const more = within(row("payroll-reporting")).getByRole("button", { name: /^More actions/ });
    more.focus();
    now([rotating]);
    await poll();
    await waitFor(() => {
      expect(names()).toEqual(["payroll-reporting"]);
    });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(more).toHaveFocus();
    act(() => {
      more.blur();
    });
    now([]);
    await poll();
    await screen.findByText("No Rotation bindings yet");
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(document.body).toHaveFocus();
  });

  // A Key Vault secret's name is unique only within its vault, so one app
  // registration can write test-secret to several (ui-review-at-scale.md
  // §5.8, §8): each row names its vault above, and no two rows' buttons
  // share an accessible name.
  it("tells rows with one Key Vault secret's name apart by their vault", async () => {
    const vault = (id: number, name: string) => ({
      id: `aaaaaaaa-0000-4000-8000-00000000008${String(id)}`,
      name,
    });
    const same = [
      binding(1, "test-secret", { registeredVault: vault(1, "contoso-dev") }),
      binding(2, "test-secret", {
        registeredVault: vault(2, "contoso-test"),
        rotationQueued: true,
        rotation,
      }),
      binding(3, "test-secret", { registeredVault: vault(3, "contoso-staging") }),
      binding(4, "test-secret", { vaultUri: "https://kv-contoso-prod.vault.azure.net/" }),
    ];
    await show(same);
    // Each link is named by the Key Vault secret's name, then its vault, so
    // no two are alike.
    const links = within(panel()).getAllByRole("link", { name: /^test-secret, / });
    expect(links.map((link) => link.getAttribute("aria-label"))).toEqual([
      "test-secret, contoso-dev",
      "test-secret, contoso-test",
      "test-secret, contoso-staging",
      "test-secret, kv-contoso-prod.vault.azure.net",
    ]);
    const rows = links.map((link) => link.closest("tr") as HTMLElement);
    expect(rows.map((r) => r.querySelector("td")?.textContent)).toEqual([
      "contoso-devtest-secret",
      "contoso-testtest-secret",
      "contoso-stagingtest-secret",
      "kv-contoso-prod.vault.azure.net" + "test-secret",
    ]);
    const buttons = rows.flatMap((r) =>
      within(r)
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label") ?? b.textContent),
    );
    expect(buttons).toContain("More actions for contoso-dev / test-secret");
    expect(buttons).toContain("Write now to contoso-test / test-secret");
    expect(buttons).toContain("More actions for kv-contoso-prod.vault.azure.net / test-secret");
    expect(new Set(buttons).size).toBe(buttons.length);
  });

  it("lists the bindings Release deletes, each vault first", async () => {
    await show([healthy, onFailingVault]);
    await userEvent.click(header().getByRole("button", { name: "Release Contoso Payroll API" }));
    const dialog = await screen.findByRole("dialog", { name: /^Release/ });
    const items = within(dialog).getAllByRole("listitem");
    expect(items.map((li) => li.textContent)).toEqual([
      "contoso-payments.vault.azure.net / payroll-api",
      "Storefront sign-in / payroll-sso",
    ]);
    // Drawn by BindingName: the Key Vault secret's name in mono.
    expect(within(items[0] as HTMLElement).getByText("payroll-api")).toHaveClass("font-mono");
  });

  it("names its vault on a line above its name, one line, cut, as it may be long", async () => {
    await show([onFailingVault, healthy]);
    for (const [name, vault] of [
      ["payroll-sso", "Storefront sign-in"],
      ["payroll-api", "contoso-payments.vault.azure.net"],
    ] as const) {
      const link = within(row(name)).getByRole("link", { name: `${name}, ${vault}` });
      const line = within(row(name)).getByText(vault);
      // Above the name, in the same cell, as one line that's cut, with the
      // whole of it in its title when it is (Name).
      expect(line.compareDocumentPosition(link) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(line.closest("td")).toBe(link.closest("td"));
      expect(line).toHaveAttribute("data-lines", "1");
    }
    // An unregistered vault's host is mono, as hosts are.
    expect(within(row("payroll-api")).getByText("contoso-payments.vault.azure.net")).toHaveClass(
      "font-mono",
    );
  });

  it("offers Repair only while it's Broken", async () => {
    await show(mixed);
    await userEvent.click(
      within(row("payroll-api")).getByRole("button", {
        name: "More actions for contoso-payments.vault.azure.net / payroll-api",
      }),
    );
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual([
      "Open",
      "Force rotation…",
      "Edit…",
    ]);
  });
});

describe("a binding whose last rotation failed, though it isn't failing", () => {
  const error = "Key Vault returned 403 Forbidden. Grant Key Vault Secrets Officer.";
  const retrying = (n: number, over: Partial<RotationBinding> = {}) =>
    binding(1, "payroll-api", { consecutiveFailures: n, lastError: error, ...over });

  it.each([
    ["once", 1, {}, `Last rotation failed: ${error}`],
    ["twice", 2, {}, `Last rotation failed, 2 in a row: ${error}`],
    ["with another queued", 4, { rotationQueued: true }, "Last rotation failed, 4 in a row"],
    [
      "when it's due again",
      1,
      { currentClientSecret: { ...healthy.currentClientSecret, endAt: inDays(5) } },
      "Last rotation failed",
    ],
  ] as [string, number, Partial<RotationBinding>, string][])(
    "says so on its row, %s, in place of when it's next tried",
    async (_, n, over, text) => {
      await show([retrying(n, over), failing]);
      const line = within(row("payroll-api")).getByText(/^Last rotation failed/);
      expect(line).toHaveTextContent(text);
      expect(line).toHaveAttribute("title", error);
      expect(line).toHaveClass("text-warning-soft-fg");
      expect(row("payroll-api")).not.toHaveTextContent(/Due now|Next /);
    },
  );

  it.each([
    ["rotating", { rotation }, "Writes to Key Vault at about"],
    ["Broken", { state: "broken" as const }, "Current client secret gone from Entra"],
    ["paused", { state: "paused" as const }, "App registration deleted in Entra"],
  ])("says so as well as what else there is to say, while it's %s", async (_, over, text) => {
    await show([retrying(3, over)]);
    expect(row("payroll-api")).toHaveTextContent(text);
    expect(row("payroll-api")).toHaveTextContent("Last rotation failed, 3 in a row");
  });

  it.each([
    ["its values don't resolve", { effective: null }, "Can’t rotate until its values are fixed"],
    [
      "its values don't resolve, though it's asked to rotate",
      { effective: null, rotationQueued: true },
      "Can’t rotate until its values are fixed",
    ],
    [
      "it has no current client secret",
      { currentClientSecret: null },
      "Not scheduled: no current client secret",
    ],
  ] as [string, Partial<RotationBinding>, string][])(
    "says first why it won't be tried again, when %s",
    async (_, over, why) => {
      await show([retrying(2, over)]);
      const text = row("payroll-api").cells[1]?.textContent ?? "";
      expect(text).toContain(`${why}Last rotation failed, 2 in a row`);
    },
  );

  it("isn't what needs attention", async () => {
    await show([retrying(4, { rotationQueued: true }), failing, onFailingVault]);
    expect(header().getByText("1 needs attention")).toBeInTheDocument();
    expect(attention()).toHaveTextContent("1 Rotation binding needs attention.");
    expect(status()).toHaveTextContent(/^3 Rotation bindings · 1 needs attention$/);
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(names()).toEqual(["payroll-ledger"]);
  });

  it("isn't mentioned while nothing has failed, or it's failing, which its row says", async () => {
    await show([healthy, failing]);
    expect(screen.queryByText(/Last rotation failed/)).toBeNull();
    expect(row("payroll-ledger")).toHaveTextContent(/Failing5 in a row/);
  });
});

describe("a binding that no rotation has written to its vault yet", () => {
  const warning = "Lookout hasn't written to this Key Vault secret yet.";

  it.each([
    ["with its next rotation", {}, /Next .* · Not yet verified/],
    ["with a rotation queued", { rotationQueued: true }, /Rotation queuedNot yet verified/],
    ["while it rotates", { rotation }, /Writes to Key Vault at about .*Not yet verified/],
    ["while it's failing", failingState, /5 in a row.*Not yet verified/],
    [
      "once its rotation failed",
      { consecutiveFailures: 1, lastError: "Forbidden." },
      /Last rotation failed: Forbidden\.Not yet verified/,
    ],
  ])("says so on its row, %s", async (_, over, text) => {
    await show([binding(1, "payroll-api", { warning, ...over })]);
    expect(row("payroll-api")).toHaveTextContent(text);
    expect(within(row("payroll-api")).getByText("Not yet verified")).toHaveAttribute(
      "title",
      warning,
    );
  });

  it("isn't what needs attention", async () => {
    await show([binding(1, "payroll-api", { warning })]);
    expect(status()).toHaveTextContent(/^1 Rotation binding$/);
    expect(screen.queryByText(/attention/)).toBeNull();
  });
});

describe("a link to a client secret, ?clientSecret=…", () => {
  let scrolled: Element[] = [];
  beforeEach(() => {
    scrolled = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: Element) {
      scrolled.push(this);
    });
  });
  // Two named alike, as Lookout names those it creates, which differ by a date.
  const older = {
    ...(app.clientSecrets[0] as AppRegistration["clientSecrets"][number]),
    id: "5c5c5c5c-0000-4000-8000-000000000002",
    keyId: "6d6d6d6d-0000-4000-8000-000000000002",
    displayName: "Lookout: payroll-prod 2026-08-02",
    superseded: true,
  };
  const newer = {
    ...older,
    id: "5c5c5c5c-0000-4000-8000-000000000003",
    keyId: "6d6d6d6d-0000-4000-8000-000000000003",
    displayName: "Lookout: payroll-prod 2026-11-02",
  };
  const withSecrets = {
    appRegistration: { ...app, clientSecrets: [older, newer], clientSecretCount: 2 },
  };
  const secrets = () => screen.getByRole("tabpanel", { name: /^Client secrets/ });
  const secretRow = (name: string) => {
    const found = within(secrets()).getByText(name).closest("tr");
    if (!found) throw new Error(`no row for ${name}`);
    return found;
  };
  const marked = () =>
    within(secrets())
      .getAllByRole("row")
      .filter((r) => r.getAttribute("aria-current") === "true");

  it("opens the Client secrets tab, marks its row, scrolls to it, and leaves the URL", async () => {
    await show(mixed, withSecrets, { search: `?clientSecret=${older.keyId}` });
    expect(tab(/^Client secrets/)).toHaveAttribute("aria-selected", "true");
    expect(marked()).toEqual([secretRow(older.displayName)]);
    expect(scrolled).toEqual([secretRow(older.displayName)]);
    // The link's instruction leaves the URL, in place of its entry, and the
    // tab it opened stays.
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=client-secrets");
    });
    expect(document.body).toHaveFocus();
    expect(marked()).toEqual([secretRow(older.displayName)]);
    expect(scrolled).toHaveLength(1);
  });

  it("opens the tab and marks nothing for a key ID it doesn't have", async () => {
    await show(mixed, withSecrets, {
      search: "?clientSecret=6d6d6d6d-0000-4000-8000-00000000ffff",
    });
    expect(tab(/^Client secrets/)).toHaveAttribute("aria-selected", "true");
    expect(marked()).toEqual([]);
    await waitFor(() => {
      expect(window.location.search).toBe("?tab=client-secrets");
    });
  });
});

describe("a link to a binding, ?binding=…", () => {
  let scrolled: Element[] = [];
  beforeEach(() => {
    scrolled = [];
    vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(function (this: Element) {
      scrolled.push(this);
    });
  });
  const marked = () =>
    within(panel())
      .getAllByRole("row")
      .filter((r) => r.getAttribute("aria-current") === "true");

  it("marks its row, scrolls to it, and leaves the URL", async () => {
    await show(mixed, {}, { search: `?binding=${onFailingVault.id}` });
    expect(tab(/^Rotation bindings/)).toHaveAttribute("aria-selected", "true");
    expect(marked()).toEqual([row("payroll-sso")]);
    expect(scrolled).toEqual([row("payroll-sso")]);
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    // It moves no focus, and stays marked.
    expect(document.body).toHaveFocus();
    expect(marked()).toEqual([row("payroll-sso")]);
    expect(scrolled).toHaveLength(1);
  });

  it("opens the tab whatever else the link says", async () => {
    await show(mixed, {}, { search: `?tab=details&binding=${healthy.id}` });
    expect(tab(/^Rotation bindings/)).toHaveAttribute("aria-selected", "true");
    expect(marked()).toEqual([row("payroll-api")]);
  });

  it("scrolls once for each link, however its table's width changes after", async () => {
    let report: (width: number) => void = () => undefined;
    class Observer {
      observed: Element[] = [];
      constructor(callback: ResizeObserverCallback) {
        const before = report;
        report = (width) => {
          before(width);
          callback(
            this.observed.map(
              (target) => ({ target, contentRect: { width } }) as ResizeObserverEntry,
            ),
            this,
          );
        };
      }
      observe(el: Element) {
        this.observed.push(el);
      }
      unobserve() {
        this.observed = [];
      }
      disconnect() {
        this.observed = [];
      }
    }
    vi.stubGlobal("ResizeObserver", Observer);
    try {
      await show(mixed, {}, { search: `?binding=${broken.id}` });
      // Not before the rows are as tall as they'll be.
      expect(scrolled).toEqual([]);
      act(() => {
        report(358);
      });
      expect(scrolled).toEqual([row("payroll-webhook")]);
      expect(within(panel()).queryByRole("columnheader", { name: "State" })).toBeNull();
      // Another tab hides it, and has no width to give.
      act(() => {
        report(0);
      });
      expect(within(panel()).queryByRole("columnheader", { name: "State" })).toBeNull();
      for (const width of [968, 600, 712]) {
        act(() => {
          report(width);
        });
      }
      expect(within(panel()).getByRole("columnheader", { name: "State" })).toBeInTheDocument();
      expect(scrolled).toHaveLength(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("is never filtered out", async () => {
    await show(mixed, {}, { search: `?binding=${healthy.id}` });
    await userEvent.click(screen.getByRole("button", { name: "Show only those" }));
    expect(names()).toEqual([
      "payroll-api",
      "payroll-ledger",
      "payroll-archive",
      "payroll-webhook",
    ]);
    expect(status()).toHaveTextContent(/^4 of 6 Rotation bindings · 3 need attention$/);
    expect(marked()).toEqual([row("payroll-api")]);
  });

  it("stays marked through reloads, and scrolls to it only once", async () => {
    await show(mixed, {}, { search: `?binding=${rotating.id}` });
    await poll();
    await poll();
    expect(marked()).toEqual([row("payroll-reporting")]);
    expect(scrolled).toHaveLength(1);
  });

  it("marks another that a later link names", async () => {
    await show(mixed, {}, { search: `?binding=${healthy.id}` });
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
    act(() => {
      window.history.pushState(null, "", `${window.location.pathname}?binding=${broken.id}`);
    });
    await waitFor(() => {
      expect(marked()).toEqual([row("payroll-webhook")]);
    });
    expect(scrolled.at(-1)).toBe(row("payroll-webhook"));
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });

  it.each([
    ["an unknown ID", "b1b1b1b1-0000-4000-8000-0000000000ff"],
    ["no ID at all", "payroll"],
    ["a number", "12"],
  ])("marks nothing for %s", async (_, id) => {
    await show(mixed, {}, { search: `?binding=${id}` });
    expect(marked()).toEqual([]);
    expect(scrolled).toEqual([]);
    expect(names()).toHaveLength(6);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("is harmless on an app registration that has none", async () => {
    await show([], {}, { search: `?binding=${healthy.id}` });
    expect(screen.getByText("No Rotation bindings yet")).toBeVisible();
    await waitFor(() => {
      expect(window.location.search).toBe("");
    });
  });
});

describe("who may change what", () => {
  const actions = () =>
    within(screen.getByRole("main"))
      .queryAllByRole("button")
      .map((b) => b.getAttribute("aria-label") ?? b.textContent)
      .sort();

  it.each(["admin", "member"] as const)(
    "offers everything to those who manage it (%s)",
    async (role) => {
      // A Team owner is an Organization member whom the API lets manage it.
      await show([healthy, rotating], {}, { role });
      await waitFor(() => {
        expect(actions()).toEqual(
          [
            "Create a Rotation binding",
            ...(role === "admin"
              ? ["Transfer Contoso Payroll API", "Release Contoso Payroll API"]
              : []),
            "More actions for Contoso Payroll API",
            "More actions for contoso-payments.vault.azure.net / payroll-api",
            "More actions for contoso-payments.vault.azure.net / payroll-reporting",
            "Write now to contoso-payments.vault.azure.net / payroll-reporting",
          ].sort(),
        );
      });
      expect(tab("Activity")).toBeInTheDocument();
    },
  );

  it("offers a Team member only what reads, and its Activity", async () => {
    await show(mixed, { canManageBindings: false }, { role: "member" });
    expect(actions()).toEqual(["More actions for Contoso Payroll API", "Show only those"]);
    expect(tab("Activity")).toBeInTheDocument();
    expect(within(panel()).getAllByRole("columnheader")).toHaveLength(3);
    // Each is still a link to its page.
    expect(names()).toHaveLength(6);
  });

  it("offers anyone else the same, without its Activity", async () => {
    await show(
      mixed,
      { canManageBindings: false, canEditNotes: false, canSeeActivity: false },
      { role: "member" },
    );
    expect(actions()).toEqual(["More actions for Contoso Payroll API", "Show only those"]);
    expect(screen.queryByRole("tab", { name: "Activity" })).toBeNull();
  });

  it.each([
    [
      "nobody has claimed it",
      {
        ...app,
        teamId: null,
        teamName: null,
        claimedAt: null,
        managed: false,
        management: "unmanaged" as const,
      },
      /Claim it for a Team before binding/,
    ],
    ["Lookout can't write to it", { ...app, writeAccess: false }, /can’t create client secrets/],
  ])("says why when %s, and offers to create none", async (_, appRegistration, why) => {
    await show([], { appRegistration });
    expect(within(panel()).getByText("No Rotation bindings yet")).toBeVisible();
    expect(within(panel()).getByText(why)).toBeVisible();
    if (appRegistration.teamId === null) {
      const line = header().getByText("Unclaimed", { exact: false });
      expect(line).toBeVisible();
      expect(line.closest("p")).toHaveTextContent(
        /^Contoso · Tenant-wide · Unclaimed · Open in the Azure portal \(opens in a new tab\)$/,
      );
    }
    expect(screen.queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();
  });

  it("says why above the table when there are some", async () => {
    await show(mixed, { appRegistration: { ...app, writeAccess: false } });
    expect(within(panel()).getByText(/can’t create client secrets/)).toBeVisible();
    expect(
      screen.queryByRole("button", {
        name: "More actions for contoso-payments.vault.azure.net / payroll-api",
      }),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: /^Write now/ })).toBeNull();
  });
});

describe("the link to the Azure portal", () => {
  const portalUrl = `https://portal.azure.com/#@${app.entraTenantId}/view/Microsoft_AAD_RegisteredApps/ApplicationMenuBlade/~/Overview/appId/${app.appId}/objectId/${app.objectId}/isMSAApp~/false`;
  const portalLink = () =>
    header().queryByRole("link", { name: "Open in the Azure portal (opens in a new tab)" });

  it("ends the header's line, and opens the app registration in a new tab", async () => {
    await show([]);
    const link = portalLink();
    expect(link).toHaveAttribute("href", portalUrl);
    expect(link).toHaveAttribute("target", "_blank");
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(link).toHaveTextContent(/^Open in the Azure portal \(opens in a new tab\)$/);
    expect(link).toHaveClass("whitespace-nowrap");
    expect(link?.closest("p")).toHaveTextContent(/ · Payments · Open in the Azure portal/);
    // It isn't one of the page's actions.
    expect(
      header()
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label") ?? b.textContent),
    ).not.toContain("Open in the Azure portal");
  });

  it("follows the sentence about a connection's app registration", async () => {
    await show([], {
      appRegistration: { ...app, isEntraConnection: true, teamId: null, teamName: null },
    });
    expect(portalLink()).toHaveAttribute("href", portalUrl);
    expect(portalLink()?.closest("p")).toHaveTextContent(
      /^The app registration of an Entra connection, so no Team can claim it\. Open in the Azure portal \(opens in a new tab\)$/,
    );
  });

  it("isn't there once Entra has deleted the app registration", async () => {
    await show([], { appRegistration: { ...app, deletedInEntraAt: "2026-11-20T00:00:00Z" } });
    expect(header().getByRole("link", { name: "Payments" })).toBeVisible();
    expect(portalLink()).toBeNull();
  });

  it.each([
    ["the tenant ID", { entraTenantId: "contoso.onmicrosoft.com" }],
    ["the app ID", { appId: "not-a-guid" }],
    ["the app ID, when empty", { appId: "" }],
    ["the object ID", { objectId: "not-a-guid" }],
    ["the object ID, when empty", { objectId: "" }],
  ])("isn't there unless %s is a GUID", async (_, over) => {
    await show([], { appRegistration: { ...app, ...over } });
    expect(header().getByRole("link", { name: "Payments" })).toBeVisible();
    expect(portalLink()).toBeNull();
  });
});

describe("how much of it Lookout manages", () => {
  const clientSecrets = () => screen.getByRole("tabpanel", { name: /^Client secrets/ });

  it("says in the header how many client secrets make it Partially managed, and over them", async () => {
    await show([], {
      appRegistration: { ...app, management: "partially_managed", unmanagedClientSecrets: 1 },
    });
    // Seen short, and heard in full.
    expect(header().getByText("Partially managed · 1 unmanaged")).toHaveAttribute(
      "aria-hidden",
      "true",
    );
    expect(header().getByText("Partially managed: 1 unmanaged client secret")).toHaveClass(
      "sr-only",
    );
    expect(header().queryByText("Managed")).toBeNull();
    await userEvent.click(tab(/^Client secrets/));
    expect(within(clientSecrets()).getByRole("status")).toHaveTextContent(
      /^1 client secret · 1 unmanaged, working$/,
    );
  });

  it("says no more than Managed when none is unmanaged", async () => {
    await show([]);
    expect(header().getByText("Managed")).toBeVisible();
    expect(header().queryByText(/Partially managed/)).toBeNull();
    await userEvent.click(tab(/^Client secrets/));
    expect(within(clientSecrets()).getByRole("status")).toHaveTextContent(/^1 client secret$/);
  });
});

describe("exemptions", () => {
  const clientSecrets = () => screen.getByRole("tabpanel", { name: /^Client secrets/ });
  const secret = app.clientSecrets[0];
  if (!secret) throw new Error("the fixture has no client secret");
  const blake = { id: "b1b1b1b1-0000-4000-8000-000000000001", displayName: "Blake Member" };
  const own = {
    reason: "Pasted into the vendor’s portal by hand.",
    expiryWarnings: true,
    setBy: blake,
    setAt: "2026-11-12T15:31:00Z",
  };
  const exemptSecret = { ...secret, exemption: { ...own, inherited: false } };

  it("exempts a client secret from its row, with a reason, and gives focus back", async () => {
    let sent: unknown;
    let to = "";
    server.use(
      handlers.setClientSecretExemption(own, (r, params) => {
        to = params.clientSecretId ?? "";
        void r.json().then((b: unknown) => {
          sent = b;
        });
      }),
    );
    await show([], {
      canExempt: true,
      appRegistration: { ...app, management: "partially_managed", unmanagedClientSecrets: 1 },
    });
    await userEvent.click(tab(/^Client secrets/));
    const more = within(clientSecrets()).getByRole("button", {
      name: "Actions for the client secret payroll-prod",
    });
    await userEvent.click(more);
    await userEvent.click(screen.getByRole("menuitem", { name: "Exempt…" }));
    const dialog = screen.getByRole("dialog", { name: "Exempt the client secret payroll-prod" });
    expect(dialog).toHaveTextContent(/Lookout stops counting it as unmanaged/);
    const exempt = within(dialog).getByRole("button", { name: "Exempt" });
    // A reason is required.
    expect(exempt).toBeDisabled();
    await userEvent.type(within(dialog).getByLabelText("Reason"), own.reason);
    await userEvent.click(exempt);
    await waitFor(() => {
      expect(sent).toEqual({ reason: own.reason, expiryWarnings: true });
    });
    expect(to).toBe(secret.id);
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
    expect(more).toHaveFocus();
  });

  it("shows an exempt client secret with who, when and why, and offers to edit or remove it", async () => {
    let removed = "";
    server.use(
      handlers.removeClientSecretExemption((_, params) => {
        removed = params.clientSecretId ?? "";
      }),
    );
    await show([], {
      canExempt: true,
      appRegistration: {
        ...app,
        management: "exempt",
        exemptClientSecrets: 1,
        clientSecrets: [exemptSecret],
      },
    });
    expect(header().getByText("Exempt")).toBeVisible();
    await userEvent.click(tab(/^Client secrets/));
    expect(within(clientSecrets()).getByRole("status")).toHaveTextContent(
      /^1 client secret · 1 exempt$/,
    );
    const row = within(clientSecrets()).getByText("payroll-prod").closest("tr");
    if (!row) throw new Error("no row");
    expect(within(row).getByText("Exempt")).toBeVisible();
    expect(row).toHaveTextContent(new RegExp(`By Blake Member, .*2026: “${own.reason}”`));

    await userEvent.click(
      within(row).getByRole("button", { name: "Actions for the client secret payroll-prod" }),
    );
    expect(screen.getByRole("menuitem", { name: "Edit exemption…" })).toBeVisible();
    await userEvent.click(screen.getByRole("menuitem", { name: "Remove exemption…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove the exemption payroll-prod" });
    // The way out keeps it; removing isn't danger.
    expect(within(dialog).getByRole("button", { name: "Keep exemption" })).toBeVisible();
    await userEvent.click(within(dialog).getByRole("button", { name: "Remove exemption" }));
    await waitFor(() => {
      expect(removed).toBe(secret.id);
    });
  });

  it("exempts the whole app registration from the header's menu, and says so above the tabs", async () => {
    let sent: unknown;
    server.use(
      handlers.setAppRegistrationExemption(own, (r) => {
        void r.json().then((b: unknown) => {
          sent = b;
        });
      }),
    );
    await show([], { canExempt: true });
    await userEvent.click(
      header().getByRole("button", { name: `More actions for ${app.displayName}` }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Exempt this app registration…" }));
    const dialog = screen.getByRole("dialog", {
      name: `Exempt the app registration ${app.displayName}`,
    });
    expect(dialog).toHaveTextContent(/those added later too/);
    await userEvent.type(within(dialog).getByLabelText("Reason"), "The vendor rotates them.");
    await userEvent.click(within(dialog).getByRole("button", { name: "Exempt" }));
    await waitFor(() => {
      expect(sent).toEqual({ reason: "The vendor rotates them.", expiryWarnings: true });
    });
  });

  it("shows the app registration's own exemption whichever tab is open, and its client secrets take it from it", async () => {
    let removed = false;
    server.use(
      handlers.removeAppRegistrationExemption(() => {
        removed = true;
      }),
    );
    await show([], {
      canExempt: true,
      appRegistration: {
        ...app,
        management: "exempt",
        exemptClientSecrets: 1,
        exemption: own,
        clientSecrets: [{ ...secret, exemption: { ...own, inherited: true } }],
      },
    });
    const callout = screen.getByText("Exempt from management").closest("div");
    expect(callout?.parentElement).toHaveTextContent(
      new RegExp(`Since .*2026, by Blake Member: “${own.reason}”`),
    );
    await userEvent.click(tab(/^Client secrets/));
    expect(screen.getByText("Exempt from management")).toBeVisible();
    expect(within(clientSecrets()).getByText("With its app registration")).toBeVisible();
    // It can have its own as well, which then holds.
    await userEvent.click(
      within(clientSecrets()).getByRole("button", {
        name: "Actions for the client secret payroll-prod",
      }),
    );
    expect(screen.getByRole("menuitem", { name: "Exempt…" })).toBeVisible();
    await userEvent.keyboard("{Escape}");

    await userEvent.click(
      header().getByRole("button", { name: `More actions for ${app.displayName}` }),
    );
    expect(screen.getByRole("menuitem", { name: "Edit exemption…" })).toBeVisible();
    await userEvent.click(screen.getByRole("menuitem", { name: "Remove exemption…" }));
    await userEvent.click(
      within(
        screen.getByRole("dialog", { name: `Remove the exemption ${app.displayName}` }),
      ).getByRole("button", { name: "Remove exemption" }),
    );
    await waitFor(() => {
      expect(removed).toBe(true);
    });
  });

  it("turns expiry warnings off only once told what Lookout then leaves unsaid", async () => {
    let sent: unknown;
    server.use(
      handlers.setClientSecretExemption({ ...own, expiryWarnings: false }, (r) => {
        void r.json().then((b: unknown) => {
          sent = b;
        });
      }),
    );
    await show([], { canExempt: true });
    await userEvent.click(tab(/^Client secrets/));
    await userEvent.click(
      within(clientSecrets()).getByRole("button", {
        name: "Actions for the client secret payroll-prod",
      }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Exempt…" }));
    const dialog = screen.getByRole("dialog", { name: "Exempt the client secret payroll-prod" });
    const keep = within(dialog).getByRole("checkbox", { name: "Keep expiry warnings" });
    expect(keep).toBeChecked();
    expect(within(dialog).queryByText(/Lookout will say nothing/)).toBeNull();
    await userEvent.click(keep);
    expect(within(dialog).getByRole("status")).toHaveTextContent(
      /^Lookout will say nothing when it expires on .+\. No Expiry warning or Expired email/,
    );
    await userEvent.type(within(dialog).getByLabelText("Reason"), "Retiring it");
    await userEvent.click(within(dialog).getByRole("button", { name: "Exempt" }));
    await waitFor(() => {
      expect(sent).toEqual({ reason: "Retiring it", expiryWarnings: false });
    });
  });

  it("says when an exemption turns expiry warnings off, and its expiry is no warning", async () => {
    await show([], {
      canExempt: true,
      appRegistration: {
        ...app,
        management: "exempt",
        exemptClientSecrets: 1,
        clientSecrets: [
          { ...secret, exemption: { ...own, expiryWarnings: false, inherited: false } },
        ],
      },
    });
    await userEvent.click(tab(/^Client secrets/));
    const row = within(clientSecrets()).getByText("payroll-prod").closest("tr");
    if (!row) throw new Error("no row");
    expect(within(row).getByText("Expiry warnings off")).toBeVisible();
    // Outline, with no dot: a value, as a superseded one's is.
    const expiry = within(row).getByText("Expires in 20 days");
    expect(expiry.querySelector('[aria-hidden="true"]')).toBeNull();
    // Editing keeps what it was.
    await userEvent.click(
      within(row).getByRole("button", { name: "Actions for the client secret payroll-prod" }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Edit exemption…" }));
    const dialog = screen.getByRole("dialog", { name: "Edit the exemption payroll-prod" });
    expect(
      within(dialog).getByRole("checkbox", { name: "Keep expiry warnings" }),
    ).not.toBeChecked();
    expect(within(dialog).getByLabelText("Reason")).toHaveValue(own.reason);
  });

  it("words an expired client secret's exemption as one that has expired", async () => {
    const expired = { ...secret, endAt: new Date(Date.now() - 3 * 24 * 60 * 60_000).toISOString() };
    await show([], { canExempt: true, appRegistration: { ...app, clientSecrets: [expired] } });
    await userEvent.click(tab(/^Client secrets/));
    await userEvent.click(
      within(clientSecrets()).getByRole("button", {
        name: "Actions for the client secret payroll-prod",
      }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Exempt…" }));
    const dialog = screen.getByRole("dialog", { name: "Exempt the client secret payroll-prod" });
    expect(dialog).toHaveTextContent(
      "Lookout still counts it as expired on the Overview and in a digest.",
    );
    expect(dialog).not.toHaveTextContent(/before it expires/);
    await userEvent.click(within(dialog).getByRole("checkbox", { name: "Keep expiry warnings" }));
    expect(within(dialog).getByRole("status")).toHaveTextContent(
      /^Lookout will say nothing more of it: it expired on /,
    );
  });

  it("says, removing a client secret's own exemption, what holds after it", async () => {
    const both = {
      ...app,
      management: "exempt" as const,
      exemptClientSecrets: 1,
      exemption: own,
      clientSecrets: [exemptSecret],
    };
    await show([], { canExempt: true, appRegistration: both });
    await userEvent.click(tab(/^Client secrets/));
    await userEvent.click(
      within(clientSecrets()).getByRole("button", {
        name: "Actions for the client secret payroll-prod",
      }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Remove exemption…" }));
    const dialog = screen.getByRole("dialog", { name: "Remove the exemption payroll-prod" });
    // Its app registration's exemption covers it, so it isn't Partially managed.
    expect(dialog).toHaveTextContent(
      `${app.displayName}’s own exemption covers it from now on, with that exemption’s reason and expiry warnings.`,
    );
    expect(dialog).not.toHaveTextContent(/Partially managed/);
  });

  it("says what a whole app registration's exemption leaves warned about with warnings off", async () => {
    await show([], { canExempt: true });
    await userEvent.click(
      header().getByRole("button", { name: `More actions for ${app.displayName}` }),
    );
    await userEvent.click(screen.getByRole("menuitem", { name: "Exempt this app registration…" }));
    const dialog = screen.getByRole("dialog", {
      name: `Exempt the app registration ${app.displayName}`,
    });
    await userEvent.click(within(dialog).getByRole("checkbox", { name: "Keep expiry warnings" }));
    expect(within(dialog).getByRole("status")).toHaveTextContent(
      "Lookout will say nothing when its exempt client secrets expire. No Expiry warning or Expired email, and they aren’t counted on the Overview or in a digest. Client secrets with a Rotation binding aren’t affected, and one whose own exemption keeps expiry warnings still gets them.",
    );
  });

  it("offers nothing to those who may not exempt, nor on a client secret a binding has", async () => {
    await show([], {
      canExempt: false,
      appRegistration: { ...app, clientSecrets: [exemptSecret], exemptClientSecrets: 1 },
    });
    await userEvent.click(
      header().getByRole("button", { name: `More actions for ${app.displayName}` }),
    );
    expect(screen.queryByRole("menuitem", { name: /exempt/i })).toBeNull();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(tab(/^Client secrets/));
    expect(within(clientSecrets()).queryByRole("button", { name: /^Actions for/ })).toBeNull();
    // They still see who exempted it, and why.
    expect(clientSecrets()).toHaveTextContent(own.reason);
  });

  it("has no row menu on a client secret that's managed", async () => {
    await show([], {
      canExempt: true,
      appRegistration: { ...app, clientSecrets: [{ ...secret, managed: true }] },
    });
    await userEvent.click(tab(/^Client secrets/));
    expect(within(clientSecrets()).queryByRole("button", { name: /^Actions for/ })).toBeNull();
  });
});
