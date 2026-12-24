import { describe, expect, it } from "vitest";

import type { AppRegistration, AuditEntry } from "./api/client";
import {
  auditActionLabel,
  auditGroupLabel,
  auditOutcome,
  auditSentence,
  clientSecretBadge,
  describeAuditEntry,
  deliveryReasonLabel,
  describeAgo,
  describeCleanup,
  inGracePeriod,
  describeDigestSchedule,
  describeExpiry,
  eventKindLabel,
  expiryTone,
} from "./labels";
import { selfRotation } from "./test/handlers";

const now = Date.parse("2026-11-16T12:00:00Z");
const HOUR = 60 * 60 * 1000;
const DAY = 24 * HOUR;
const at = (ms: number) => new Date(now + ms).toISOString();

describe("describeAgo", () => {
  it.each([
    [1000, "just now"],
    [0, "just now"],
    [-59_000, "just now"],
    [-90_000, "90 s ago"],
    [-5 * 60_000, "5 min ago"],
    [-2 * HOUR, "2 h ago"],
    [-13 * HOUR, "13 h ago"],
    [-3 * DAY, "3 days ago"],
  ])("%d ms from now is %s", (ms, says) => {
    expect(describeAgo(at(ms), now)).toBe(says);
  });
});

describe("describeDigestSchedule", () => {
  it("says when a digest goes out, in a sentence", () => {
    const at = {
      weekday: "monday",
      monthDay: 1,
      time: "08:00",
      timeZone: "Europe/London",
    } as const;
    expect(describeDigestSchedule({ ...at, cadence: "off" })).toBe("It’s off.");
    expect(describeDigestSchedule({ ...at, cadence: "daily" })).toBe(
      "Every day at 08:00, Europe/London.",
    );
    expect(describeDigestSchedule({ ...at, cadence: "weekly" })).toBe(
      "Mondays at 08:00, Europe/London.",
    );
    expect(describeDigestSchedule({ ...at, cadence: "monthly", monthDay: 15 })).toBe(
      "Monthly on the 15th at 08:00, Europe/London.",
    );
    // A day some months don't have says what happens then.
    expect(describeDigestSchedule({ ...at, cadence: "monthly", monthDay: 31 })).toBe(
      "Monthly on the 31st, or the month’s last day, at 08:00, Europe/London.",
    );
  });
});

describe("describeExpiry", () => {
  it("rounds to the nearest day beyond two days", () => {
    // A 180-day client secret created a few seconds ago.
    expect(describeExpiry(at(180 * DAY - 5000), now)).toBe("Expires in 180 days");
    expect(describeExpiry(at(179 * DAY + 13 * HOUR), now)).toBe("Expires in 180 days");
    expect(describeExpiry(at(179 * DAY + 11 * HOUR), now)).toBe("Expires in 179 days");
    expect(describeExpiry(at(2 * DAY), now)).toBe("Expires in 2 days");
    expect(describeExpiry(at(-3 * DAY - HOUR), now)).toBe("Expired 3 days ago");
  });

  it("counts hours under two days, so a day is never 47 hours", () => {
    expect(describeExpiry(at(47 * HOUR), now)).toBe("Expires in 47 hours");
    expect(describeExpiry(at(5 * HOUR + 10 * 60 * 1000), now)).toBe("Expires in 5 hours");
    expect(describeExpiry(at(10 * 60 * 1000), now)).toBe("Expires in 1 hour");
    expect(describeExpiry(at(-2 * HOUR), now)).toBe("Expired 2 hours ago");
  });

  it("says when there's no expiry", () => {
    expect(describeExpiry(null, now)).toBe("No expiry");
  });
});

describe("expiryTone", () => {
  // Each case: the time left, the text describeExpiry shows, and the tone.
  it.each([
    [-1 * HOUR, "Expired 1 hour ago", "danger"],
    [47 * HOUR, "Expires in 47 hours", "danger"],
    [6 * DAY + 11 * HOUR, "Expires in 6 days", "danger"],
    [6 * DAY + 13 * HOUR, "Expires in 7 days", "warning"],
    [29 * DAY + 11 * HOUR, "Expires in 29 days", "warning"],
    [29 * DAY + 13 * HOUR, "Expires in 30 days", "neutral"],
    [31 * DAY, "Expires in 31 days", "neutral"],
  ])("agrees with the text at %d ms: %s is %s", (ms, text, tone) => {
    expect(describeExpiry(at(ms), now)).toBe(text);
    expect(expiryTone(at(ms), now)).toBe(tone);
  });

  it("is outline with no expiry", () => {
    expect(expiryTone(null, now)).toBe("outline");
  });
});

describe("describeCleanup", () => {
  it("says when a superseded client secret is cleaned up", () => {
    expect(describeCleanup(at(12 * DAY), now)).toBe("Cleanup in 12 days");
    expect(describeCleanup(at(3 * HOUR), now)).toBe("Cleanup in 3 hours");
    expect(describeCleanup(at(-HOUR), now)).toBe("Cleanup due");
  });

  it("knows one that has expired and waits for its grace period", () => {
    expect(inGracePeriod({ endAt: at(-DAY), cleanupAt: at(2 * DAY) }, now)).toBe(true);
    expect(inGracePeriod({ endAt: at(DAY), cleanupAt: at(4 * DAY) }, now)).toBe(false);
    // With no grace period, it's only due.
    expect(inGracePeriod({ endAt: at(-HOUR), cleanupAt: at(-HOUR) }, now)).toBe(false);
  });
});

describe("clientSecretBadge", () => {
  const secret = {
    id: "5f5f5f5f-0000-4000-8000-000000000001",
    keyId: "5e5e5e5e-0000-4000-8000-000000000001",
    displayName: "connection",
    hint: "abc",
    startAt: null,
    endAt: null,
    cleanupAt: null,
    managed: false,
    superseded: false,
    orphaned: false,
    exemption: null,
  };
  const app = (sr: AppRegistration["selfRotation"]) => ({ selfRotation: sr }) as AppRegistration;

  it("says a connection's client secret is Lookout's, never unmanaged", () => {
    expect(clientSecretBadge(secret, app(selfRotation()))).toBe("Self-rotated");
    expect(clientSecretBadge(secret, app(selfRotation({ clientSecretKeyId: null })))).toBe(
      "Lookout connection",
    );
    expect(clientSecretBadge({ ...secret, superseded: true }, app(selfRotation()))).toBe(
      "Superseded",
    );
  });

  it("says managed or unmanaged otherwise", () => {
    expect(clientSecretBadge(secret, app(null))).toBe("Unmanaged");
    expect(clientSecretBadge(secret, { ...app(null), isKeyVaultConnection: true })).toBe(
      "Lookout connection",
    );
    expect(clientSecretBadge({ ...secret, managed: true }, app(null))).toBe("Managed");
  });

  it("says Exempt of one an exemption is in force on, its own or its app registration's", () => {
    const exemption = {
      reason: "Rotated by hand",
      expiryWarnings: true,
      setBy: null,
      setAt: "2026-11-12T15:31:00Z",
    };
    for (const inherited of [false, true]) {
      expect(
        clientSecretBadge({ ...secret, exemption: { ...exemption, inherited } }, app(null)),
      ).toBe("Exempt");
    }
  });
});

