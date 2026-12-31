import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  ClientSecret,
  EntraTenant,
  ManagedClientSecret,
  OrganizationDefaults,
  RotationBinding,
} from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import {
  bindingValues,
  contoso,
  handlers,
  noLocks,
  organizationSources,
  selfRotation,
  testMeWithOrgs,
} from "../../test/handlers";
import { renderApp } from "../../test/render";
import { scheduleShapes } from "../../test/schedule";
import { server } from "../../test/server";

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

/** n days from now: a fixed date passes, and what the page says of it changes. */
const days = (n: number) => new Date(Date.now() + n * 24 * 60 * 60 * 1000).toISOString();

const secretId = "5c5c5c5c-0000-4000-8000-000000000001";
const payrollProd: ClientSecret = {
  id: secretId,
  keyId: "6d6d6d6d-0000-4000-8000-000000000001",
  displayName: "payroll-prod",
  hint: "abc",
  startAt: null,
  endAt: days(45),
  cleanupAt: null,
  managed: false,
  superseded: false,
  orphaned: false,
  exemption: null,
};

const app: AppRegistration = {
  id: "c1c1c1c1-0000-4000-8000-000000000001",
  entraTenantId: tenant.tenantId,
  objectId: "d1d1d1d1-0000-4000-8000-000000000001",
  appId: "e1e1e1e1-0000-4000-8000-000000000001",
  displayName: "Contoso Payroll API",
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
  nextExpiryAt: days(45),
  clientSecrets: [payrollProd],
  certificates: [],
};

const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const superseded: ManagedClientSecret = {
  keyId: "6d6d6d6d-0000-4000-8000-000000000001",
  clientSecretId: secretId,
  displayName: "payroll-prod",
  hint: "abc",
  endAt: days(45),
  cleanupAt: days(45),
  addedAt: "2026-11-16T09:59:00Z",
  supersededAt: "2026-11-16T10:00:00Z",
  cleanupQueued: false,
  cleanupError: null,
  interruptedRotation: false,
};

const binding: RotationBinding = {
  id: "b1b1b1b1-0000-4000-8000-000000000001",
  appRegistrationId: app.id,
  registeredVault: null,
  vaultUri: "https://contoso-payments.vault.azure.net/",
  keyVaultSecretName: "contoso-payroll-api-client-secret",
  ...bindingValues(),
  extraRecipients: [],
  blockedExtraRecipients: [],
  state: "active",
  failingSince: null,
  brokenAt: null,
  pausedAt: null,
  consecutiveFailures: 0,
  lastError: null,
  lastAttemptAt: null,
  lastRotatedAt: "2026-11-16T10:00:00Z",
  rotationQueued: false,
  rotation: null,
  currentClientSecret: {
    keyId: "7f7f7f7f-0000-4000-8000-000000000001",
    clientSecretId: "5c5c5c5c-0000-4000-8000-000000000002",
    displayName: "Lookout: contoso-payroll-api-client-secret 2026-11-16",
    hint: "xyz",
    endAt: days(180),
    cleanupAt: null,
    addedAt: "2026-11-16T10:00:00Z",
    supersededAt: null,
    cleanupQueued: false,
    cleanupError: null,
    interruptedRotation: false,
  },
  awaitingFirstClientSecret: false,
  interruptedClientSecrets: 0,
  pendingClientSecrets: 0,
  keyVaultSecretWritten: true,
  supersededClientSecrets: [superseded],
  note: emptyNote,
  warning: null,
  createdAt: "2026-11-16T09:59:00Z",
  updatedAt: "2026-11-16T10:00:00Z",
};

function detail(over: Partial<AppRegistrationDetail> = {}): AppRegistrationDetail {
  return {
    appRegistration: app,
    note: emptyNote,
    clientSecretNotes: [],
    canEditNotes: true,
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

function useOrg(defaults: OrganizationDefaults = builtinDefaults()) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    ...handlers.requests(),
    handlers.orgDefaults(defaults),
    handlers.teamRotationDefaults(),
    handlers.teamKeyVaults([]),
  );
}

const kvName = binding.keyVaultSecretName;
// Its name where its vault isn't in view: its vault's host first, as it's
// on an unregistered vault (ui-review-at-scale.md §5.8).
const kvHost = "contoso-payments.vault.azure.net";
const kvLabel = `${kvHost} / contoso-payroll-api-client-secret`;

/** The five numbers a new binding has under the built-in defaults. */
const builtin = bindingValues().schedule;

/** The app registration's page, with these bindings, and the first one's row. */
async function showRow(bindings: RotationBinding[], over: Partial<AppRegistrationDetail> = {}) {
  server.use(handlers.appRegistration(detail({ bindings, ...over })));
  renderApp(`/o/contoso/app-registrations/${app.id}`);
  return rowOf(bindings[0]?.keyVaultSecretName ?? "");
}

/** The row of the binding to a Key Vault secret. */
async function rowOf(name: string) {
  // Its link is named by the Key Vault secret's name, then its vault.
  const row = (
    await screen.findByRole("link", { name: (accessible) => accessible.startsWith(`${name}, `) })
  ).closest("tr");
  if (!row) throw new Error(`no row for ${name}`);
  return row;
}

/** The binding's own page, and its main column and rail. */
async function showPage(b: RotationBinding, over: Partial<AppRegistrationDetail> = {}) {
  server.use(
    handlers.appRegistration(detail({ bindings: [b], ...over })),
    handlers.rotationBinding(b),
  );
  renderApp(`/o/contoso/app-registrations/${app.id}/bindings/${b.id}`);
  await screen.findByRole("heading", {
    level: 1,
    name: (heading) => heading.endsWith(` ${b.keyVaultSecretName}`),
  });
  return screen.getByRole("main");
}

/** What a binding's page says beside a term. */
function said(main: HTMLElement, term: string) {
  return within(main).getByText(term, { selector: "dt" }).nextElementSibling;
}

/** Chooses from a row's menu. */
async function choose(row: HTMLElement, item: string) {
  await userEvent.click(within(row).getByRole("button", { name: /^More actions for / }));
  await userEvent.click(screen.getByRole("menuitem", { name: item }));
}

/** What the page says an action did, above the table, with the status line under it. */
async function done(text: RegExp | string) {
  await waitFor(() => {
    expect(screen.getAllByRole("status")[0]).toHaveTextContent(text);
  });
}

