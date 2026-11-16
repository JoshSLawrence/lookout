import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";

import type {
  AppRegistration,
  AppRegistrationDetail,
  EntraTenant,
  OrganizationDefaults,
  RotationBinding,
} from "../../api/client";
import { builtinDefaults } from "../../rotationPolicy";
import { contoso, handlers, testMeWithOrgs, selfRotation } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";

const tenant: EntraTenant = {
  tenantId: "aaaaaaaa-1111-4111-8111-111111111111",
  displayName: "Contoso",
  usersMaySignIn: true,
  connection: {
    clientId: "bbbbbbbb-2222-4222-8222-222222222222",
    clientSecretSetAt: "2026-11-01T00:00:00Z",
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
    lagSeconds: null,
  },
  selfRotation: selfRotation(),
  appRegistrationCount: 1,
  createdAt: "2026-11-01T00:00:00Z",
};

const secretId = "5c5c5c5c-0000-4000-8000-000000000001";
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
  selfRotation: null,
  lookoutIsOwner: false,
  writeAccess: true,
  teamId: "7e7e7e7e-0000-4000-8000-000000000001",
  teamName: "Payments",
  claimedAt: "2026-11-10T00:00:00Z",
  managed: true,
  deletedInEntraAt: null,
  lastSyncedAt: "2026-11-15T12:00:00Z",
  refreshedAt: null,
  clientSecretCount: 1,
  nextExpiryAt: "2027-01-01T00:00:00Z",
  clientSecrets: [
    {
      id: secretId,
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      displayName: "payroll-prod",
      hint: "abc",
      startAt: null,
      endAt: "2027-01-01T00:00:00Z",
      managed: false,
    },
  ],
  certificates: [],
};

const emptyNote = { body: "", version: 0, updatedAt: null, updatedBy: null };

const binding: RotationBinding = {
  id: "b1b1b1b1-0000-4000-8000-000000000001",
  appRegistrationId: app.id,
  vaultUri: "https://contoso-payments.vault.azure.net/",
  keyVaultSecretName: "contoso-payroll-api-client-secret",
  overrides: {},
  effective: {
    lifetimeDays: 180,
    rotationThresholdDays: 30,
    headsUpOffsetDays: 40,
    deletionWarningOffsetDays: 15,
  },
  invalidReason: null,
  extraRecipients: [],
  state: "active",
  failingSince: null,
  consecutiveFailures: 0,
  lastError: null,
  lastAttemptAt: null,
  lastRotatedAt: "2026-11-16T10:00:00Z",
  rotationQueued: false,
  currentClientSecret: {
    keyId: "7f7f7f7f-0000-4000-8000-000000000001",
    clientSecretId: "5c5c5c5c-0000-4000-8000-000000000002",
    displayName: "Lookout: contoso-payroll-api-client-secret 2026-11-16",
    hint: "xyz",
    endAt: "2027-05-15T10:00:00Z",
    addedAt: "2026-11-16T10:00:00Z",
    supersededAt: null,
  },
  supersededClientSecrets: [
    {
      keyId: "6d6d6d6d-0000-4000-8000-000000000001",
      clientSecretId: secretId,
      displayName: "payroll-prod",
      hint: "abc",
      endAt: "2027-01-01T00:00:00Z",
      addedAt: "2026-11-16T09:59:00Z",
      supersededAt: "2026-11-16T10:00:00Z",
    },
  ],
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
    appRegistrationDefault: { vaultUri: null, overrides: {}, extraRecipients: [], updatedAt: null },
    canManageBindings: true,
    ...over,
  };
}

function useOrg(defaults: OrganizationDefaults = builtinDefaults()) {
  server.use(
    handlers.getMe(testMeWithOrgs),
    handlers.getOrganization(contoso),
    handlers.entraTenants({ entraTenants: [tenant] }),
    handlers.teams({ teams: [] }),
    handlers.claimRequests([]),
    handlers.orgDefaults(defaults),
  );
}