describe("exemption labels", () => {
  const entry = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-16T09:46:00Z",
    action,
    actor: {
      type: "account",
      account: { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" },
    },
    actingRole: "team_owner",
    target: { type: "client_secret", id: "x" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: "a0a0a0a0-0000-4000-8000-000000000001",
    entraTenantId: null,
    details,
  });
  const secret = {
    scope: "client_secret",
    clientSecret: "vendor-portal",
    appRegistration: "Billing API",
  };
  const whole = { scope: "app_registration", appRegistration: "Billing API" };

  it("names the actions", () => {
    expect(auditActionLabel("exemption.set")).toBe("Exemption set");
    expect(auditActionLabel("exemption.changed")).toBe("Exemption changed");
    expect(auditActionLabel("exemption.removed")).toBe("Exemption removed");
  });

  it("names a cleanup Lookout couldn't confirm apart from a deletion", () => {
    expect(auditActionLabel("client_secret.cleaned_up")).toBe("Expired client secret cleaned up");
    expect(auditActionLabel("client_secret.cleanup_unconfirmed")).toBe(
      "Expired client secret cleanup unconfirmed",
    );
  });

  it("says who exempted what, and why", () => {
    expect(
      describeAuditEntry(entry("exemption.set", { ...secret, reason: "Pasted by hand" })),
    ).toBe(
      "Exempted the client secret vendor-portal of Billing API from management: “Pasted by hand”",
    );
    expect(describeAuditEntry(entry("exemption.set", { ...whole, reason: "Retiring it" }))).toBe(
      "Exempted Billing API from management: “Retiring it”",
    );
    expect(
      describeAuditEntry(
        entry("exemption.changed", { ...secret, from: { reason: "A" }, to: { reason: "B" } }),
      ),
    ).toBe("Changed the reason the client secret vendor-portal of Billing API is exempt to “B”");
    expect(
      describeAuditEntry(
        entry("exemption.set", { ...secret, reason: "Retiring it", expiryWarnings: false }),
      ),
    ).toBe(
      "Exempted the client secret vendor-portal of Billing API from management, with expiry warnings off: “Retiring it”",
    );
    expect(
      describeAuditEntry(
        entry("exemption.changed", {
          ...secret,
          from: { reason: "A", expiryWarnings: true },
          to: { reason: "A", expiryWarnings: false },
        }),
      ),
    ).toBe("Turned off expiry warnings for the client secret vendor-portal of Billing API");
    expect(
      describeAuditEntry(
        entry("exemption.changed", {
          ...whole,
          from: { reason: "A", expiryWarnings: false },
          to: { reason: "B", expiryWarnings: true },
        }),
      ),
    ).toBe("Changed the reason Billing API is exempt to “B”, and turned on expiry warnings");
    expect(describeAuditEntry(entry("exemption.removed", whole))).toBe(
      "Removed the exemption of Billing API",
    );
  });

  it("says when a release or a Rotation binding ended exemptions", () => {
    expect(
      describeAuditEntry(
        entry("app_registration.released", {
          appRegistration: "Billing API",
          team: "Payments",
          exemptionsEnded: [{ scope: "app_registration" }, { scope: "client_secret" }],
        }),
      ),
    ).toBe("Released Billing API from Payments, ending 2 exemptions");
    expect(
      describeAuditEntry(
        entry("app_registration.released", {
          appRegistration: "Billing API",
          team: "Payments",
          exemptionsEnded: [],
        }),
      ),
    ).toBe("Released Billing API from Payments");
    expect(
      describeAuditEntry(
        entry("rotation_binding.created", {
          appRegistration: "Billing API",
          keyVaultSecretName: "billing",
          exemptionEnded: { reason: "Pasted by hand" },
        }),
      ),
    ).toBe(
      "Bound Billing API to the Key Vault secret billing, ending its client secret’s exemption",
    );
    // A binding that started with a new client secret, and its first rotation.
    expect(
      describeAuditEntry(
        entry("rotation_binding.created", {
          appRegistration: "Billing API",
          keyVaultSecretName: "billing",
          startedFrom: "new",
          adopted: false,
        }),
      ),
    ).toBe("Bound Billing API to the Key Vault secret billing, starting with a new client secret");
    expect(
      describeAuditEntry(
        entry("rotation_binding.rotated", {
          appRegistration: "Billing API",
          keyVaultSecretName: "billing",
          first: true,
        }),
      ),
    ).toBe("Created Billing API’s first client secret for billing and wrote it to Key Vault");
    expect(
      describeAuditEntry(
        entry("rotation_binding.repaired", {
          appRegistration: "Billing API",
          keyVaultSecretName: "billing",
          clientSecret: "vendor-portal",
          exemptionEnded: { reason: "Pasted by hand" },
        }),
      ),
    ).toBe(
      "Repaired the Rotation binding billing of Billing API, adopting vendor-portal as current, ending its client secret’s exemption",
    );
  });
});