describe("creating a Rotation binding", () => {
  it("starts from the Team's defaults, checks it as people type, and sends only the overrides", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.teamKeyVaults([], true, {
        defaultVault: {
          registeredVault: null,
          vaultUri: "https://contoso-payments.vault.azure.net/",
        },
      }),
      handlers.appRegistration(detail()),
      // The API answers with it as saved, with the name typed.
      handlers.createRotationBinding(
        { ...binding, keyVaultSecretName: "payroll-client-secret", rotationQueued: true },
        (r) => {
          void r
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const field = (name: string) =>
      within(form).getByLabelText(name, { selector: "input, select, textarea" });

    // The Team's default Key Vault is where it starts; the name comes from
    // the app registration's, and nothing pre-fills the extra addresses.
    expect(field("Vault URI")).toHaveValue("https://contoso-payments.vault.azure.net/");
    expect(field("Key Vault secret name")).toHaveValue("contoso-payroll-api-client-secret");
    expect(field("Heads-up email")).toHaveValue("40");
    expect(field("Rotation")).toHaveValue("30");
    expect(field("Extra addresses")).toHaveValue("");
    await userEvent.clear(field("Heads-up email"));
    await userEvent.type(field("Heads-up email"), "45");
    await userEvent.type(field("Extra addresses"), "oncall@contoso.example");

    // Inline validation, with the same rules as the API.
    await userEvent.clear(field("Rotation"));
    await userEvent.type(field("Rotation"), "50");
    expect(form).toHaveTextContent(
      "must go out before the rotation: more than 50 days before expiry",
    );
    const submit = within(form).getByRole("button", { name: "Create and rotate" });
    expect(submit).toBeDisabled();
    await userEvent.clear(field("Rotation"));
    await userEvent.type(field("Rotation"), "30");
    await userEvent.clear(field("Key Vault secret name"));
    await userEvent.type(field("Key Vault secret name"), "bad_name");
    expect(form).toHaveTextContent("Use 1 to 127 letters, digits and hyphens");
    await userEvent.clear(field("Key Vault secret name"));
    await userEvent.type(field("Key Vault secret name"), "payroll-client-secret");

    // The Entra tenant's policy limits client secrets to 365 days.
    await userEvent.clear(field("Lifetime"));
    await userEvent.type(field("Lifetime"), "366");
    expect(form).toHaveTextContent("limits client secrets to 365 days");
    await userEvent.clear(field("Lifetime"));
    await userEvent.type(field("Lifetime"), "180");

    expect(submit).toBeEnabled();
    await userEvent.click(submit);
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Created contoso-payments.vault.azure.net / payroll-client-secret. Lookout rotates its client secret into the vault now; its page says when the value is written.",
    );
    expect(sent).toEqual([
      {
        vaultUri: "https://contoso-payments.vault.azure.net/",
        keyVaultSecretName: "payroll-client-secret",
        schedule: { ...builtin, headsUpOffsetDays: 45 },
        extraRecipients: ["oncall@contoso.example"],
        clientSecretId: secretId,
        adoptCurrentValue: false,
      },
    ]);
  });

  it("starts with the Team's defaults, says where one differs, and sends all five numbers", async () => {
    const sent: { schedule?: unknown }[] = [];
    useOrg();
    server.use(
      handlers.teamRotationDefaults({
        own: { rotationThresholdDays: 21, lifetimeDays: 365 },
        effective: {
          ...organizationSources(),
          lifetimeDays: { days: 365, source: "team", lockedBy: null },
          rotationThresholdDays: { days: 21, source: "team", lockedBy: null },
        },
      }),
      handlers.appRegistration(detail()),
      handlers.createRotationBinding({ ...binding, rotationQueued: true }, (r) => {
        void r
          .clone()
          .json()
          .then((b: { schedule?: unknown }) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const field = (name: string) =>
      within(form).getByLabelText(name, { selector: "input, select, textarea" });

    expect(field("Rotation")).toHaveValue("21");
    expect(field("Lifetime")).toHaveValue("365");
    // The Organization's, where the Team sets none.
    expect(field("Heads-up email")).toHaveValue("40");
    // Nothing says where a value comes from: every one is the binding's.
    expect(field("Heads-up email")).toHaveAccessibleDescription(/a rotation is coming\.\s*$/);
    expect(form).not.toHaveTextContent(/New bindings use|Organization default/);
    expect(scheduleShapes(form)).toEqual({
      created: "filled",
      headsUp: "filled",
      rotation: "filled",
      deletionWarning: "filled",
      gracePeriod: "filled",
    });

    await userEvent.clear(field("Deletion warning email"));
    await userEvent.type(field("Deletion warning email"), "10");
    expect(field("Deletion warning email")).toHaveAccessibleDescription(
      /New bindings use 15 days\.\s*$/,
    );
    await userEvent.clear(field("Rotation"));
    await userEvent.type(field("Rotation"), "25");
    expect(field("Rotation")).toHaveAccessibleDescription(/New bindings use 21 days\.\s*$/);

    // Each link puts what a new binding has in the box, and is named for it.
    const links = () => within(form).queryAllByRole("button", { name: /^Use \d/ });
    expect(links().map((b) => [b.textContent, b.getAttribute("aria-label")])).toEqual([
      ["Use 21 days", "Use 21 days for the Rotation"],
      ["Use 15 days", "Use 15 days for the Deletion warning email"],
    ]);
    await userEvent.click(links()[1] as HTMLElement);
    expect(field("Deletion warning email")).toHaveValue("15");
    expect(field("Deletion warning email")).toHaveFocus();
    await userEvent.click(links()[0] as HTMLElement);
    expect(field("Rotation")).toHaveValue("21");
    expect(links()).toEqual([]);

    await userEvent.clear(field("Rotation"));
    expect(field("Rotation")).toHaveAccessibleDescription(/Enter a whole number of days\./);
    await userEvent.type(field("Rotation"), "25");
    await userEvent.clear(field("Deletion warning email"));
    await userEvent.type(field("Deletion warning email"), "10");
    expect(field("Grace period")).toHaveValue("0");
    // It's true with a grace period and without.
    const deletes = "until it expires, and Lookout deletes it after that.";
    expect(form).toHaveTextContent(deletes);
    await userEvent.clear(field("Grace period"));
    await userEvent.type(field("Grace period"), "3");
    expect(form).toHaveTextContent(deletes);
    await userEvent.type(field("Vault URI"), "https://contoso-payments.vault.azure.net/");
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await screen.findByRole("status");
    expect(sent.map((b) => b.schedule)).toEqual([
      {
        lifetimeDays: 365,
        headsUpOffsetDays: 40,
        rotationThresholdDays: 25,
        deletionWarningOffsetDays: 10,
        gracePeriodDays: 3,
      },
    ]);
  });

  it("holds a value the Team Locks, linking a Team owner to the Team's defaults", async () => {
    const sent: { schedule?: unknown }[] = [];
    useOrg();
    server.use(
      handlers.teamRotationDefaults({
        own: { rotationThresholdDays: 21 },
        locked: { ...noLocks(), rotationThresholdDays: true },
        effective: {
          ...organizationSources(),
          rotationThresholdDays: { days: 21, source: "team", lockedBy: "team" },
        },
        canManage: true,
      }),
      handlers.appRegistration(detail()),
      handlers.createRotationBinding({ ...binding, rotationQueued: true }, (r) => {
        void r
          .clone()
          .json()
          .then((b: { schedule?: unknown }) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const threshold = within(form).getByRole("textbox", { name: "Rotation" });
    expect(threshold).toBeDisabled();
    expect(threshold).toHaveValue("21");
    expect(scheduleShapes(form)).toMatchObject({ rotation: "lock" });
    expect(within(form).queryByRole("button", { name: /^Use \d/ })).toBeNull();
    const link = within(form).getByRole("link", { name: `${app.teamName ?? ""} Team’s defaults` });
    expect(link).toHaveAttribute("href", `/o/contoso/teams/${app.teamId ?? ""}?tab=defaults`);
    expect(form).toHaveTextContent(`Locked by the ${app.teamName ?? ""} Team’s defaults.`);
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Create and rotate" }));
    await screen.findByRole("status");
    expect(sent.map((b) => b.schedule)).toEqual([{ ...builtin, rotationThresholdDays: 21 }]);
  });

  it("says who Locks a value, without a link, to a Team member", async () => {
    useOrg();
    server.use(
      handlers.teamRotationDefaults({
        own: { rotationThresholdDays: 21 },
        locked: { ...noLocks(), rotationThresholdDays: true },
        effective: {
          ...organizationSources(),
          rotationThresholdDays: { days: 21, source: "team", lockedBy: "team" },
        },
        canManage: false,
      }),
      handlers.appRegistration(detail()),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    expect(form).toHaveTextContent(`Locked by the ${app.teamName ?? ""} Team’s defaults.`);
    expect(within(form).queryByRole("link", { name: /defaults/ })).toBeNull();
  });

  it("disables Locked defaults, and shows the API's Key Vault pre-check failure", async () => {
    const defaults = builtinDefaults();
    defaults.rotationThreshold = { days: 30, locked: true };
    useOrg(defaults);
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBindingFails(
        502,
        "key_vault_firewall",
        "Lookout checked the vault before saving, and the check failed. The vault firewall/public access blocks Lookout.",
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    expect(within(form).getByRole("textbox", { name: "Rotation" })).toBeDisabled();
    expect(form).toHaveTextContent("Locked by the Organization defaults.");
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByLabelText(/This vault already holds its value/));
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));
    expect(await within(form).findByRole("alert")).toHaveTextContent(
      "vault firewall/public access blocks Lookout",
    );
  });

  it("explains why it can't, rather than offering to", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail({ appRegistration: { ...app, writeAccess: false } })),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    expect(await screen.findByText(/connection can’t create client secrets/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();
  });
});

describe("creating a Rotation binding with a new client secret", () => {
  /** A binding created with a new client secret, before its first rotation. */
  const fresh: RotationBinding = {
    ...binding,
    lastRotatedAt: null,
    rotationQueued: true,
    currentClientSecret: null,
    awaitingFirstClientSecret: true,
    supersededClientSecrets: [],
  };

  it("offers a new client secret beside the existing ones, and sends no client secret with it", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBinding(fresh, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const choice = within(form).getByRole("radiogroup", { name: "Client secret" });

    // An existing one to start, as there's an unmanaged one: the select and
    // the adopt checkbox are in its row.
    const existingRow = within(choice).getByRole("radio", { name: "An existing client secret" });
    const newRow = within(choice).getByRole("radio", { name: "A new client secret" });
    expect(existingRow).toBeChecked();
    expect(existingRow).toBeEnabled();
    expect(within(choice).getByLabelText("The client secret to start from")).toHaveValue(secretId);
    expect(within(choice).getByLabelText(/This vault already holds its value/)).not.toBeChecked();
    expect(within(form).getByRole("button", { name: "Create and rotate" })).toBeInTheDocument();

    // A new one: nothing to choose or adopt, and nothing rotated.
    await userEvent.click(newRow);
    expect(newRow).toBeChecked();
    expect(within(choice).queryByLabelText("The client secret to start from")).toBeNull();
    expect(within(form).queryByLabelText(/already holds/)).toBeNull();
    expect(existingRow).toHaveAccessibleDescription("One of its 1 unmanaged client secret.");
    expect(newRow).toHaveAccessibleDescription(
      "Lookout creates a client secret and writes its value to the vault. The client secrets on the app registration now aren’t changed, and stay unmanaged.",
    );
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));
    expect(await screen.findByRole("status")).toHaveTextContent(
      `Created ${kvLabel}. Lookout is creating its first client secret; its page says when the value is in the vault.`,
    );
    expect(sent).toEqual([
      {
        vaultUri: "https://contoso-payments.vault.azure.net/",
        keyVaultSecretName: "contoso-payroll-api-client-secret",
        schedule: builtin,
        extraRecipients: [],
        startFrom: "new",
        adoptCurrentValue: false,
      },
    ]);
  });

  it("starts with a new client secret when there's no unmanaged one to bind", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({ appRegistration: { ...app, clientSecrets: [{ ...payrollProd, managed: true }] } }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const existing = within(form).getByRole("radio", { name: "An existing client secret" });
    expect(existing).toBeDisabled();
    expect(existing).toHaveAccessibleDescription(
      "This app registration has no unmanaged client secret.",
    );
    expect(within(form).getByRole("radio", { name: "A new client secret" })).toBeChecked();
    expect(form).not.toHaveTextContent("Every client secret already belongs");
    expect(within(form).getByRole("button", { name: "Create" })).toBeInTheDocument();
  });

  it("sends a new client secret, as it shows, once the last unmanaged one is bound while it's open", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBinding(fresh, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    const { queryClient } = renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    expect(within(form).getByRole("radio", { name: "An existing client secret" })).toBeChecked();

    // Someone else binds payroll-prod, and the page reloads behind the dialog.
    server.use(
      handlers.appRegistration(
        detail({ appRegistration: { ...app, clientSecrets: [{ ...payrollProd, managed: true }] } }),
      ),
    );
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "app-registrations"] });
    await waitFor(() => {
      expect(within(form).getByRole("radio", { name: "A new client secret" })).toBeChecked();
    });
    expect(within(form).getByRole("radio", { name: "An existing client secret" })).toBeDisabled();
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));
    await screen.findByRole("status");
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ startFrom: "new", adoptCurrentValue: false });
    expect(sent[0]).not.toHaveProperty("clientSecretId");
  });

  it("says when it overwrites a Key Vault secret Lookout didn't write", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBindingOverExisting(fresh, (b) => sent.push(b)),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    await userEvent.click(within(form).getByRole("radio", { name: "A new client secret" }));
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));
    expect(
      await within(form).findByText(
        "The Key Vault secret contoso-payroll-api-client-secret already exists in this vault, and Lookout didn’t write it. Lookout overwrites it once the new client secret is ready, about 10 minutes after creating it, and again at every rotation, so whatever reads it now will get that instead.",
      ),
    ).toBeInTheDocument();
    await userEvent.click(within(form).getByLabelText("Overwrite the existing Key Vault secret"));
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Created");
    expect(sent[1]).toMatchObject({ overwriteExisting: true, startFrom: "new" });
    expect(sent[1]).not.toHaveProperty("clientSecretId");
  });

  it("shows a binding awaiting its first client secret in its row and on its page", async () => {
    useOrg();
    const row = await showRow([fresh]);
    expect(row).toHaveTextContent("None yet");
    expect(row).toHaveTextContent("Its first client secret is on its way");
    expect(row).not.toHaveTextContent("No current client secret");
  });

  it("says on its page that a first rotation that failed left nothing in the vault", async () => {
    useOrg();
    const failed: RotationBinding = {
      ...fresh,
      consecutiveFailures: 1,
      lastAttemptAt: "2026-11-16T10:14:00Z",
      lastError:
        "Microsoft Graph didn't create the client secret. Lookout tries again. Graph said: 400 Request_BadRequest: <b>2</b> is the limit.",
    };
    const main = await showPage(failed);
    expect(main.querySelector("header")).toHaveTextContent("No client secret yet");
    expect(main).toHaveTextContent(
      "This Rotation binding has no client secret yet. Force a rotation once the cause below is fixed.",
    );
    // Graph's words, as text.
    expect(main).toHaveTextContent(
      "Last rotation failed: Microsoft Graph didn't create the client secret. Lookout tries again. Graph said: 400 Request_BadRequest: <b>2</b> is the limit.",
    );
    expect(main).toHaveTextContent("Its first rotation failed. Lookout tries again.");
  });
});