describe("creating a Rotation binding", () => {
  it("pre-fills the form, checks it as people type, and sends only the overrides", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          appRegistrationDefault: {
            vaultUri: "https://contoso-payments.vault.azure.net/",
            overrides: { headsUpOffsetDays: 45 },
            extraRecipients: ["oncall@contoso.example"],
            updatedAt: "2026-11-15T00:00:00Z",
          },
        }),
      ),
      handlers.createRotationBinding({ ...binding, rotationQueued: true }, (r) => {
        void r
          .clone()
          .json()
          .then((b: unknown) => sent.push(b));
      }),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(await screen.findByRole("button", { name: "Create a Rotation binding" }));
    const form = await screen.findByRole("form", { name: "Create a Rotation binding" });
    const field = (name: string) => within(form).getByLabelText(name);

    // The app registration default pre-fills it; the name comes from the
    // app registration's.
    expect(field("Vault URI")).toHaveValue("https://contoso-payments.vault.azure.net/");
    expect(field("Key Vault secret name")).toHaveValue("contoso-payroll-api-client-secret");
    expect(field("Heads-up offset (days)")).toHaveValue("45");
    expect(field("Rotation threshold (days)")).toHaveValue("30");
    expect(field("Extra recipients")).toHaveValue("oncall@contoso.example");

    // Inline validation, with the same rules as the API.
    await userEvent.clear(field("Rotation threshold (days)"));
    await userEvent.type(field("Rotation threshold (days)"), "50");
    expect(form).toHaveTextContent("must be more than the rotation threshold (50 days)");
    const submit = within(form).getByRole("button", { name: "Create and rotate" });
    expect(submit).toBeDisabled();
    await userEvent.clear(field("Rotation threshold (days)"));
    await userEvent.type(field("Rotation threshold (days)"), "30");
    await userEvent.clear(field("Key Vault secret name"));
    await userEvent.type(field("Key Vault secret name"), "bad_name");
    expect(form).toHaveTextContent("Use 1 to 127 letters, digits and hyphens");
    await userEvent.clear(field("Key Vault secret name"));
    await userEvent.type(field("Key Vault secret name"), "payroll-client-secret");

    // The Entra tenant's policy limits client secrets to 365 days.
    await userEvent.selectOptions(field("Lifetime"), "545");
    expect(form).toHaveTextContent("limits client secrets to 365 days");
    await userEvent.selectOptions(field("Lifetime"), "180");

    expect(submit).toBeEnabled();
    await userEvent.click(submit);
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Created payroll-client-secret. Lookout rotates its client secret into the vault within a minute.",
    );
    expect(sent).toEqual([
      {
        vaultUri: "https://contoso-payments.vault.azure.net/",
        keyVaultSecretName: "payroll-client-secret",
        overrides: { headsUpOffsetDays: 45 },
        extraRecipients: ["oncall@contoso.example"],
        clientSecretId: secretId,
        adoptCurrentValue: false,
      },
    ]);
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
    expect(within(form).getByLabelText("Rotation threshold (days)")).toBeDisabled();
    expect(form).toHaveTextContent("Locked by the Organization defaults.");
    await userEvent.type(
      within(form).getByLabelText("Vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.click(
      within(form).getByLabelText(/This vault already holds the current value/),
    );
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
    await userEvent.click(
      within(form).getByLabelText(/This vault already holds the current value/),
    );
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
  it("shows its current and superseded client secrets, and forces a rotation", async () => {
    const forced: string[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail({ bindings: [binding] })),
      handlers.forceRotation({ ...binding, rotationQueued: true }, (_, p) =>
        forced.push(p.bindingId ?? ""),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    const card = await screen.findByRole("listitem", {
      name: "Rotation binding contoso-payroll-api-client-secret",
    });
    expect(card).toHaveTextContent("Lookout: contoso-payroll-api-client-secret 2026-11-16");
    expect(
      within(card).getByRole("list", {
        name: "Superseded client secrets of contoso-payroll-api-client-secret",
      }),
    ).toHaveTextContent("payroll-prod");
    expect(card).toHaveTextContent("Active");
    await userEvent.click(
      within(card).getByRole("button", {
        name: "Force rotation of contoso-payroll-api-client-secret",
      }),
    );
    expect(await within(card).findByRole("status")).toHaveTextContent("Rotation queued.");
    expect(forced).toEqual([binding.id]);
  });

  it("says when it's failing, and offers nothing to change to those who can't", async () => {
    useOrg();
    server.use(
      handlers.appRegistration(
        detail({
          canManageBindings: false,
          bindings: [
            {
              ...binding,
              state: "failing",
              failingSince: "2026-11-16T10:00:00Z",
              consecutiveFailures: 5,
              lastError:
                "Grant Lookout's Entra connection Key Vault Secrets Officer on this vault.",
            },
          ],
        }),
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    const card = await screen.findByRole("listitem", {
      name: "Rotation binding contoso-payroll-api-client-secret",
    });
    expect(card).toHaveTextContent("Failing");
    expect(card).toHaveTextContent("Rotation is failing (5 in a row");
    expect(card).toHaveTextContent("Key Vault Secrets Officer");
    expect(
      within(card).queryByRole("button", { name: /^(Force rotation of|Edit) contoso/ }),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: "Edit the app registration default" })).toBeNull();
  });
});

describe("the app registration default", () => {
  it("saves only what's set, checking it as people type", async () => {
    const sent: unknown[] = [];
    useOrg();
    server.use(
      handlers.appRegistration(detail()),
      handlers.setAppRegistrationDefault(
        { vaultUri: null, overrides: {}, extraRecipients: [], updatedAt: null },
        (r) => {
          void r
            .clone()
            .json()
            .then((b: unknown) => sent.push(b));
        },
      ),
    );
    renderApp(`/o/contoso/app-registrations/${app.id}`);
    await userEvent.click(
      await screen.findByRole("button", { name: "Edit the app registration default" }),
    );
    const form = screen.getByRole("form", { name: "App registration default" });
    await userEvent.type(
      within(form).getByLabelText("Default vault URI"),
      "https://contoso-payments.vault.azure.net/",
    );
    await userEvent.type(within(form).getByLabelText("Default rotation threshold (days)"), "200");
    expect(form).toHaveTextContent("must be less than the Lifetime");
    await userEvent.clear(within(form).getByLabelText("Default rotation threshold (days)"));
    await userEvent.type(within(form).getByLabelText("Default rotation threshold (days)"), "21");
    await userEvent.click(
      within(form).getByRole("button", { name: "Save the app registration default" }),
    );
    await waitFor(() => {
      expect(sent).toEqual([
        {
          vaultUri: "https://contoso-payments.vault.azure.net/",
          overrides: { rotationThresholdDays: 21 },
          extraRecipients: [],
        },
      ]);
    });
  });
});