describe("Membership request labels", () => {
  const entry = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-16T09:46:00Z",
    action,
    actor: {
      type: "account",
      account: { id: "b0b0b0b0-0000-4000-8000-000000000001", displayName: "Blake Member" },
    },
    actingRole: "team_owner",
    target: { type: "membership_request", id: "x" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: "a0a0a0a0-0000-4000-8000-000000000001",
    entraTenantId: null,
    details,
  });
  const dana = { team: "Payments", displayName: "Dana Invitee" };

  it("names the audit group, actions and delivery kinds", () => {
    expect(auditGroupLabel("membership_requests")).toBe("Membership requests");
    expect(auditActionLabel("membership_request.submitted")).toBe("Membership request submitted");
    expect(auditActionLabel("membership_request.approved")).toBe("Membership request approved");
    expect(auditActionLabel("membership_request.denied")).toBe("Membership request denied");
    expect(auditActionLabel("membership_request.cancelled")).toBe("Membership request cancelled");
    expect(eventKindLabel.membership_request_submitted).toBe("Membership request");
    expect(eventKindLabel.membership_request_decided).toBe("Membership request decided");
  });

  it("describes each entry, saying when Lookout decided", () => {
    expect(describeAuditEntry(entry("membership_request.submitted", dana))).toBe(
      "Asked to join Payments",
    );
    expect(
      describeAuditEntry(entry("membership_request.approved", { ...dana, automatic: false })),
    ).toBe("Approved Dana Invitee’s request to join Payments");
    expect(
      describeAuditEntry(entry("membership_request.approved", { ...dana, automatic: true })),
    ).toBe("Approved Dana Invitee’s request to join Payments automatically: they were added to it");
    expect(describeAuditEntry(entry("membership_request.denied", dana))).toBe(
      "Denied Dana Invitee’s request to join Payments",
    );
    expect(
      describeAuditEntry(entry("membership_request.cancelled", { ...dana, automatic: false })),
    ).toBe("Cancelled their request to join Payments");
    expect(
      describeAuditEntry(entry("membership_request.cancelled", { ...dana, automatic: true })),
    ).toBe("Cancelled Dana Invitee’s request to join Payments automatically");
    expect(
      describeAuditEntry(
        entry("team.member_added", { ...dana, role: "member", via: "membership_request" }),
      ),
    ).toBe("Added Dana Invitee to Payments as Team member, by approving their Membership request");
  });
});

describe("overrides a Lock cleared", () => {
  const entry = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-16T09:46:00Z",
    action,
    actor: { type: "system", account: null },
    actingRole: "system",
    target: { type: "organization", id: "c0c0c0c0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: null,
    entraTenantId: null,
    details,
  });
  const cleared = [
    {
      kind: "rotation_binding",
      id: "b1b1b1b1-0000-4000-8000-000000000001",
      appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
      appRegistration: "Contoso Payroll API",
      keyVaultSecretName: "payroll-client-secret",
      field: "rotationThresholdDays",
      old: 21,
    },
    {
      kind: "app_registration_default",
      id: "c1c1c1c1-0000-4000-8000-000000000001",
      appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
      appRegistration: "Contoso Payroll API",
      field: "lifetimeDays",
      old: 90,
    },
  ];
  const list =
    "Rotation 21 days on the Rotation binding payroll-client-secret of Contoso Payroll API; Lifetime 90 days on the app registration default of Contoso Payroll API";

  it("says the Lifetime changed in an entry from when it had a list of allowed ones", () => {
    const lifetime = { days: 180, locked: false, allowedDays: [90, 180, 365] };
    const from = { lifetime };
    const to = { lifetime: { ...lifetime, allowedDays: [90, 180] } };
    expect(describeAuditEntry(entry("organization_defaults.changed", { from, to }))).toBe(
      "Changed the Organization defaults: Lifetime",
    );
  });

  it("names each value as the rotation schedule does, in its order", () => {
    const values = (days: number) => ({
      gracePeriod: { days, locked: false },
      deletionWarningOffset: { days, locked: false },
      rotationThreshold: { days, locked: false },
      headsUpOffset: { days, locked: false },
      lifetime: { days, locked: false },
    });
    expect(
      describeAuditEntry(
        entry("organization_defaults.changed", { from: values(1), to: values(2) }),
      ),
    ).toBe(
      "Changed the Organization defaults: Lifetime, Heads-up email, Rotation, Deletion warning email, Grace period",
    );
  });

  it("lists each with its old value, so it can be set again", () => {
    const from = { rotationThreshold: { days: 30, locked: false } };
    const to = { rotationThreshold: { days: 30, locked: true } };
    expect(describeAuditEntry(entry("organization_defaults.changed", { from, to }))).toBe(
      "Changed the Organization defaults: Rotation",
    );
    expect(
      describeAuditEntry(
        entry("organization_defaults.changed", { from, to, clearedOverrides: cleared }),
      ),
    ).toBe(`Changed the Organization defaults: Rotation. Locking cleared 2 overrides: ${list}`);
    expect(
      describeAuditEntry(
        entry("app_registration.overrides_cleared", {
          appRegistration: "Contoso Payroll API",
          cleared,
        }),
      ),
    ).toBe(`Cleared overrides of Locked Organization defaults on Contoso Payroll API: ${list}`);
    expect(
      describeAuditEntry(
        entry("organization_defaults.overrides_cleared", { clearedOverrides: cleared }),
      ),
    ).toBe(
      `Cleared overrides of Locked Organization defaults, kept from before a Lock cleared them: ${list}`,
    );
    expect(auditActionLabel("app_registration.overrides_cleared")).toBe(
      "Overrides cleared by a Lock",
    );
  });
});