describe("binding an existing Key Vault secret", () => {
  it("warns, and asks to confirm overwriting it, when Lookout didn't write it", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBindingOverExisting(
        { ...binding, warning: "Lookout hasn't written to this Key Vault secret yet." },
        (b) => sent.push(b),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(within(form).getByLabelText(/This vault already holds its value/));
    expect(form).toHaveTextContent("write permission is verified only at the first rotation");
    await userEvent.click(within(form).getByRole("button", { name: "Create" }));

    expect(await within(form).findByText(/already exists in this vault/)).toBeInTheDocument();
    const create = within(form).getByRole("button", { name: "Create" });
    expect(create).toBeDisabled();
    await userEvent.click(within(form).getByLabelText("Overwrite the existing Key Vault secret"));
    await userEvent.click(create);
    expect(await screen.findByRole("status")).toHaveTextContent("Created");
    expect(sent).toHaveLength(2);
    expect(sent[0]).not.toHaveProperty("overwriteExisting");
    expect(sent[1]).toMatchObject({ overwriteExisting: true, adoptCurrentValue: true });
  });
});

describe("a Rotation binding", () => {
  it("says on its page what a new binding uses, beside only the values that differ", async () => {
    useOrg();
    const main = await showPage({
      ...binding,
      ...bindingValues(
        { lifetimeDays: 180, deletionWarningOffsetDays: 10, headsUpOffsetDays: 60 },
        {
          lifetimeDays: { days: 90, lockedBy: "organization" },
          rotationThresholdDays: { days: 45, lockedBy: "team" },
          headsUpOffsetDays: { days: 60, lockedBy: "organization" },
        },
      ),
    });
    const details = within(main).getByRole("heading", { name: "Details" }).closest("section");
    if (!details) throw new Error("no Details card");
    const names = [
      "Lifetime",
      "Heads-up email",
      "Rotation",
      "Deletion warning email",
      "Grace period",
    ];
    expect(names.map((name) => said(details, name)?.textContent)).toEqual([
      "180 daysNew bindings use 90 days, Locked by the Organization.",
      // One that's the Lock's has nothing to say.
      "60 days before expiry",
      "30 days before expiryNew bindings use 45 days, Locked by Payments.",
      "10 days before expiryNew bindings use 15 days.",
      "0 days after expiry",
    ]);
  });

  it("is a row, and forces a rotation from its menu", async () => {
    const forced: string[] = [];
    useOrg();
    server.use(
      handlers.forceRotation({ ...binding, rotationQueued: true }, (_, p) =>
        forced.push(p.bindingId ?? ""),
      ),
    );
    const row = await showRow([binding]);
    expect(within(row).getByRole("link", { name: `${kvName}, ${kvHost}` })).toHaveAttribute(
      "href",
      `/o/contoso/app-registrations/${app.id}/bindings/${binding.id}`,
    );
    expect(row).toHaveTextContent(/Active.*Next .*Expires in \d+ days/);
    await choose(row, "Force rotation…");
    // It asks first.
    const confirm = screen.getByRole("dialog", { name: `Force a rotation ${kvLabel}` });
    expect(forced).toEqual([]);
    await userEvent.click(within(confirm).getByRole("button", { name: "Force rotation" }));
    await done(`${kvLabel}: Rotation queued.`);
    expect(confirm).not.toBeInTheDocument();
    expect(forced).toEqual([binding.id]);
  });

  it("shows its current and superseded client secrets on its page", async () => {
    useOrg();
    const main = await showPage(binding);
    const table = within(main).getByRole("table", { name: `Client secrets of ${kvLabel}` });
    const [, current, old] = within(table).getAllByRole("row");
    expect(current).toHaveTextContent(`Lookout: ${kvName} 2026-11-16`);
    expect(old).toHaveTextContent("payroll-prod");
    expect(main).toHaveTextContent("Active");
  });

  /** The binding's page, with over. */
  function bindingPage(over: Partial<RotationBinding> = {}) {
    return showPage({ ...binding, ...over });
  }
  /** The current client secret, expiring in n days. */
  function current(n: number): ManagedClientSecret {
    return { ...superseded, supersededAt: null, endAt: days(n), cleanupAt: null };
  }
  const restart = "restart apps reading the vault at startup.";
  const supersededRow = (main: HTMLElement) =>
    within(within(main).getByRole("table", { name: `Client secrets of ${kvLabel}` }))
      .getAllByRole("row")
      .at(-1);

  it("says when it next rotates, and until when a superseded client secret works", async () => {
    useOrg();
    const expiring = current(40);
    const main = await bindingPage({
      currentClientSecret: expiring,
      supersededClientSecrets: [
        { ...superseded, keyId: "older", endAt: days(20), cleanupAt: days(20) },
      ],
    });
    // 30 days before it expires, which its Details say, not this.
    const rotation = said(main, "Next rotation");
    expect(rotation).not.toHaveTextContent(/before expiry/);
    expect(rotation?.querySelector("time")?.getAttribute("datetime")).toBe(
      new Date(Date.parse(expiring.endAt ?? "") - 30 * 24 * 60 * 60 * 1000).toISOString(),
    );
    expect(said(main, "Last rotated")?.querySelector("time")).toBeInTheDocument();
    expect(supersededRow(main)).toHaveTextContent(/Cleanup in 20 days/);
    expect(supersededRow(main)).toHaveTextContent(/Works until/);
    expect(supersededRow(main)).toHaveTextContent(restart);
  });

  it("asks for no restart once the superseded client secret has stopped working", async () => {
    useOrg();
    const main = await bindingPage({
      currentClientSecret: current(29),
      supersededClientSecrets: [
        { ...superseded, endAt: days(-1), cleanupAt: days(-1) },
        // Gone from Entra already, so it doesn't work either.
        { ...superseded, keyId: "8d8d8d8d-0000-4000-8000-000000000001", clientSecretId: null },
      ],
    });
    expect(said(main, "Next rotation")).toHaveTextContent(/^Due now/);
    expect(said(main, "Last rotated")?.querySelector("time")).toBeInTheDocument();
    expect(main).not.toHaveTextContent(/Works until/);
    expect(main).not.toHaveTextContent(restart);
  });

  it("says one that has expired waits for its grace period, and that Clean up doesn't", async () => {
    useOrg();
    const main = await bindingPage({
      currentClientSecret: current(29),
      supersededClientSecrets: [{ ...superseded, endAt: days(-1), cleanupAt: days(3) }],
    });
    expect(supersededRow(main)).toHaveTextContent(/Cleanup in 3 days/);
    expect(supersededRow(main)).toHaveTextContent(/daysExpired /);
    expect(supersededRow(main)).not.toHaveTextContent(/Works until/);
    await userEvent.click(within(main).getByRole("button", { name: /^Clean up / }));
    expect(await screen.findByRole("dialog")).toHaveAccessibleDescription(
      /now, without waiting for its grace period\. It has expired/,
    );
  });

  it("says it's queued, and asks for no restart until it has rotated", async () => {
    useOrg();
    const main = await bindingPage({
      rotationQueued: true,
      supersededClientSecrets: [{ ...superseded, endAt: days(20), cleanupAt: days(20) }],
    });
    expect(said(main, "Next rotation")).toHaveTextContent(/^Queued/);
    expect(said(main, "Last rotated")?.querySelector("time")).toBeInTheDocument();
    expect(main).toHaveTextContent(/Works until/);
    expect(main).not.toHaveTextContent(restart);
  });

  it("doesn't say until when a client secret works that's about to be cleaned up", async () => {
    useOrg();
    const main = await bindingPage({
      supersededClientSecrets: [
        { ...superseded, endAt: days(20), cleanupAt: days(20), cleanupQueued: true },
      ],
    });
    expect(main).not.toHaveTextContent(/Works until/);
    expect(main).not.toHaveTextContent(restart);
  });

  it("asks for no restart while it's failing, when the vault may hold another value", async () => {
    useOrg();
    const main = await bindingPage({
      state: "failing",
      supersededClientSecrets: [{ ...superseded, endAt: days(20), cleanupAt: days(20) }],
    });
    expect(main).toHaveTextContent(/Works until/);
    expect(main).not.toHaveTextContent(restart);
  });

  it.each([
    // Deleted in Entra: none of its client secrets works.
    { state: "paused" as const, next: "Not scheduled while paused", works: false },
    // The vault's value doesn't work, so a restart wouldn't help.
    { state: "broken" as const, next: "Not scheduled while Broken", works: true },
  ])("schedules no rotation, and asks for no restart, while $state", async (c) => {
    useOrg();
    const main = await bindingPage({
      state: c.state,
      supersededClientSecrets: [{ ...superseded, endAt: days(20), cleanupAt: days(20) }],
    });
    expect(said(main, "Next rotation")).toHaveTextContent(c.next);
    if (c.works) expect(main).toHaveTextContent(/Works until/);
    else expect(main).not.toHaveTextContent(/Works until/);
    expect(main).not.toHaveTextContent(restart);
  });

  const unscheduled = [
    {
      name: "its values don't fit",
      over: { invalidReason: "The Lifetime is over the Entra tenant’s limit." },
      next: "Can’t rotate until",
    },
    {
      name: "it has no current client secret",
      over: { currentClientSecret: null },
      next: "Not scheduled: no current client secret",
    },
    {
      name: "its current client secret never expires",
      over: {
        currentClientSecret: { ...superseded, supersededAt: null, endAt: null, cleanupAt: null },
      },
      next: "Not scheduled: its current client secret never expires",
    },
  ];

  it.each(unscheduled)("says so on its page when $name", async ({ over, next }) => {
    useOrg();
    expect(said(await bindingPage(over), "Next rotation")).toHaveTextContent(next);
  });

  it.each(unscheduled)("says so on its row when $name", async ({ over, next }) => {
    useOrg();
    expect(await showRow([{ ...binding, ...over }])).toHaveTextContent(next);
  });

  it("marks an extra address outside the allowed domains Blocked", async () => {
    useOrg();
    const main = await showPage({
      ...binding,
      extraRecipients: ["oncall@contoso.example", "vendor@fabrikam.example"],
      blockedExtraRecipients: ["vendor@fabrikam.example"],
    });
    const list = within(main).getByRole("list", {
      name: `Extra addresses of ${kvLabel}`,
    });
    expect(
      within(list).getByRole("listitem", { name: "oncall@contoso.example" }),
    ).not.toHaveTextContent("Blocked");
    expect(
      within(list).getByRole("listitem", { name: "vendor@fabrikam.example" }),
    ).toHaveTextContent("vendor@fabrikam.exampleBlocked: domain not allowed");
    expect(main).toHaveTextContent(/Gets nothing: its domain isn’t one of the allowed domains/);
  });

  /** Its page's Edit dialog, open, and what the dialog sends. */
  async function openEdit(b: RotationBinding) {
    const sent: { schedule?: unknown }[] = [];
    server.use(
      handlers.appRegistration(detail({ bindings: [b] })),
      handlers.rotationBinding(b),
      handlers.saveRotationBinding(b, (r) => {
        void r
          .clone()
          .json()
          .then((body: { schedule?: unknown }) => sent.push(body));
      }),
    );
    const { queryClient } = renderApp(`/o/contoso/app-registrations/${app.id}/bindings/${b.id}`);
    await userEvent.click(await screen.findByRole("button", { name: `Edit ${kvLabel}` }));
    const form = await screen.findByRole("form", { name: `Edit ${kvLabel}` });
    return { form, sent, queryClient };
  }

  it("keeps its own number for a value Locked while its dialog is open, and what was typed once it's unlocked", async () => {
    useOrg();
    const { form, sent, queryClient } = await openEdit(binding);
    const field = (name: string) =>
      within(form).getByLabelText(name, { selector: "input, select, textarea" });
    const links = () =>
      within(form)
        .queryAllByRole("button", { name: /^Use \d/ })
        .map((b) => b.textContent);
    const point = (key: string) => form.querySelector(`[data-point-name="${key}"]`)?.textContent;
    await userEvent.clear(field("Rotation"));
    await userEvent.type(field("Rotation"), "28");
    expect(links()).toEqual(["Use 30 days"]);

    // An Organization admin Locks both, and the defaults reload behind it.
    const locked = builtinDefaults();
    locked.rotationThreshold = { days: 25, locked: true };
    locked.lifetime = { ...locked.lifetime, days: 365, locked: true };
    const reload = async (defaults: OrganizationDefaults) => {
      server.use(handlers.orgDefaults(defaults));
      await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "defaults"] });
    };
    await reload(locked);
    await waitFor(() => {
      expect(field("Rotation")).toBeDisabled();
    });
    expect(field("Rotation")).toHaveValue("30");
    expect(point("rotation")).toBe("Rotates30 days");
    expect(field("Rotation")).toHaveAccessibleDescription(
      /New bindings use 25 days, Locked by the Organization defaults\. This binding can keep 30 days\./,
    );
    expect(field("Lifetime")).toHaveValue("180");
    expect(scheduleShapes(form)).toMatchObject({ created: "lock", rotation: "lock" });
    expect(links()).toEqual(["Use 365 days", "Use 25 days"]);

    // Unlocked again, what was typed is back.
    await reload(builtinDefaults());
    await waitFor(() => {
      expect(field("Rotation")).toBeEnabled();
    });
    expect(field("Rotation")).toHaveValue("28");
    expect(field("Lifetime")).toHaveValue("180");

    // Locked, it saves the number it had, or the Lock's once that's chosen.
    await reload(locked);
    await waitFor(() => {
      expect(field("Rotation")).toBeDisabled();
    });
    const save = within(form).getByRole("button", { name: "Save" });
    expect(save).toBeEnabled();
    await userEvent.click(
      within(form).getByRole("button", { name: "Use 365 days for the Lifetime" }),
    );
    expect(field("Lifetime")).toHaveValue("365");
    expect(field("Lifetime")).toBeDisabled();
    // Its box can't have the focus, so what says it's Locked does.
    expect(document.activeElement).toHaveTextContent(/^Locked by the Organization defaults\.$/);
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent.map((body) => body.schedule)).toEqual([{ ...builtin, lifetimeDays: 365 }]);
    });
  });

  describe("refused for a value Locked since its dialog opened", () => {
    const refusal = (who: string, ask: string) => ({
      field: "rotationThresholdDays",
      rule: "locked" as const,
      message: `${who} lock the rotation to 21 days before expiry. Leave it at 21 days, or ask ${ask} to unlock it.`,
    });
    const byTeam = refusal("The Payments Team's defaults", "a Team owner");
    const byOrganization = refusal("The Organization defaults", "an Organization admin");
    /** Types 28 in Rotation, and saves, which the API refuses. */
    const refuse = async (
      form: HTMLElement,
      button: string,
      violation: ReturnType<typeof refusal>,
    ) => {
      server.use(...handlers.refuseRotationBindingOnce([violation]));
      const rotation = within(form).getByRole("textbox", { name: "Rotation" });
      const save = within(form).getByRole("button", { name: button });
      await userEvent.clear(rotation);
      await userEvent.type(rotation, "28");
      await userEvent.click(save);
      await waitFor(() => {
        expect(rotation).toHaveAccessibleDescription(/Leave it at 21 days/);
      });
      expect(rotation).toBeInvalid();
      return { rotation, save };
    };

    it("saves once it's the Lock's number, as the message says", async () => {
      const sent: { schedule?: unknown }[] = [];
      useOrg();
      server.use(
        handlers.teamKeyVaults([], true, {
          defaultVault: { registeredVault: null, vaultUri: binding.vaultUri },
        }),
        handlers.appRegistration(detail()),
        handlers.createRotationBinding(binding, (r) => {
          void r
            .clone()
            .json()
            .then((body: { schedule?: unknown }) => sent.push(body));
        }),
      );
      renderApp(`/o/contoso/app-registrations/${app.id}`);
      await userEvent.click(
        await screen.findByRole("button", { name: "Create a Rotation binding" }),
      );
      const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
      const { rotation, save } = await refuse(form, "Create and rotate", byTeam);

      await userEvent.clear(rotation);
      await userEvent.type(rotation, "21");
      expect(rotation).toBeValid();
      expect(form).not.toHaveTextContent("Leave it at 21 days");
      await userEvent.click(save);
      await waitFor(() => {
        expect(sent.map((body) => body.schedule)).toEqual([
          { ...builtin, rotationThresholdDays: 21 },
        ]);
      });
    });

    it("saves once the link has put it back", async () => {
      useOrg();
      const { form, sent } = await openEdit(binding);
      const { rotation, save } = await refuse(form, "Save", byTeam);
      await userEvent.click(within(form).getByRole("button", { name: /^Use \d/ }));
      expect(rotation).toBeValid();
      await userEvent.click(save);
      await waitFor(() => {
        expect(sent.map((body) => body.schedule)).toEqual([builtin]);
      });
    });

    it("saves once the Lock has loaded, with no error left on it", async () => {
      useOrg();
      const { form, sent, queryClient } = await openEdit(binding);
      const { rotation, save } = await refuse(form, "Save", byOrganization);
      const locked = builtinDefaults();
      locked.rotationThreshold = { days: 21, locked: true };
      server.use(handlers.orgDefaults(locked));
      await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "defaults"] });
      await waitFor(() => {
        expect(rotation).toBeDisabled();
      });
      expect(rotation).toHaveValue("30");
      expect(rotation).toHaveAttribute("aria-invalid", "false");
      expect(form).not.toHaveTextContent("Leave it at 21 days");
      await userEvent.click(save);
      await waitFor(() => {
        expect(sent.map((body) => body.schedule)).toEqual([builtin]);
      });
    });

    it("saves as it is once whoever Locked it has unlocked it", async () => {
      useOrg();
      const { form, sent } = await openEdit(binding);
      const { save } = await refuse(form, "Save", byTeam);
      await userEvent.click(save);
      await waitFor(() => {
        expect(sent.map((body) => body.schedule)).toEqual([
          { ...builtin, rotationThresholdDays: 28 },
        ]);
      });
    });
  });

  it("keeps a Lifetime over the longest allowed, and takes no other over it", async () => {
    const defaults = builtinDefaults();
    defaults.lifetime = { ...defaults.lifetime, maxDays: 200 };
    useOrg(defaults);
    const { form, sent } = await openEdit({ ...binding, ...bindingValues({ lifetimeDays: 365 }) });
    const lifetime = within(form).getByRole("textbox", { name: "Lifetime" });
    const save = within(form).getByRole("button", { name: "Save" });
    const keeps =
      /New bindings use 180 days, and 200 at most\. This binding can keep 365 days; to change it, choose 200 or less\.\s*$/;
    expect(lifetime).toHaveValue("365");
    expect(lifetime).toBeValid();
    expect(lifetime).toHaveAccessibleDescription(keeps);
    expect(save).toBeEnabled();

    // Another over it isn't allowed.
    await userEvent.clear(lifetime);
    await userEvent.type(lifetime, "300");
    expect(lifetime).toBeInvalid();
    expect(lifetime).toHaveAccessibleDescription(
      /New bindings use 180 days\. The Organization defaults don't allow a Lifetime of 300 days\. Choose 200 days or less\./,
    );
    expect(save).toBeDisabled();

    // Only those the Organization allows are offered.
    const picks = within(form).getByRole("group", { name: "Common Lifetimes" });
    expect(
      within(picks)
        .getAllByRole("button")
        .map((b) => b.textContent),
    ).toEqual(["90", "180"]);
    await userEvent.click(within(picks).getByRole("button", { name: "180 days" }));
    expect(lifetime).toHaveValue("180");
    expect(lifetime).not.toHaveAccessibleDescription(/New bindings use/);
    expect(save).toBeEnabled();

    // Its own again, with something else changed, saves both as they are.
    await userEvent.clear(lifetime);
    await userEvent.type(lifetime, "365");
    expect(lifetime).toHaveAccessibleDescription(keeps);
    const headsUp = within(form).getByRole("textbox", { name: "Heads-up email" });
    await userEvent.clear(headsUp);
    await userEvent.type(headsUp, "50");
    await userEvent.click(save);
    await waitFor(() => {
      expect(sent.map((body) => body.schedule)).toEqual([
        { ...builtin, lifetimeDays: 365, headsUpOffsetDays: 50 },
      ]);
    });
  });

  it("shows the server's refusal of an extra address under its field", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.createRotationBindingFails(
        400,
        "domain_not_allowed",
        "fabrikam.example isn't an allowed domain for Contoso. Ask an Organization admin to add it under Administration › Email.",
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    const field = within(form).getByRole("textbox", { name: "Extra addresses" });
    await userEvent.type(field, "vendor@fabrikam.example");
    const create = within(form).getByRole("button", { name: "Create and rotate" });
    await userEvent.click(create);
    await waitFor(() => {
      expect(field).toHaveAccessibleDescription(/fabrikam\.example isn't an allowed domain/);
    });
    expect(create).toBeDisabled();
    // Changing the addresses clears it.
    await userEvent.clear(field);
    expect(field).not.toHaveAccessibleDescription(/allowed domain for Contoso/);
    expect(create).toBeEnabled();
  });

  const failing: RotationBinding = {
    ...binding,
    state: "failing",
    failingSince: "2026-11-16T10:00:00Z",
    consecutiveFailures: 5,
    lastError: "Grant Lookout's Entra connection Key Vault Secrets Officer on this vault.",
  };

  it("says when it's failing, and offers nothing to change to those who can't", async () => {
    useOrg();
    const row = await showRow([failing], { canManageBindings: false });
    expect(row).toHaveTextContent("Failing");
    expect(row).toHaveTextContent(/5 in a row since /);
    expect(within(row).queryByRole("button")).toBeNull();
    expect(screen.queryByRole("columnheader", { name: "Actions" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit the app registration default" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();
  });

  it("says why it's failing on its page, and offers nothing to change to those who can't", async () => {
    useOrg();
    const main = await showPage(failing, { canManageBindings: false });
    expect(main).toHaveTextContent("Failing");
    expect(main).toHaveTextContent("Rotation is failing (5 in a row");
    expect(main).toHaveTextContent("Key Vault Secrets Officer");
    expect(
      within(main).queryByRole("button", { name: /^(Force rotation of|Edit) contoso/ }),
    ).toBeNull();
  });
});

describe("updating a Rotation binding to the current defaults", () => {
  const action = "Update to current defaults…";
  const by = (n: number) => ({ days: n, lockedBy: null });
  // The spec's example: three values differ, and 41 days are left.
  const defaults = { headsUpOffsetDays: by(60), rotationThresholdDays: by(45) };
  const current = binding.currentClientSecret;
  if (!current) throw new Error("incomplete fixtures");
  const differs: RotationBinding = {
    ...binding,
    ...bindingValues({ lifetimeDays: 365 }, defaults),
    registeredVault: { id: "aaaaaaaa-0000-4000-8000-000000000071", name: "contoso-prod" },
    extraRecipients: ["vendor@fabrikam.example"],
    blockedExtraRecipients: ["vendor@fabrikam.example"],
    currentClientSecret: { ...current, endAt: days(41) },
  };
  const label = `contoso-prod / ${kvName}`;
  const form = () => screen.findByRole("form", { name: `Update ${label} to current defaults` });
  const boxes = (within_: HTMLElement) =>
    within(within_)
      .getAllByRole<HTMLInputElement>("checkbox")
      .map((box) => [box.labels?.[0]?.textContent, box.checked]);
  const says = (within_: HTMLElement) => within(within_).getByRole("status");
  const box = (within_: HTMLElement, name: string) =>
    within(within_).getByRole("checkbox", { name });
  const dateOf = (at: string) =>
    new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(new Date(at));

  // A Team owner, no Organization admin, who may edit its bindings.
  beforeEach(() => {
    useOrg();
    server.use(handlers.getOrganization({ ...contoso, role: "member" }));
  });

  /** Opens it on the binding's page, and records what it saves; saved is what the API then has. */
  async function open(b: RotationBinding = differs, saved: RotationBinding = b) {
    const sent: unknown[] = [];
    server.use(
      handlers.saveRotationBinding(saved, (r) => {
        server.use(handlers.rotationBinding(saved));
        void r
          .clone()
          .json()
          .then((body) => sent.push(body));
      }),
    );
    const main = await showPage(b);
    await userEvent.click(within(main).getByRole("button", { name: action }));
    return { sent, dialog: await form() };
  }

  it("ticks what differs, says what happens, and saves the defaults ticked and its own for the rest", async () => {
    const { sent, dialog } = await open(differs, {
      ...differs,
      ...bindingValues({ ...builtin, headsUpOffsetDays: 60, rotationThresholdDays: 45 }, defaults),
    });
    expect(screen.getByRole("dialog")).toHaveAccessibleName(`Update to current defaults ${label}`);
    expect(screen.getByRole("dialog")).toHaveAccessibleDescription(
      "Tick the values to copy from what a new Rotation binding of Payments would get. This binding then keeps them, whatever the defaults do next.",
    );
    expect(
      within(dialog)
        .getAllByRole("row")
        .map((row) => [...row.children].map((cell) => cell.textContent)),
    ).toEqual([
      ["Value", "Saved", "New bindings use"],
      ["Lifetime", "365 days", "180 days"],
      ["Heads-up email", "40 days before expiry", "60 days"],
      ["Rotation", "30 days before expiry", "45 days"],
      ["Deletion warning email", "15 days before expiry", "15 days"],
      ["Grace period", "0 days after expiry", "0 days"],
    ]);
    expect(boxes(dialog)).toEqual([
      ["Lifetime", true],
      ["Heads-up email", true],
      ["Rotation", true],
    ]);
    const on = dateOf(days(41));
    expect(says(dialog)).toHaveTextContent(
      `It rotates straight away. Its current client secret expires in 41 days, on ${on}, which is inside the new 45. The superseded one keeps working until then.`,
    );
    expect(says(dialog)).toHaveTextContent(
      `Its next client secret lasts 180 days. The current one still expires on ${on}.`,
    );

    // The Lifetime kept, and nothing said of it.
    await userEvent.click(box(dialog, "Lifetime"));
    expect(says(dialog)).not.toHaveTextContent("Its next client secret");
    await userEvent.click(within(dialog).getByRole("button", { name: "Update 2 values" }));
    await screen.findByText(`Updated 2 values of ${label}.`);
    // Its vault, its name there and its extra addresses are as they were.
    expect(sent).toEqual([
      {
        registeredVaultId: differs.registeredVault?.id,
        keyVaultSecretName: kvName,
        extraRecipients: ["vendor@fabrikam.example"],
        schedule: {
          ...builtin,
          lifetimeDays: 365,
          headsUpOffsetDays: 60,
          rotationThresholdDays: 45,
        },
      },
    ]);
    // Nothing differs any more, so its button has gone, and focus is beside it.
    expect(screen.queryByRole("button", { name: action })).toBeNull();
    await waitFor(() => {
      expect(screen.getByRole("button", { name: `Force rotation of ${label}` })).toHaveFocus();
    });
  });

  it("can't save numbers that don't fit together, or none, and says why", async () => {
    const { sent, dialog } = await open();
    await userEvent.click(box(dialog, "Heads-up email"));
    expect(says(dialog)).toHaveTextContent(
      /^These values don’t fit together\. The Heads-up email, 40 days, must go out before the rotation, 45 days before expiry\. Tick Heads-up email too, or untick Rotation\. Nothing is changed until they do\.$/,
    );
    expect(within(dialog).getByRole("button", { name: "Update 2 values" })).toBeDisabled();

    await userEvent.click(box(dialog, "Rotation"));
    expect(says(dialog)).toHaveTextContent(/^Its next client secret lasts 180 days\./);
    expect(within(dialog).getByRole("button", { name: "Update 1 value" })).toBeEnabled();

    await userEvent.click(box(dialog, "Lifetime"));
    expect(says(dialog)).toHaveTextContent(/^Nothing is ticked, so nothing would change\.$/);
    expect(within(dialog).getByRole("button", { name: "Update" })).toBeDisabled();
    expect(sent).toEqual([]);
  });

  it("says when a superseded client secret is deleted sooner, and when a failing binding is tried again", async () => {
    const { dialog } = await open({
      ...differs,
      ...bindingValues({ gracePeriodDays: 3 }, defaults),
      state: "failing",
      failingSince: days(-1),
      supersededClientSecrets: [{ ...superseded, endAt: days(10), cleanupAt: days(13) }],
    });
    expect(says(dialog)).toHaveTextContent(
      /^Lookout tries to rotate it again within the hour\. Its current client secret expires in 41 days, on [^.]+, which is inside the new 45\.Its superseded/,
    );
    expect(says(dialog)).toHaveTextContent(
      `Its superseded client secret is deleted on ${dateOf(days(10))}, not ${dateOf(days(13))}.`,
    );
  });

  it("shows why the API refuses it until what's ticked changes", async () => {
    const { sent, dialog } = await open();
    server.use(
      ...handlers.refuseRotationBindingOnce([
        {
          field: "lifetimeDays",
          rule: "locked",
          message: "The Organization defaults lock the Lifetime to 90 days.",
        },
      ]),
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Update 3 values" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent(
      "The Organization defaults lock the Lifetime to 90 days.",
    );
    await userEvent.click(box(dialog, "Lifetime"));
    expect(within(dialog).queryByRole("alert")).toBeNull();
    await userEvent.click(within(dialog).getByRole("button", { name: "Update 2 values" }));
    await waitFor(() => {
      expect(sent).toHaveLength(1);
    });
  });

  it("saves the ticked values it shows, and keeps what else changed while it was open", async () => {
    const { sent, dialog } = await open();
    await userEvent.click(box(dialog, "Lifetime"));
    // Someone moves it, and changes its addresses, a value that isn't ticked
    // and one that is; the defaults change too.
    server.use(
      handlers.rotationBinding({
        ...differs,
        ...bindingValues(
          { lifetimeDays: 300, rotationThresholdDays: 20, gracePeriodDays: 7 },
          { headsUpOffsetDays: by(90), rotationThresholdDays: by(80) },
        ),
        registeredVault: { id: "aaaaaaaa-0000-4000-8000-000000000072", name: "contoso-new" },
        keyVaultSecretName: "renamed-secret",
        extraRecipients: ["ops@fabrikam.example"],
      }),
    );
    await userEvent.click(within(dialog).getByRole("button", { name: "Update 2 values" }));
    await waitFor(() => {
      expect(sent).toEqual([
        {
          registeredVaultId: "aaaaaaaa-0000-4000-8000-000000000072",
          keyVaultSecretName: "renamed-secret",
          schedule: {
            ...builtin,
            lifetimeDays: 300,
            headsUpOffsetDays: 60,
            rotationThresholdDays: 45,
            gracePeriodDays: 7,
          },
          extraRecipients: ["ops@fabrikam.example"],
        },
      ]);
    });
  });

  it("saves nothing if it can't read the binding as it is now, and says why", async () => {
    const { sent, dialog } = await open();
    server.use(handlers.rotationBindingError(500, "internal", "Something went wrong."));
    await userEvent.click(within(dialog).getByRole("button", { name: "Update 3 values" }));
    expect(await within(dialog).findByRole("alert")).toHaveTextContent("Something went wrong.");
    expect(within(dialog).getByRole("button", { name: "Update 3 values" })).toBeEnabled();
    expect(sent).toEqual([]);
  });

  it("stays open though a reload finds that nothing differs any more", async () => {
    server.use(
      handlers.appRegistration(detail({ bindings: [differs] })),
      handlers.rotationBinding(differs),
    );
    const { queryClient } = renderApp(
      `/o/contoso/app-registrations/${app.id}/bindings/${differs.id}`,
    );
    await userEvent.click(await screen.findByRole("button", { name: action }));
    const dialog = await form();
    server.use(handlers.rotationBinding({ ...differs, ...bindingValues() }));
    await queryClient.invalidateQueries({ queryKey: ["orgs", "contoso", "app-registrations"] });
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: action, hidden: true })).toBeNull();
    });
    expect(boxes(dialog)).toHaveLength(3);
  });

  it("says that a Broken binding's repair, which its saved values stopped, goes on", async () => {
    const { dialog } = await open({
      ...differs,
      ...bindingValues({ lifetimeDays: 30 }, {}),
      invalidReason: "The rotation threshold must be shorter than the Lifetime.",
      state: "broken",
      brokenAt: days(-2),
      lastAttemptAt: days(-1),
      rotationQueued: true,
    });
    expect(says(dialog)).toHaveTextContent(
      /^It rotates straight away\. A rotation was asked for, and its saved values stopped it\.Its next client secret lasts 180 days\.$/,
    );
  });

  it("opens from its row's menu, and gives focus back to it", async () => {
    const row = await showRow([differs]);
    await choose(row, action);
    expect(boxes(await form())).toHaveLength(3);
    await userEvent.keyboard("{Escape}");
    await waitFor(() => {
      expect(within(row).getByRole("button", { name: `More actions for ${label}` })).toHaveFocus();
    });
  });

  it.each<[string, RotationBinding, Partial<AppRegistrationDetail>]>([
    ["nothing differs", binding, {}],
    ["the person may not edit it", differs, { canManageBindings: false }],
    ["Lookout can't rotate it", differs, { appRegistration: { ...app, writeAccess: false } }],
  ])("isn't offered on its page while %s", async (_, b, over) => {
    const main = await showPage(b, over);
    expect(within(main).queryByRole("button", { name: action })).toBeNull();
  });

  it("isn't in its row's menu while nothing differs", async () => {
    const row = await showRow([binding]);
    await userEvent.click(within(row).getByRole("button", { name: /^More actions for / }));
    expect(screen.getByRole("menuitem", { name: "Edit…" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: action })).toBeNull();
  });
});