describe("Team defaults", () => {
  const entry = (action: string, details: Record<string, unknown>) =>
    ({ action, details, target: { type: "test", id: "1" } }) as AuditEntry;
  const none = {
    lifetimeDays: null,
    rotationThresholdDays: null,
    headsUpOffsetDays: null,
    deletionWarningOffsetDays: null,
    locked: {},
  };

  it("names the actions", () => {
    expect(auditActionLabel("team.rotation_defaults_changed")).toBe("Team defaults changed");
    expect(auditActionLabel("team.rotation_defaults_cleared")).toBe("Team defaults cleared");
  });

  it("says what changed, from what to what", () => {
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: none,
          to: { ...none, rotationThresholdDays: 21, lifetimeDays: 365 },
        }),
      ),
    ).toBe(
      "Changed the Payments Team’s defaults: Lifetime Organization default → 365 days, Rotation Organization default → 21 days",
    );
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: { ...none, rotationThresholdDays: 21 },
          to: none,
        }),
      ),
    ).toBe("Changed the Payments Team’s defaults: Rotation 21 days → Organization default");
  });

  it("says what a Team Lock changed, and the overrides it cleared in an older entry", () => {
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: { ...none, rotationThresholdDays: 30, headsUpOffsetDays: 60 },
          to: {
            ...none,
            rotationThresholdDays: 45,
            headsUpOffsetDays: 60,
            locked: { rotationThresholdDays: true, headsUpOffsetDays: true },
          },
          clearedOverrides: [
            {
              kind: "rotation_binding",
              id: "b1",
              appRegistrationId: "a1",
              appRegistration: "billing-api",
              keyVaultSecretName: "billing-api-client-secret",
              field: "rotationThresholdDays",
              old: 20,
            },
          ],
        }),
      ),
    ).toBe(
      "Changed the Payments Team’s defaults: Heads-up email Locked at 60 days, Rotation 30 days → 45 days, Locked. Locking cleared 1 override: Rotation 20 days on the Rotation binding billing-api-client-secret of billing-api",
    );
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: { ...none, rotationThresholdDays: 45, locked: { rotationThresholdDays: true } },
          to: { ...none, rotationThresholdDays: 45 },
        }),
      ),
    ).toBe("Changed the Payments Team’s defaults: Rotation unlocked");
    expect(
      describeAuditEntry(
        entry("app_registration.overrides_cleared", {
          appRegistration: "billing-api",
          lockedBy: "team",
          team: "Payments",
          cleared: [
            {
              kind: "rotation_binding",
              id: "b1",
              appRegistrationId: "a1",
              appRegistration: "billing-api",
              keyVaultSecretName: "billing-api-client-secret",
              field: "rotationThresholdDays",
              old: 20,
            },
          ],
        }),
      ),
    ).toBe(
      "Locking the Payments Team’s defaults cleared overrides on billing-api: Rotation 20 days on the Rotation binding billing-api-client-secret of billing-api",
    );
  });

  it("says what a change of the Team's default Key Vault was, and what cleared one", () => {
    const vault = {
      registeredVaultId: "v1",
      name: "Payments production",
      vaultUri: "https://kv-payments-prod.vault.azure.net/",
    };
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: none,
          to: { ...none, vault, vaultLocked: true },
        }),
      ),
    ).toBe("Changed the Payments Team’s defaults: Key Vault none → Payments production, Locked");
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          from: { ...none, vault: { vaultUri: "https://kv-legacy.vault.azure.net/" } },
          to: {
            ...none,
            vault: { vaultUri: "https://kv-legacy.vault.azure.net/" },
            vaultLocked: true,
          },
        }),
      ),
    ).toBe("Changed the Payments Team’s defaults: Key Vault Locked to kv-legacy.vault.azure.net");
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Payments",
          reason: "vault_registered",
          from: { ...none, vault: { vaultUri: "https://kv-payments-prod.vault.azure.net/" } },
          to: { ...none, vault },
        }),
      ),
    ).toBe(
      "Registering Payments production changed the Payments Team’s defaults: Key Vault kv-payments-prod.vault.azure.net → Payments production",
    );
    const cleared = (reason: string) =>
      describeAuditEntry(
        entry("team.rotation_defaults_cleared", {
          team: "Payments",
          reason,
          clearedVault: vault,
          vaultLocked: true,
        }),
      );
    expect(cleared("vault_unshared")).toBe(
      "Unsharing Payments production cleared the Payments Team’s default Key Vault, and its Lock",
    );
    expect(cleared("vault_removed")).toBe(
      "Removing Payments production cleared the Payments Team’s default Key Vault, and its Lock",
    );
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_cleared", {
          team: "Payments",
          reason: "unregistered_vaults_not_allowed",
          clearedVault: { vaultUri: "https://kv-legacy.vault.azure.net/" },
          vaultLocked: false,
        }),
      ),
    ).toBe(
      "Allowing only Registered vaults cleared the Payments Team’s default Key Vault, kv-legacy.vault.azure.net",
    );
  });

  it("lists what an Organization Lock cleared, with the old values", () => {
    const cleared = [
      { teamId: "t1", team: "Payments", field: "rotationThresholdDays", old: 45, locked: true },
    ];
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_cleared", {
          team: "Payments",
          reason: "organization_lock",
          cleared,
        }),
      ),
    ).toBe(
      "Locking the Organization defaults cleared the Payments Team’s defaults: Rotation, 45 days, Locked",
    );
    expect(
      describeAuditEntry(
        entry("organization_defaults.changed", {
          from: { rotationThreshold: { days: 30, locked: false } },
          to: { rotationThreshold: { days: 30, locked: true } },
          clearedTeamDefaults: cleared,
        }),
      ),
    ).toBe(
      "Changed the Organization defaults: Rotation. Locking cleared 1 Team default: the Payments Team’s Rotation, 45 days, Locked",
    );
  });

  it("says which Teams' Lifetimes a lower longest one lowered, and from what", () => {
    expect(
      describeAuditEntry(
        entry("team.rotation_defaults_changed", {
          team: "Identity",
          reason: "longest_lifetime_lowered",
          from: { lifetimeDays: 365 },
          to: { lifetimeDays: 200 },
        }),
      ),
    ).toBe(
      "Lowering the longest Lifetime in the Organization defaults changed the Identity Team’s defaults: Lifetime 365 days → 200 days",
    );
    expect(
      describeAuditEntry(
        entry("organization_defaults.changed", {
          from: { lifetime: { days: 180, locked: false, maxDays: 365 } },
          to: { lifetime: { days: 180, locked: false, maxDays: 200 } },
          loweredTeamDefaults: [
            { teamId: "t1", team: "Identity", field: "lifetimeDays", old: 365, locked: false },
            { teamId: "t2", team: "Fabrikam Apps", field: "lifetimeDays", old: 300, locked: false },
          ],
        }),
      ),
    ).toBe(
      "Changed the Organization defaults: Lifetime. A lower longest Lifetime lowered 2 Team defaults: the Identity Team’s Lifetime, 365 days; the Fabrikam Apps Team’s Lifetime, 300 days",
    );
  });
});

describe("retired app registration defaults", () => {
  const entry = (action: string, details: Record<string, unknown>) =>
    ({ action, details, target: { type: "test", id: "1" } }) as AuditEntry;

  it("says what the upgrade removed, and what became of the vault", () => {
    expect(auditActionLabel("app_registration.rotation_default_removed")).toBe(
      "App registration default removed",
    );
    expect(
      describeAuditEntry(
        entry("app_registration.rotation_default_removed", {
          appRegistration: "ledger-export",
          vaultUri: "https://kv-payments-prod.vault.azure.net/",
          lifetimeDays: 365,
          rotationThresholdDays: null,
          extraRecipients: ["finance-ops@contoso.example"],
          team: "Payments",
          vaultBecameTeamDefault: true,
        }),
      ),
    ).toBe(
      "Removed the app registration default of ledger-export on upgrade: vault kv-payments-prod.vault.azure.net, Lifetime 365 days, extra address finance-ops@contoso.example. Its vault became the Payments Team’s default Key Vault.",
    );
    expect(
      describeAuditEntry(
        entry("app_registration.rotation_default_removed", {
          appRegistration: "billing-api",
          vaultUri: null,
          extraRecipients: [],
          vaultBecameTeamDefault: false,
        }),
      ),
    ).toBe("Removed the app registration default of billing-api on upgrade.");
    expect(
      describeAuditEntry(
        entry("organization_defaults.app_registration_defaults_removed", {
          removedAppRegistrationDefaults: [{}, {}],
        }),
      ),
    ).toBe(
      "Removed 2 app registration defaults on upgrade: new Rotation bindings start from their Team’s defaults",
    );
  });
});

describe("audit log export labels", () => {
  const exported = (details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-17T09:30:00Z",
    action: "audit_log.exported",
    actor: {
      type: "account",
      account: { id: "a0a0a0a0-0000-4000-8000-000000000001", displayName: "Avery Admin" },
    },
    actingRole: "organization_admin",
    target: { type: "organization", id: "c0c0c0c0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: null,
    entraTenantId: null,
    details,
  });

  it("names the group and action", () => {
    expect(auditGroupLabel("audit_log")).toBe("Audit log");
    expect(auditActionLabel("audit_log.exported")).toBe("Audit log exported");
  });

  it("says the format, whether it was filtered, and how many entries it held", () => {
    expect(describeAuditEntry(exported({ format: "csv", filters: {}, entries: 1 }))).toBe(
      "Exported the audit log as CSV: 1 entry",
    );
    expect(
      describeAuditEntry(exported({ format: "json", filters: { group: "claims" }, entries: 42 })),
    ).toBe("Exported the audit log as JSON, filtered: 42 entries");
  });
});

describe("digests sent now", () => {
  const sent = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-17T09:30:00Z",
    action,
    actor: {
      type: "account",
      account: { id: "a0a0a0a0-0000-4000-8000-000000000001", displayName: "Blake Owner" },
    },
    actingRole: "team_owner",
    target: { type: "team", id: "b0b0b0b0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: "b0b0b0b0-0000-4000-8000-000000000001",
    entraTenantId: null,
    details,
  });

  it("names the actions", () => {
    expect(auditActionLabel("team.digest_sent")).toBe("Team digest sent now");
    expect(auditActionLabel("organization_digest.sent")).toBe("Organization digest sent now");
  });

  it("says which digest went to whom", () => {
    expect(
      describeAuditEntry(
        sent("team.digest_sent", { team: "Payments", to: "recipients", recipients: 3 }),
      ),
    ).toBe("Sent the Team digest of Payments now, to its 3 recipients");
    expect(
      describeAuditEntry(sent("team.digest_sent", { team: "Payments", to: "self", recipients: 1 })),
    ).toBe("Sent the Team digest of Payments now, to themselves");
    expect(
      describeAuditEntry(sent("organization_digest.sent", { to: "recipients", recipients: 1 })),
    ).toBe("Sent the Organization digest now, to its 1 recipient");
  });
});

describe("Team extra addresses", () => {
  const entry = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-18T09:30:00Z",
    action,
    actor: {
      type: "account",
      account: { id: "a0a0a0a0-0000-4000-8000-000000000002", displayName: "Blake Rivera" },
    },
    actingRole: "team_owner",
    target: { type: "team", id: "b0b0b0b0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: "b0b0b0b0-0000-4000-8000-000000000001",
    entraTenantId: null,
    details,
  });
  const address = "it-stakeholders@contoso.example";

  it("counts a Team digest's extra addresses only where the entry has them", () => {
    const sent = { team: "Payments", to: "recipients", recipients: 5 };
    // As a Team owner or Organization admin reads it.
    expect(describeAuditEntry(entry("team.digest_sent", { ...sent, extraAddresses: 2 }))).toBe(
      "Sent the Team digest of Payments now, to its 7 recipients",
    );
    // As a Team member reads it: the server leaves the count out.
    expect(describeAuditEntry(entry("team.digest_sent", sent))).toBe(
      "Sent the Team digest of Payments now, to its 5 recipients",
    );
  });

  it("names each action", () => {
    expect(auditActionLabel("team.extra_address_added")).toBe("Extra address added");
    expect(auditActionLabel("team.extra_address_changed")).toBe("Extra address changed");
    expect(auditActionLabel("team.extra_address_removed")).toBe("Extra address removed");
  });

  it("says which address, which Team, and what it gets", () => {
    expect(
      describeAuditEntry(
        entry("team.extra_address_added", {
          team: "Payments",
          address,
          receives: { digest: true, routine: false, attention: false },
        }),
      ),
    ).toBe(`Added ${address} to the email of Payments (Team digest)`);
    expect(
      describeAuditEntry(
        entry("team.extra_address_changed", {
          team: "Payments",
          address,
          from: { digest: true, routine: false, attention: false },
          to: { digest: false, routine: true, attention: true },
        }),
      ),
    ).toBe(
      `Changed what ${address} gets of the email of Payments: Routine updates, Needs attention`,
    );
    expect(
      describeAuditEntry(
        entry("team.extra_address_changed", {
          team: "Payments",
          address,
          to: { digest: false, routine: false, attention: false },
        }),
      ),
    ).toBe(`Changed what ${address} gets of the email of Payments: nothing`);
    expect(
      describeAuditEntry(entry("team.extra_address_removed", { team: "Payments", address })),
    ).toBe(`Removed ${address} from the email of Payments`);
  });
});

describe("Team email turned on or off", () => {
  const changed = (details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-18T09:30:00Z",
    action: "team.email_opt_out_changed",
    actor: {
      type: "account",
      account: { id: "a0a0a0a0-0000-4000-8000-000000000002", displayName: "Dana Kim" },
    },
    actingRole: "team_member",
    target: { type: "team", id: "b0b0b0b0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: "b0b0b0b0-0000-4000-8000-000000000001",
    entraTenantId: null,
    details,
  });

  it("names the action", () => {
    expect(auditActionLabel("team.email_opt_out_changed")).toBe("Team email turned on or off");
  });

  it("says which group was turned on or off, from which Team", () => {
    expect(
      describeAuditEntry(changed({ team: "Payments", group: "routine", receiving: false })),
    ).toBe("Turned off Routine updates from Payments");
    expect(
      describeAuditEntry(changed({ team: "Payments", group: "digest", receiving: true })),
    ).toBe("Turned on the Team digest from Payments");
    expect(
      describeAuditEntry(changed({ team: "Payments", group: "attention", receiving: false })),
    ).toBe("Turned off Needs attention emails from Payments");
  });
});