describe("forced cleanup", () => {
  it("shows what it deletes, and asks for the app registration's name, exactly", async () => {
    const sent: { body: unknown; keyId: string | undefined }[] = [];
    useOrg();
    server.use(
      handlers.forceCleanup(
        {
          ...binding,
          supersededClientSecrets: [{ ...superseded, cleanupQueued: true }],
        },
        (r, p) => {
          void r
            .clone()
            .json()
            .then((body: unknown) => sent.push({ body, keyId: p.keyId }));
        },
      ),
    );
    const main = await showPage(binding);
    // Never the current client secret: only superseded ones offer it.
    expect(within(main).getAllByRole("button", { name: /^Clean up/ })).toHaveLength(1);
    await userEvent.click(within(main).getByRole("button", { name: "Clean up payroll-prod" }));
    const form = screen.getByRole("form", {
      name: "Delete the superseded client secret payroll-prod",
    });
    expect(form).toHaveTextContent("payroll-prod");
    expect(form).toHaveTextContent(superseded.keyId);
    expect(form).toHaveTextContent("abc…");
    expect(form).toHaveTextContent(/Expiry.*Expires in/);

    const name = within(form).getByLabelText("App registration name");
    const submit = within(form).getByRole("button", { name: "Delete from Entra" });
    expect(submit).toBeDisabled();
    await userEvent.type(name, "contoso payroll api");
    expect(submit).toBeDisabled();
    await userEvent.clear(name);
    await userEvent.type(name, "Contoso Payroll API");
    expect(submit).toBeEnabled();
    await userEvent.click(submit);

    expect(await within(main).findByRole("status")).toHaveTextContent(
      "Cleanup queued. Lookout deletes payroll-prod from Entra within a minute",
    );
    await waitFor(() => {
      expect(sent).toEqual([
        { body: { confirmAppRegistrationName: "Contoso Payroll API" }, keyId: superseded.keyId },
      ]);
    });
  });

  it("shows a queued cleanup, and why the last one failed", async () => {
    useOrg();
    const main = await showPage({
      ...binding,
      supersededClientSecrets: [
        {
          ...superseded,
          cleanupQueued: true,
          cleanupError: "Microsoft Graph didn't delete the client secret.",
        },
      ],
    });
    const row = within(main).getByText("payroll-prod").closest("tr") as HTMLElement;
    expect(row).toHaveTextContent("Cleanup queued");
    expect(row).toHaveTextContent(
      "Last cleanup failed: Microsoft Graph didn't delete the client secret.",
    );
    // Two lines at most, and the whole of it in its title.
    const why = within(row).getByText(/^Last cleanup failed/);
    expect(why).toHaveClass("line-clamp-2");
    expect(why).toHaveAttribute(
      "title",
      "Last cleanup failed: Microsoft Graph didn't delete the client secret.",
    );
  });
});