describe("failed rotations", () => {
  const failed = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-29T10:14:00Z",
    action,
    actor: { type: "system", account: null },
    actingRole: "system",
    target: { type: "rotation_binding", id: "b1b1b1b1-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
    teamId: null,
    entraTenantId: null,
    details: {
      appRegistration: "Contoso HR Portal",
      keyVaultSecretName: "hr-portal",
      connection: "entra",
      displayName: "Contoso",
      ...details,
    },
  });
  const graph = {
    graphStatus: 400,
    graphCode: "Request_BadRequest",
    graphMessage: "The number of password credentials exceeds the limit.",
  };

  it("says what Graph said, by its status and code", () => {
    expect(describeAuditEntry(failed("rotation_binding.rotation_failed", graph))).toBe(
      "Rotation of Contoso HR Portal into hr-portal failed. Graph said: 400 Request_BadRequest",
    );
    expect(
      describeAuditEntry(failed("rotation_binding.rotation_failed", { ...graph, failing: true })),
    ).toBe(
      "Rotation of Contoso HR Portal into hr-portal failed; the binding is failing. Graph said: 400 Request_BadRequest",
    );
    expect(
      describeAuditEntry(failed("rotation_binding.rotation_failed", { graphStatus: 502 })),
    ).toBe("Rotation of Contoso HR Portal into hr-portal failed. Graph said: 502");
    expect(describeAuditEntry(failed("connection.rotation_failed", graph))).toMatch(
      /^Self-rotation of .+ failed. Graph said: 400 Request_BadRequest$/,
    );
  });

  it("ends a self-rotation's sentence, whose connection is a part of its own, with what Graph said", () => {
    const e = failed("connection.rotation_failed", { ...graph, failing: true });
    const parts = auditSentence({
      ...e,
      target: { type: "entra_tenant", id: "e1e1e1e1-0000-4000-8000-000000000001" },
    });
    expect(parts.some((p) => typeof p !== "string")).toBe(true);
    expect(parts.at(-1)).toBe(
      " failed again; it keeps failing. Graph said: 400 Request_BadRequest",
    );
  });

  it("says nothing of Graph when it said nothing", () => {
    expect(describeAuditEntry(failed("rotation_binding.rotation_failed", {}))).toBe(
      "Rotation of Contoso HR Portal into hr-portal failed",
    );
    expect(
      describeAuditEntry(failed("rotation_binding.rotation_failed", { graphStatus: "400" })),
    ).toBe("Rotation of Contoso HR Portal into hr-portal failed");
  });
});

describe("rotation refusals", () => {
  const refused = (details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-17T09:30:00Z",
    action: "rotation_binding.rotation_refused",
    actor: { type: "system", account: null },
    actingRole: "system",
    target: { type: "rotation_binding", id: "b1b1b1b1-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: "c1c1c1c1-0000-4000-8000-000000000001",
    teamId: null,
    entraTenantId: null,
    details: { appRegistration: "Contoso HR Portal", keyVaultSecretName: "hr-portal", ...details },
  });
  const other = "d1d1d1d1-0000-4000-8000-000000000001";

  it("says why the overwrite-tag check refused", () => {
    expect(describeAuditEntry(refused({ untagged: false, keyVaultSecretAppId: other }))).toBe(
      `Refused to rotate Contoso HR Portal into hr-portal: its latest version is app ${other}’s client secret; the binding is failing`,
    );
    expect(describeAuditEntry(refused({ untagged: false }))).toBe(
      "Refused to rotate Contoso HR Portal into hr-portal: its latest version’s lookout-app-id tag isn’t an application ID; the binding is failing",
    );
    expect(describeAuditEntry(refused({ untagged: true }))).toBe(
      "Refused to rotate Contoso HR Portal into hr-portal: something other than Lookout wrote its latest version; the binding is failing",
    );
  });
});

describe("Registered vault labels", () => {
  const entry = (action: string, details: Record<string, unknown>) =>
    ({ action, details, target: { type: "test", id: "1" } }) as AuditEntry;
  const vault = {
    name: "Payments production",
    vaultUri: "https://kv-contoso-pay.vault.azure.net/",
  };

  it("names the audit group and every action", () => {
    expect(auditGroupLabel("key_vaults")).toBe("Key Vaults");
    for (const action of [
      "registered",
      "updated",
      "connection_changed",
      "shared",
      "unshared",
      "removed",
    ]) {
      expect(auditActionLabel(`key_vault.${action}`)).not.toContain("key_vault");
      expect(describeAuditEntry(entry(`key_vault.${action}`, vault))).not.toContain("key_vault");
    }
  });

  it("names the connection a self-rotation is of", () => {
    for (const [details, name] of [
      [{ connection: "mail" }, "the Mail connection"],
      [{ connection: "entra", displayName: "Contoso" }, "the Entra connection of Contoso"],
      [
        { connection: "key_vault", displayName: "Vault writer" },
        "the Key Vault connection Vault writer",
      ],
    ] as const) {
      expect(describeAuditEntry(entry("connection.rotated", details))).toBe(
        `Rotated the client secret of ${name}`,
      );
      expect(
        describeAuditEntry(
          entry("connection.self_rotation_changed", { ...details, enabled: false }),
        ),
      ).toBe(`Turned self-rotation off for ${name}`);
    }
  });

  it("describes each of a Key Vault connection's", () => {
    const connection = { displayName: "Vault writer", clientId: "a-client-id" };
    for (const [action, label, says] of [
      ["created", "added", "Added the Key Vault connection Vault writer (client ID a-client-id)"],
      ["updated", "renamed", "Renamed the Key Vault connection Writer to Vault writer"],
      [
        "client_secret_replaced",
        "replaced",
        "Replaced the client secret of the Key Vault connection Vault writer",
      ],
      ["removed", "removed", "Removed the Key Vault connection Vault writer"],
    ] as const) {
      expect(auditActionLabel(`key_vault_connection.${action}`)).toMatch(
        new RegExp(`^Key Vault connection.*${label}$`),
      );
      expect(
        describeAuditEntry(
          entry(`key_vault_connection.${action}`, {
            ...connection,
            changes: { displayName: { from: "Writer", to: "Vault writer" } },
          }),
        ),
      ).toBe(says);
    }
  });

  it("describes each entry", () => {
    expect(
      describeAuditEntry(
        entry("key_vault.registered", { ...vault, connection: "Contoso workforce" }),
      ),
    ).toBe(
      "Registered the vault Payments production (https://kv-contoso-pay.vault.azure.net/), reached with Contoso workforce’s Entra connection",
    );
    expect(
      describeAuditEntry(
        entry("key_vault.updated", {
          ...vault,
          changes: { name: { from: "Payments", to: "Payments production" } },
        }),
      ),
    ).toBe("Renamed the Registered vault Payments to Payments production");
    expect(
      describeAuditEntry(
        entry("key_vault.connection_changed", {
          ...vault,
          changes: { connection: { from: "Contoso workforce", to: "Contoso B2C" } },
        }),
      ),
    ).toBe(
      "Changed how Lookout reaches the Registered vault Payments production, from Contoso workforce’s Entra connection to Contoso B2C’s",
    );
    expect(
      describeAuditEntry(
        entry("key_vault.registered", {
          ...vault,
          connection: "Vault writer",
          connectionKind: "key_vault",
        }),
      ),
    ).toBe(
      "Registered the vault Payments production (https://kv-contoso-pay.vault.azure.net/), reached with the Key Vault connection Vault writer",
    );
    for (const [from, to, says] of [
      ["entra", "key_vault", "from One’s Entra connection to the Key Vault connection Two"],
      ["key_vault", "entra", "from the Key Vault connection One to Two’s Entra connection"],
      [
        "key_vault",
        "key_vault",
        "from the Key Vault connection One to the Key Vault connection Two",
      ],
      ["entra", "entra", "from One’s Entra connection to Two’s"],
    ] as const) {
      expect(
        describeAuditEntry(
          entry("key_vault.connection_changed", {
            ...vault,
            changes: { connection: { from: "One", to: "Two" }, connectionKind: { from, to } },
          }),
        ),
      ).toBe(`Changed how Lookout reaches the Registered vault Payments production, ${says}`);
    }
    expect(
      describeAuditEntry(
        entry("key_vault_settings.updated", {
          from: { unregisteredVaults: "registered_only", connection: null },
          to: {
            unregisteredVaults: "allowed",
            connection: "Vault writer",
            keyVaultConnectionId: "aaaaaaaa-0000-4000-8000-000000000050",
          },
        }),
      ),
    ).toContain("to any vault URI, with the Key Vault connection Vault writer");
    expect(describeAuditEntry(entry("key_vault.shared", { ...vault, team: "Payments" }))).toBe(
      "Shared the Registered vault Payments production with Payments",
    );
    expect(describeAuditEntry(entry("key_vault.unshared", { ...vault, allTeams: true }))).toBe(
      "Stopped sharing the Registered vault Payments production with All Teams",
    );
    expect(auditActionLabel("key_vault_settings.updated")).toBe(
      "Setting for unregistered vaults changed",
    );
    expect(
      describeAuditEntry(
        entry("key_vault_settings.updated", {
          from: { unregisteredVaults: "allowed", connection: null, entraTenantId: null },
          to: {
            unregisteredVaults: "registered_only",
            connection: "Contoso workforce",
            entraTenantId: "aaaaaaaa-0000-4000-8000-000000000010",
          },
        }),
      ),
    ).toBe(
      "Changed what new Rotation bindings may use from any vault URI, with the app registration’s own Entra tenant’s connection to Registered vaults only (keeping Contoso workforce’s Entra connection for others)",
    );
  });
});

describe("Entra tenant labels", () => {
  const entry = (action: string, details: Record<string, unknown>) =>
    ({ action, details, target: { type: "test", id: "1" } }) as AuditEntry;

  it("says why Lookout switched an Entra tenant to list sync", () => {
    expect(auditActionLabel("entra_tenant.switched_to_list_sync")).toBe("Switched to list sync");
    const said = describeAuditEntry(
      entry("entra_tenant.switched_to_list_sync", { displayName: "Contoso customers" }),
    );
    expect(said).toBe(
      "Switched to list sync: Microsoft Graph refused delta queries for this Entra tenant.",
    );
    expect(said).not.toMatch(/B2C/);
    expect(auditOutcome("entra_tenant.switched_to_list_sync")).toBeNull();
  });
});

describe("list sync labels", () => {
  const entry = (action: string, details: Record<string, unknown>) =>
    ({ action, details, target: { type: "test", id: "1" } }) as AuditEntry;

  it("says Test the connection switched an Entra tenant back to delta query", () => {
    expect(auditActionLabel("entra_tenant.switched_to_delta_sync")).toBe(
      "Switched back to delta query",
    );
    const said = describeAuditEntry(
      entry("entra_tenant.switched_to_delta_sync", { displayName: "Contoso customers" }),
    );
    expect(said).toBe(
      "Switched back to delta query: Microsoft Graph accepted delta queries for this Entra tenant.",
    );
    expect(said).not.toMatch(/B2C/);
    expect(auditOutcome("entra_tenant.switched_to_delta_sync")).toBeNull();
  });

  it("names the list sync interval in a change to the Organization defaults", () => {
    const from = { syncIntervalSeconds: 60, listSyncIntervalSeconds: 300 };
    const to = { syncIntervalSeconds: 60, listSyncIntervalSeconds: 900 };
    expect(describeAuditEntry(entry("organization_defaults.changed", { from, to }))).toBe(
      "Changed the Organization defaults: list sync interval",
    );
  });
});