describe("the Client secrets table", () => {
  const current = binding.currentClientSecret;
  if (!current?.clientSecretId || !current.displayName) {
    throw new Error("the binding needs a mirrored current client secret");
  }
  const currentName = current.displayName;
  // The binding's current client secret, its superseded payroll-prod, and
  // one no binding manages.
  const tableApp: AppRegistration = {
    ...app,
    clientSecretCount: 3,
    clientSecrets: [
      {
        id: current.clientSecretId,
        keyId: current.keyId,
        displayName: currentName,
        hint: current.hint,
        startAt: null,
        endAt: current.endAt,
        cleanupAt: null,
        managed: true,
        superseded: false,
        orphaned: false,
        exemption: null,
      },
      { ...payrollProd, managed: true, superseded: true },
      {
        ...payrollProd,
        id: "5c5c5c5c-0000-4000-8000-000000000003",
        keyId: "6d6d6d6d-0000-4000-8000-000000000003",
        displayName: "payroll-manual",
        hint: "mno",
      },
    ],
  };

  /** The table, and its rows by client secret. */
  async function rows() {
    const table = await screen.findByRole("table", {
      name: "Client secrets of Contoso Payroll API",
    });
    const row = (name: string) => {
      const found = within(table)
        .getAllByRole("row")
        .find((r) => within(r).queryByText(name, { exact: true }));
      if (!found) throw new Error(`no row for ${name}`);
      return found;
    };
    return {
      table,
      current: row(currentName),
      superseded: row("payroll-prod"),
      unmanaged: row("payroll-manual"),
    };
  }

  it("says whose each is, Current or Superseded, and when a superseded one is cleaned up", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail({ appRegistration: tableApp, bindings: [binding] })),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    const r = await rows();
    expect(r.current).toHaveTextContent(`Current of ${kvLabel}`);
    expect(r.current).toHaveTextContent(/Expires in \d+ days/);
    expect(r.current).not.toHaveTextContent("Superseded");
    expect(within(r.superseded).getByText("Superseded")).toBeInTheDocument();
    expect(r.superseded).toHaveTextContent(`Superseded of ${kvLabel}`);
    for (const row of [r.current, r.superseded]) {
      const link = within(row).getByRole("link", { name: kvLabel });
      expect(link).toHaveAttribute(
        "href",
        `/o/contoso/app-registrations/${app.id}/bindings/${binding.id}`,
      );
      // One line, cut, the vault and then the secret's name, as its page
      // shows them whole.
      expect([...link.querySelectorAll(".truncate")].map((part) => part.textContent)).toEqual([
        "contoso-payments.vault.azure.net",
        "contoso-payroll-api-client-secret",
      ]);
    }
    expect(r.superseded).toHaveTextContent(/Cleanup in \d+ days/);
    expect(r.superseded).not.toHaveTextContent(/Expires in|Cleanup queued/);
    expect(r.unmanaged).toHaveTextContent("Unmanaged");
    expect(screen.getByRole("status")).toHaveTextContent(/^3 client secrets$/);
    expect(r.unmanaged).not.toHaveTextContent(/Current|Superseded/);
  });

  it("counts the unmanaged client secrets that have expired", async () => {
    useOrg();
    const [first, second, unmanaged] = tableApp.clientSecrets;
    if (!first || !second || !unmanaged) throw new Error("tableApp needs three client secrets");
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...tableApp,
            // A managed one that has expired is Lookout's to clean up.
            clientSecrets: [
              first,
              { ...second, endAt: days(-2) },
              { ...unmanaged, endAt: days(-1) },
              { ...unmanaged, id: "other", keyId: "other", endAt: null },
            ],
          },
          bindings: [binding],
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    expect(await screen.findByText(/unmanaged, expired/)).toHaveTextContent(
      /^4 client secrets · 1 unmanaged, expired$/,
    );
  });

  it("offers Clean up only on a superseded client secret, to those who can manage the binding", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(detail({ appRegistration: tableApp, bindings: [binding] })),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    const r = await rows();
    expect(within(r.table).getAllByRole("button", { name: /^Clean up/ })).toHaveLength(1);
    expect(
      within(r.superseded).getByRole("button", {
        name: `Clean up payroll-prod of ${kvLabel}`,
      }),
    ).toBeInTheDocument();
    for (const row of [r.current, r.unmanaged]) {
      expect(within(row).queryByRole("button", { name: /^Clean up/ })).toBeNull();
    }
    // Each names the binding too, so no two are named alike.
    const names = screen
      .getAllByRole("button", { name: /^Clean up/ })
      .map((b) => b.getAttribute("aria-label"));
    expect(new Set(names).size).toBe(names.length);
  });

  const ownedOnly: EntraTenant = {
    ...tenant,
    writeMode: {
      mode: "owned_only",
      grantedPermissions: ["Application.ReadWrite.OwnedBy"],
      checkedAt: "2026-11-15T12:00:00Z",
    },
  };

  it.each([
    ["a Team member, who can't manage the binding", { canManageBindings: false }, tenant],
    [
      "an app registration deleted in Entra",
      { appRegistration: { ...tableApp, deletedInEntraAt: "2026-11-16T11:00:00Z" } },
      tenant,
    ],
    [
      "an app registration Lookout can't write to: Owned-only, and not an Entra owner",
      { appRegistration: { ...tableApp, writeAccess: false, lookoutIsOwner: false } },
      ownedOnly,
    ],
  ] satisfies [string, Partial<AppRegistrationDetail>, EntraTenant][])(
    "offers no Clean up on %s",
    async (_, over, entraTenant) => {
      useOrg();
      server.use(
        handlers.entraTenants({ entraTenants: [entraTenant] }),
        handlers.appRegistration(
          detail({ appRegistration: tableApp, bindings: [binding], ...over }),
        ),
      );
      renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
      const r = await rows();
      // It still says what each is.
      expect(r.current).toHaveTextContent(`Current of ${kvLabel}`);
      expect(within(r.superseded).getByText("Superseded")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /^Clean up/ })).toBeNull();
    },
  );

  it("cleans up through the same dialog and endpoint as the binding's page", async () => {
    const sent: { body: unknown; bindingId: string | undefined; keyId: string | undefined }[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail({ appRegistration: tableApp, bindings: [binding] })),
      handlers.forceCleanup(
        { ...binding, supersededClientSecrets: [{ ...superseded, cleanupQueued: true }] },
        (req, p) => {
          void req
            .clone()
            .json()
            .then((body: unknown) => sent.push({ body, bindingId: p.bindingId, keyId: p.keyId }));
        },
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    const r = await rows();
    await userEvent.click(
      within(r.superseded).getByRole("button", {
        name: `Clean up payroll-prod of ${kvLabel}`,
      }),
    );
    const form = screen.getByRole("form", {
      name: "Delete the superseded client secret payroll-prod",
    });
    expect(form).toHaveTextContent(superseded.keyId);
    const submit = within(form).getByRole("button", { name: "Delete from Entra" });
    expect(submit).toBeDisabled();
    await userEvent.type(
      within(form).getByLabelText("App registration name"),
      "Contoso Payroll API",
    );
    await userEvent.click(submit);

    const panel = screen.getByRole("tabpanel", { name: "Client secrets, 3" });
    await waitFor(() => {
      expect(within(panel).getAllByRole("status")[0]).toHaveTextContent(
        "Cleanup queued. Lookout deletes payroll-prod from Entra within a minute",
      );
    });
    await waitFor(() => {
      expect(sent).toEqual([
        {
          body: { confirmAppRegistrationName: "Contoso Payroll API" },
          bindingId: binding.id,
          keyId: superseded.keyId,
        },
      ]);
    });
  });

  it("marks the superseded one an interrupted rotation left, and still offers Clean up", async () => {
    const sentence = "Left by an interrupted rotation: Lookout found no sign it reached Key Vault.";
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: tableApp,
          bindings: [
            {
              ...binding,
              supersededClientSecrets: [
                {
                  ...superseded,
                  interruptedRotation: true,
                  cleanupError: "Microsoft Graph didn't delete the client secret.",
                },
              ],
            },
          ],
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    const r = await rows();
    // The line goes under the key ID, above why the last cleanup failed.
    expect(r.superseded).toHaveTextContent(
      `${sentence}Last cleanup failed: Microsoft Graph didn't delete the client secret.`,
    );
    expect(r.superseded).toHaveTextContent(`SupersededInterrupted rotation of ${kvLabel}`);
    expect(
      within(r.superseded).getByRole("button", {
        name: `Clean up payroll-prod of ${kvLabel}`,
      }),
    ).toBeEnabled();
    for (const row of [r.current, r.unmanaged]) {
      expect(row).not.toHaveTextContent(sentence);
      expect(row).not.toHaveTextContent("Interrupted rotation");
    }
  });

  it("shows a queued cleanup, and why the last one failed, as the binding's page does", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: tableApp,
          bindings: [
            {
              ...binding,
              supersededClientSecrets: [
                {
                  ...superseded,
                  cleanupQueued: true,
                  cleanupError: "Microsoft Graph didn't delete the client secret.",
                },
              ],
            },
          ],
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}?tab=client-secrets`);
    const r = await rows();
    expect(r.superseded).toHaveTextContent("Cleanup queued");
    expect(r.superseded).toHaveTextContent(
      "Last cleanup failed: Microsoft Graph didn't delete the client secret.",
    );
    // Two lines at most, and the whole of it in its title.
    const why = within(r.superseded).getByText(/^Last cleanup failed/);
    expect(why).toHaveClass("line-clamp-2");
    expect(why).toHaveAttribute(
      "title",
      "Last cleanup failed: Microsoft Graph didn't delete the client secret.",
    );
    expect(r.current).not.toHaveTextContent(/Cleanup queued|Last cleanup failed/);
  });
});

describe("a Broken binding", () => {
  const broken: RotationBinding = {
    ...binding,
    state: "broken",
    brokenAt: "2026-11-16T11:00:00Z",
    currentClientSecret: binding.currentClientSecret && {
      ...binding.currentClientSecret,
      clientSecretId: null,
      displayName: null,
      hint: null,
    },
  };
  const handMade = {
    id: "5c5c5c5c-0000-4000-8000-000000000009",
    keyId: "6d6d6d6d-0000-4000-8000-000000000009",
    displayName: "set-by-hand",
    hint: "def",
    startAt: null,
    endAt: "2027-02-01T00:00:00Z",
    cleanupAt: null,
    managed: false,
    superseded: false,
    orphaned: false,
    exemption: null,
  };

  it("says so, and repairs it by adopting another client secret", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistration: {
            ...app,
            clientSecrets: [{ ...payrollProd, managed: true }, handMade],
          },
          bindings: [broken],
        }),
      ),
      handlers.repairRotationBinding({ ...binding }, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    const row = await rowOf(kvName);
    // Nor does it say the client secret is yet to come, or expires.
    expect(row).toHaveTextContent(
      /BrokenCurrent client secret gone from EntraNoneNo current client secret$/,
    );
    await choose(row, "Repair…");
    const form = screen.getByRole("form", {
      name: `Repair ${kvLabel}`,
    });
    const select = within(form).getByLabelText("Or adopt an existing client secret");
    // Only unmanaged ones: not the binding's own superseded one.
    expect(
      within(select)
        .getAllByRole("option")
        .map((o) => o.textContent),
    ).toEqual([expect.stringContaining("set-by-hand")]);
    await userEvent.selectOptions(select, handMade.id);
    await userEvent.click(within(form).getByRole("button", { name: "Adopt as current" }));
    await done(`Repaired ${kvLabel}.`);
    expect(sent).toEqual([{ clientSecretId: handMade.id }]);
  });

  it("says so on its page, and not that the client secret is yet to come", async () => {
    useOrg();
    const main = await showPage(broken);
    expect(main).toHaveTextContent("Broken");
    expect(main).toHaveTextContent("its current client secret no longer exists in Entra");
    const table = within(main).getByRole("table", { name: `Client secrets of ${kvLabel}` });
    const current = within(table).getAllByRole("row")[1];
    expect(current).toHaveTextContent(/Key ID \S+Gone from Entra—/);
    expect(main).not.toHaveTextContent("latest sync");
  });

  it("still says its client secret is gone once its app registration is deleted too", async () => {
    useOrg();
    const main = await showPage(
      {
        ...broken,
        state: "paused",
        pausedAt: "2026-11-17T11:01:00Z",
        supersededClientSecrets: [
          {
            ...(broken.currentClientSecret as ManagedClientSecret),
            keyId: "6d6d6d6d-0000-4000-8000-000000000008",
            supersededAt: "2026-11-01T09:00:00Z",
          },
        ],
      },
      { appRegistration: { ...app, deletedInEntraAt: "2026-11-17T11:00:00Z" } },
    );
    const table = within(main).getByRole("table", { name: `Client secrets of ${kvLabel}` });
    expect(within(table).getAllByRole("row")[1]).toHaveTextContent(/Key ID \S+Gone from Entra—/);
    // Whether a superseded one is too, the API doesn't say.
    expect(
      within(main).getByText("A client secret not in Lookout’s latest sync from Entra"),
    ).toBeInTheDocument();
  });

  it("repairs it by rotating now", async () => {
    const forced: string[] = [];
    useOrg();
    server.use(
      handlers.forceRotation({ ...broken, rotationQueued: true }, (_, p) =>
        forced.push(p.bindingId ?? ""),
      ),
    );
    await choose(await showRow([broken]), "Repair…");
    const form = screen.getByRole("form", { name: `Repair ${kvLabel}` });
    await userEvent.click(within(form).getByRole("button", { name: "Rotate now" }));
    await done(
      new RegExp(
        `^${kvLabel.replaceAll(".", "\\.")}: Rotation queued\\..*the binding is no longer broken`,
      ),
    );
    expect(forced).toEqual([binding.id]);
  });
});

describe("a paused binding", () => {
  it("says its app registration was deleted in Entra, and offers nothing to change", async () => {
    useOrg();
    server.use(
      handlers.rotationBinding({ ...binding, state: "paused", pausedAt: "2026-11-16T11:01:00Z" }),
    );
    const paused: RotationBinding = {
      ...binding,
      state: "paused",
      pausedAt: "2026-11-16T11:01:00Z",
    };
    const deleted = { appRegistration: { ...app, deletedInEntraAt: "2026-11-16T11:00:00Z" } };
    const row = await showRow([paused], deleted);
    expect(row).toHaveTextContent(/PausedApp registration deleted in Entra/);
    expect(within(row).queryByRole("button")).toBeNull();
    // The page says so once, whichever tab is open.
    expect(screen.getByText(/A sync found this app registration deleted in Entra/)).toBeVisible();
    expect(screen.queryByText(/It was deleted in Entra, so Lookout can’t create/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Create a Rotation binding" })).toBeNull();

    await userEvent.click(within(row).getByRole("link", { name: `${kvName}, ${kvHost}` }));
    await screen.findByRole("heading", {
      level: 1,
      name: (heading) => heading.endsWith(` ${kvName}`),
    });
    const main = screen.getByRole("main");
    expect(main).toHaveTextContent("Paused");
    expect(main).toHaveTextContent("Restore it in Entra within 30 days");
    expect(
      within(main).queryByRole("button", { name: /^(Clean up|Force rotation|Repair)/ }),
    ).toBeNull();
  });
});

describe("where new bindings start", () => {
  it("names the Team's defaults, linked, for those who create bindings", async () => {
    useOrg();
    await showRow([binding]);
    const line = screen.getByText(/New Rotation bindings start from the/);
    const link = within(line).getByRole("link", { name: `${app.teamName ?? ""} Team’s defaults` });
    expect(link).toHaveAttribute("href", `/o/contoso/teams/${app.teamId ?? ""}?tab=defaults`);
    expect(screen.queryByText(/App registration default/)).toBeNull();
  });
});