describe("bulk action labels", () => {
  const bulk = (action: string, details: Record<string, unknown>): AuditEntry => ({
    id: "1",
    at: "2026-11-30T09:30:00Z",
    action,
    actor: {
      type: "account",
      account: { id: "a0a0a0a0-0000-4000-8000-000000000001", displayName: "Avery Admin" },
    },
    actingRole: "organization_admin",
    target: { type: "bulk_action", id: "b0b0b0b0-0000-4000-8000-000000000001" },
    organizationId: "c0c0c0c0-0000-4000-8000-000000000001",
    appRegistrationId: null,
    teamId: null,
    entraTenantId: null,
    details,
  });
  const cleanup = "app_registrations.clean_up_expired";

  it("names the group and its actions", () => {
    expect(auditGroupLabel("bulk_actions")).toBe("Bulk actions");
    expect(auditActionLabel("bulk_action.started")).toBe("Bulk action started");
    expect(auditActionLabel("bulk_action.stopped")).toBe("Bulk action stopped");
    expect(auditActionLabel("bulk_action.finished")).toBe("Bulk action finished");
  });

  it("says what it does and how many rows, as its result line will", () => {
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", {
          action: cleanup,
          rows: 596,
          skipped: 290,
          clientSecrets: 668,
        }),
      ),
    ).toBe("Started cleaning up expired client secrets on 596 app registrations, skipping 290");
    expect(
      describeAuditEntry(bulk("bulk_action.started", { action: cleanup, rows: 1, skipped: 0 })),
    ).toBe("Started cleaning up expired client secrets on 1 app registration");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", { action: cleanup, done: 412, notStarted: 184, failed: 0 }),
      ),
    ).toBe(
      "Stopped cleaning up expired client secrets: 412 app registrations done, 184 not started",
    );
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", {
          action: cleanup,
          done: 593,
          failed: 3,
          clientSecretsDeleted: 1012,
        }),
      ),
    ).toBe("Cleaned up 1,012 expired client secrets on 593 app registrations; 3 failed");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", {
          action: cleanup,
          done: 2,
          failed: 0,
          clientSecretsDeleted: 3,
        }),
      ),
    ).toBe("Cleaned up 3 expired client secrets on 2 app registrations");
  });

  it("says a bulk Claim's Team, and its rows as app registrations", () => {
    const claim = "app_registrations.claim";
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", { action: claim, rows: 42, skipped: 3, team: "Payments" }),
      ),
    ).toBe("Started claiming 42 app registrations for the Payments Team, skipping 3");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", {
          action: claim,
          done: 12,
          notStarted: 30,
          failed: 0,
          team: "Payments",
        }),
      ),
    ).toBe("Stopped claiming for the Payments Team: 12 app registrations claimed, 30 not started");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: claim, done: 1, failed: 2, team: "Payments" }),
      ),
    ).toBe("Claimed 1 app registration for the Payments Team; 2 failed");
  });

  it("says a bulk Request's Team, and its rows as app registrations", () => {
    const request = "app_registrations.request";
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", { action: request, rows: 6, skipped: 1, team: "Payments" }),
      ),
    ).toBe("Started requesting 6 app registrations for the Payments Team, skipping 1");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", {
          action: request,
          done: 2,
          notStarted: 4,
          failed: 0,
          team: "Payments",
        }),
      ),
    ).toBe(
      "Stopped requesting for the Payments Team: 2 app registrations requested, 4 not started",
    );
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: request, done: 6, failed: 0, team: "Payments" }),
      ),
    ).toBe("Requested 6 app registrations for the Payments Team");
  });

  it("says a bulk Approve, Deny or Cancel's rows as requests", () => {
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", { action: "requests.approve", rows: 40, skipped: 2 }),
      ),
    ).toBe("Started approving 40 requests, skipping 2");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", { action: "requests.deny", done: 1, notStarted: 4, failed: 0 }),
      ),
    ).toBe("Stopped denying requests: 1 request denied, 4 not started");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: "requests.cancel", done: 5, failed: 1 }),
      ),
    ).toBe("Cancelled 5 requests; 1 failed");
  });

  it("says a bulk Delete's rows as Teams", () => {
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", { action: "teams.delete", rows: 3, skipped: 1 }),
      ),
    ).toBe("Started deleting 3 Teams, skipping 1");
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", { action: "teams.delete", rows: 1, skipped: 0 }),
      ),
    ).toBe("Started deleting 1 Team");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", { action: "teams.delete", done: 1, notStarted: 2, failed: 0 }),
      ),
    ).toBe("Stopped deleting Teams: 1 Team deleted, 2 not started");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: "teams.delete", done: 3, failed: 1 }),
      ),
    ).toBe("Deleted 3 Teams; 1 failed");
  });

  it("says which values a bulk update to the current defaults updates", () => {
    const update = { action: "rotation_bindings.update_to_defaults" };
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", {
          ...update,
          rows: 1204,
          skipped: 0,
          values: ["lifetimeDays", "rotationThresholdDays"],
        }),
      ),
    ).toBe("Started updating 1,204 Rotation bindings to current defaults (Lifetime, Rotation)");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", { ...update, done: 1, notStarted: 2, failed: 0 }),
      ),
    ).toBe(
      "Stopped updating Rotation bindings to current defaults: 1 Rotation binding updated, 2 not started",
    );
    expect(
      describeAuditEntry(bulk("bulk_action.finished", { ...update, done: 3, failed: 1 })),
    ).toBe("Updated 3 Rotation bindings to current defaults; 1 failed");
  });

  it("says a bulk Remove's Team or the Organization, and a Revoke's or a Resend's Invitations", () => {
    expect(
      describeAuditEntry(
        bulk("bulk_action.started", {
          action: "team_members.remove",
          rows: 12,
          skipped: 1,
          team: "Payments",
        }),
      ),
    ).toBe("Started removing 12 members from the Payments Team, skipping 1");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", {
          action: "team_members.remove",
          done: 3,
          notStarted: 4,
          failed: 0,
          team: "Payments",
        }),
      ),
    ).toBe("Stopped removing members from the Payments Team: 3 members removed, 4 not started");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: "members.remove", done: 1, failed: 2 }),
      ),
    ).toBe("Removed 1 member from the Organization; 2 failed");
    expect(
      describeAuditEntry(bulk("bulk_action.started", { action: "invitations.revoke", rows: 8 })),
    ).toBe("Started revoking 8 Invitations");
    expect(
      describeAuditEntry(
        bulk("bulk_action.stopped", {
          action: "invitations.resend",
          done: 1,
          notStarted: 2,
          failed: 0,
        }),
      ),
    ).toBe("Stopped resending Invitations: 1 Invitation resent, 2 not started");
    expect(
      describeAuditEntry(
        bulk("bulk_action.finished", { action: "invitations.resend", done: 8, failed: 0 }),
      ),
    ).toBe("Resent 8 Invitations");
  });
});

describe("Organization admin email labels", () => {
  it("names the actions on its extra addresses", () => {
    expect(auditActionLabel("organization.admin_extra_address_added")).toBe(
      "Organization admin email extra address added",
    );
    expect(auditActionLabel("organization.admin_extra_address_changed")).toBe(
      "Organization admin email extra address changed",
    );
    expect(auditActionLabel("organization.admin_extra_address_removed")).toBe(
      "Organization admin email extra address removed",
    );
    expect(deliveryReasonLabel.organization_admin_address).toBe("Organization admin extra address");
  });

  it("names an Organization admin's Opt-out", () => {
    expect(auditActionLabel("organization.admin_email_opt_out_changed")).toBe(
      "Organization admin email turned on or off",
    );
  });
});
