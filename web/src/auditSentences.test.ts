import { describe, expect, it } from "vitest";

import type { AuditEntry } from "./api/client";
import { OpenableObjects, maxLinks, sentenceLinks } from "./auditLinks";
import { auditSentence, describeAuditEntry } from "./labels";

// The IDs an entry holds, short so that a sentence's marks read easily.
const appId = "a1";
const teamId = "t1";
const bindingId = "b1";

function entry(over: Partial<AuditEntry> & Pick<AuditEntry, "action" | "details">): AuditEntry {
  return {
    id: "1",
    at: "2026-11-16T09:46:00Z",
    actor: { type: "system", account: null },
    actingRole: "system",
    target: { type: "rotation_binding", id: bindingId },
    organizationId: null,
    appRegistrationId: appId,
    teamId,
    entraTenantId: null,
    ...over,
  };
}

/**
 * The entry's sentence, with each object it names by ID in brackets, then
 * its kind and ID: "Claimed [Payroll API](app_registration a1) for
 * [Payments](team t1)". A Rotation binding's ID follows its app
 * registration's, as its page does.
 */
function marked(e: AuditEntry): string {
  return auditSentence(e)
    .map((p) => {
      if (typeof p === "string") return p;
      const id = p.appRegistrationId === undefined ? p.id : `${p.appRegistrationId}/${p.id}`;
      // The Organization's settings have no ID.
      return id === "" ? `[${p.name}](${p.type})` : `[${p.name}](${p.type} ${id})`;
    })
    .join("");
}

/** How many of the entry's names link, where the reader may open them all. */
function links(e: AuditEntry): number {
  const sentence = auditSentence(e);
  const all = new OpenableObjects([
    {
      objects: sentence.flatMap((p) => (typeof p === "string" ? [] : [{ type: p.type, id: p.id }])),
    },
  ]);
  return sentenceLinks(sentence, "contoso", all).filter((l) => l !== undefined).length;
}

const app = "Payroll API";
const binding = { appRegistration: app, appRegistrationId: appId, keyVaultSecretName: "payroll" };
const A = `[${app}](app_registration ${appId})`;
const B = `[payroll](rotation_binding ${appId}/${bindingId})`;
const T = `[Payments](team ${teamId})`;
// Words for an object, rather than its name, which link to its place (#294,
// slice 6).
const CR = "[claim request](claim_request r1)";
const D = `[defaults](team_settings ${teamId})`;
const TD = `[Team digest](team_settings ${teamId})`;
const OD = "[Organization defaults](organization)";

describe("the app registrations, Rotation bindings and Teams an audit sentence names", () => {
  it.each<[string, AuditEntry, string]>([
    [
      "a claim",
      entry({
        action: "app_registration.claimed",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app, team: "Payments", method: "entra_owner" },
      }),
      `Claimed ${A} for ${T}, as one of its Entra owners`,
    ],
    [
      "a release, with a reason",
      entry({
        action: "app_registration.released",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app, team: "Payments", reason: "moved to Identity" },
      }),
      `Released ${A} from ${T}: moved to Identity`,
    ],
    [
      "a transfer, naming both Teams and what changed",
      entry({
        action: "app_registration.transferred",
        target: { type: "app_registration", id: appId },
        teamId: "t2",
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
          exemptions: 1,
          ownValuesCleared: 1,
          bindings: [
            { bindingId, vaultShared: false, changes: [{ value: "lifetime" }] },
            { bindingId: "b2", vaultShared: null, changes: [] },
          ],
        },
      }),
      `Transferred ${A} from ${T} to [Identity](team t2), with 2 Rotation bindings and 1 exemption: 1 with setting changes, 1 own value cleared, 1 on a vault not shared with Identity`,
    ],
    [
      "a transfer with nothing on it",
      entry({
        action: "app_registration.transferred",
        target: { type: "app_registration", id: appId },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
          exemptions: 0,
          ownValuesCleared: 0,
          bindings: [],
        },
      }),
      `Transferred ${A} from ${T} to [Identity](team t2), with no Rotation bindings`,
    ],
    [
      "a transfer by an accepted Transfer request",
      entry({
        action: "app_registration.transferred",
        target: { type: "app_registration", id: appId },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
          method: "transfer_request",
          transferRequestId: "x1",
          exemptions: 0,
          bindings: [],
        },
      }),
      `Transferred ${A} from ${T} to [Identity](team t2), with no Rotation bindings, by an accepted transfer request`,
    ],
    [
      "a Transfer request sent",
      entry({
        action: "transfer_request.submitted",
        target: { type: "transfer_request", id: "x1" },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
        },
      }),
      `Asked [Identity](team t2) to take ${A} from ${T}`,
    ],
    [
      "a Transfer request accepted, linking the request",
      entry({
        action: "transfer_request.accepted",
        target: { type: "transfer_request", id: "x1" },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
        },
      }),
      `Accepted the [transfer request](transfer_request x1) for ${A}, from ${T} to [Identity](team t2)`,
    ],
    [
      "a Transfer request declined, with a reason",
      entry({
        action: "transfer_request.declined",
        target: { type: "transfer_request", id: "x1" },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
          reason: "We don't run this service.",
        },
      }),
      `Declined the [transfer request](transfer_request x1) for ${A}, from ${T} to [Identity](team t2): “We don't run this service.”`,
    ],
    [
      "a Transfer request cancelled automatically, its receiving Team gone",
      entry({
        action: "transfer_request.cancelled",
        target: { type: "transfer_request", id: "x1" },
        details: {
          appRegistration: app,
          teamId: { from: teamId, to: "t2" },
          team: { from: "Payments", to: "Identity" },
          automatic: true,
          reason: "The Identity Team was deleted.",
        },
      }),
      `Cancelled the [transfer request](transfer_request x1) for ${A}, from ${T} to [Identity](team t2), automatically: The Identity Team was deleted.`,
    ],
    [
      "a claim request, by its Team's ID in its details where the entry has none",
      entry({
        action: "claim_request.approved",
        target: { type: "claim_request", id: "r1" },
        teamId: null,
        details: { appRegistration: app, team: "Payments", teamId },
      }),
      `Approved ${T}’s ${CR} for ${A}`,
    ],
    [
      "a claim request submitted",
      entry({
        action: "claim_request.submitted",
        target: { type: "claim_request", id: "r1" },
        details: { appRegistration: app, team: "Payments", teamId },
      }),
      `Requested ${A} for ${T}`,
    ],
    [
      "a claim request Lookout denied",
      entry({
        action: "claim_request.denied",
        target: { type: "claim_request", id: "r1" },
        details: { appRegistration: app, team: "Payments", teamId, automatic: true },
      }),
      `Denied ${T}’s ${CR} for ${A} automatically`,
    ],
    [
      "a claim request cancelled",
      entry({
        action: "claim_request.cancelled",
        target: { type: "claim_request", id: "r1" },
        details: { appRegistration: app, team: "Payments", teamId },
      }),
      `Cancelled ${T}’s ${CR} for ${A}`,
    ],
    [
      "an exemption of an app registration",
      entry({
        action: "exemption.set",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app, appRegistrationId: appId, reason: "Legacy" },
      }),
      `Exempted ${A} from management: “Legacy”`,
    ],
    [
      "an exemption of a client secret, which has no page",
      entry({
        action: "exemption.removed",
        target: { type: "client_secret", id: "s1" },
        details: {
          appRegistration: app,
          appRegistrationId: appId,
          scope: "client_secret",
          clientSecret: "ci",
        },
      }),
      `Removed the exemption of the client secret ci of ${A}`,
    ],
    [
      "a change to an exemption",
      entry({
        action: "exemption.changed",
        target: { type: "app_registration", id: appId },
        details: {
          appRegistration: app,
          from: { reason: "Legacy", expiryWarnings: true },
          to: { reason: "Vendor", expiryWarnings: false },
        },
      }),
      `Changed the reason ${A} is exempt to “Vendor”, and turned off expiry warnings`,
    ],
    [
      "a change to an exemption's expiry warnings alone",
      entry({
        action: "exemption.changed",
        target: { type: "app_registration", id: appId },
        details: {
          appRegistration: app,
          from: { reason: "Legacy", expiryWarnings: false },
          to: { reason: "Legacy", expiryWarnings: true },
        },
      }),
      `Turned on expiry warnings for ${A}`,
    ],
    [
      "an app registration dropped, which is gone",
      entry({
        action: "app_registration.dropped",
        target: { type: "app_registration", id: appId },
        details: { displayName: app },
      }),
      `Dropped ${A}, 30 days after it was deleted in Entra`,
    ],
    [
      "a Note on an app registration",
      entry({
        action: "note.edited",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app },
      }),
      `Edited the [Note](app_registration ${appId}) on ${A}`,
    ],
    [
      "a Note on a Rotation binding, by the binding's ID in its details",
      entry({
        action: "note.edited",
        target: { type: "note", id: "n1" },
        details: { ...binding, bindingId },
      }),
      `Edited the Note on the Rotation binding ${B} of ${A}`,
    ],
    [
      "a Note on a client secret, which has no page",
      entry({
        action: "note.edited",
        target: { type: "note", id: "n1" },
        details: { appRegistration: app, clientSecret: "ci", clientSecretId: "s1" },
      }),
      `Edited the Note on the client secret ci of ${A}`,
    ],
    [
      "a Rotation binding created",
      entry({ action: "rotation_binding.created", details: { ...binding, adopted: true } }),
      `Bound ${A} to the Key Vault secret ${B}, adopting its current client secret`,
    ],
    [
      "a Rotation binding changed",
      entry({ action: "rotation_binding.updated", details: binding }),
      `Changed the Rotation binding ${B} of ${A}`,
    ],
    [
      "an extra address added to a Rotation binding",
      entry({
        action: "rotation_binding.extra_address_added",
        details: { ...binding, address: "ops@contoso.example" },
      }),
      `Added ops@contoso.example to the Rotation binding ${B} of ${A}`,
    ],
    [
      "a rotation",
      entry({ action: "rotation_binding.rotated", details: binding }),
      `Rotated ${A}’s client secret into ${B}`,
    ],
    [
      "a rotation forced",
      entry({ action: "rotation_binding.rotation_forced", details: binding }),
      `Forced a rotation of ${A} into ${B}`,
    ],
    [
      "a rotation that failed",
      entry({ action: "rotation_binding.rotation_failed", details: { ...binding, failing: true } }),
      `Rotation of ${A} into ${B} failed; the binding is failing`,
    ],
    [
      "a rotation that failed, ending with what Graph said",
      entry({
        action: "rotation_binding.rotation_failed",
        details: { ...binding, graphStatus: 403, graphCode: "Authorization_RequestDenied" },
      }),
      `Rotation of ${A} into ${B} failed. Graph said: 403 Authorization_RequestDenied`,
    ],
    [
      "a rotation refused, whose other app registration is Entra's ID, not a name",
      entry({
        action: "rotation_binding.rotation_refused",
        details: { ...binding, keyVaultSecretAppId: "1b2c" },
      }),
      `Refused to rotate ${A} into ${B}: its latest version is app 1b2c’s client secret; the binding is failing`,
    ],
    [
      "a write without waiting",
      entry({ action: "rotation_binding.write_now_requested", details: binding }),
      `Asked Lookout to write ${B} to Key Vault without waiting`,
    ],
    [
      "a Broken binding",
      entry({ action: "rotation_binding.broken", details: binding }),
      `The Rotation binding ${B} of ${A} is broken: its current client secret is gone from Entra`,
    ],
    [
      "a binding recovered",
      entry({ action: "rotation_binding.recovered", details: binding }),
      `The Rotation binding ${B} of ${A} is no longer broken: its current client secret is in Entra`,
    ],
    [
      "a binding repaired",
      entry({
        action: "rotation_binding.repaired",
        details: { ...binding, clientSecret: "ci" },
      }),
      `Repaired the Rotation binding ${B} of ${A}, adopting ci as current`,
    ],
    [
      "a binding paused",
      entry({ action: "rotation_binding.paused", details: binding }),
      `Paused the Rotation binding ${B}: ${A} was deleted in Entra`,
    ],
    [
      "a binding resumed",
      entry({ action: "rotation_binding.resumed", details: binding }),
      `Resumed the Rotation binding ${B}: ${A} was restored in Entra`,
    ],
    [
      "a cleanup forced, of a client secret, which has no page",
      entry({
        action: "rotation_binding.cleanup_forced",
        details: { ...binding, clientSecret: "lookout-1" },
      }),
      `Forced the cleanup of the superseded client secret lookout-1 of ${A}`,
    ],
    [
      "a cleanup",
      entry({
        action: "rotation_binding.cleaned_up",
        details: { ...binding, clientSecret: "lookout-1", forced: true },
      }),
      `Deleted the superseded client secret lookout-1 of ${A} from Entra, as forced`,
    ],
    [
      "a cleanup that failed",
      entry({
        action: "rotation_binding.cleanup_failed",
        details: { ...binding, clientSecret: "lookout-1" },
      }),
      `Couldn’t delete the superseded client secret lookout-1 of ${A} from Entra`,
    ],
    [
      "an orphan deleted",
      entry({
        action: "client_secret.orphan_deleted",
        target: { type: "client_secret", id: "s1" },
        details: { appRegistration: app, clientSecret: "old" },
      }),
      `Deleted the orphaned client secret old of ${A} from Entra`,
    ],
    [
      "an expired client secret cleaned up",
      entry({
        action: "client_secret.cleaned_up",
        details: { appRegistration: app, clientSecret: "legacy-deploy-2024", expired: true },
      }),
      `Cleaned up the expired client secret legacy-deploy-2024 of ${A}, deleting it from Entra`,
    ],
    [
      "an expired client secret Lookout couldn't confirm it deleted",
      entry({
        action: "client_secret.cleanup_unconfirmed",
        details: { appRegistration: app, clientSecret: "legacy-deploy-2024" },
      }),
      `Tried to clean up the expired client secret legacy-deploy-2024 of ${A}: it may have been deleted from Entra, but Lookout couldn’t confirm it`,
    ],
    [
      "an expired client secret cleaned up that was already gone",
      entry({
        action: "client_secret.cleaned_up",
        details: { appRegistration: app, clientSecret: "legacy-deploy-2024", alreadyGone: true },
      }),
      `Cleaned up the expired client secret legacy-deploy-2024 of ${A}, already gone from Entra`,
    ],
    [
      "an orphan reported",
      entry({
        action: "client_secret.orphan_reported",
        target: { type: "client_secret", id: "s1" },
        details: { appRegistration: app, keyId: "k1" },
      }),
      `Found the orphaned client secret [k1](client_secret ${appId}/k1) on ${A}, and left it in Entra`,
    ],
    [
      "orphans Lookout couldn't tell apart",
      entry({
        action: "client_secret.orphan_ambiguous",
        target: { type: "client_secret", id: "s1" },
        details: { appRegistration: app, clientSecret: "old" },
      }),
      `Found several client secrets named old on ${A}, so couldn’t tell which Lookout created, and left them all`,
    ],
    [
      "an app registration default changed",
      entry({
        action: "app_registration.rotation_default_changed",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app, cleared: true },
      }),
      `Cleared the app registration default of ${A}`,
    ],
    [
      "an app registration default removed, whose vault became its Team's",
      entry({
        action: "app_registration.rotation_default_removed",
        target: { type: "app_registration", id: appId },
        details: { appRegistration: app, team: "Payments", vaultBecameTeamDefault: true },
      }),
      `Removed the app registration default of ${A} on upgrade. Its vault became the ${T} Team’s default Key Vault.`,
    ],
    [
      "overrides a Team's Lock cleared, by the Team in its details, and not the list",
      entry({
        action: "app_registration.overrides_cleared",
        target: { type: "app_registration", id: appId },
        teamId: "t0",
        details: {
          appRegistration: app,
          lockedBy: "team",
          team: "Payments",
          teamId,
          cleared: [
            {
              kind: "rotation_binding",
              appRegistration: app,
              keyVaultSecretName: "payroll",
              field: "lifetimeDays",
              old: 90,
            },
          ],
        },
      }),
      `Locking the ${T} Team’s ${D} cleared overrides on ${A}: Lifetime 90 days on the Rotation binding payroll of Payroll API`,
    ],
    [
      "a Team created",
      entry({
        action: "team.created",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments" },
      }),
      `Created the Team ${T}`,
    ],
    [
      "a Team deleted, which is gone",
      entry({
        action: "team.deleted",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments" },
      }),
      `Deleted the Team ${T}`,
    ],
    [
      "a Team's digest",
      entry({
        action: "team.digest_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments", to: { cadence: "off" } },
      }),
      `Set the ${TD} of ${T} to off`,
    ],
    [
      "a Team's digest sent now",
      entry({
        action: "team.digest_sent",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments", to: "self" },
      }),
      `Sent the ${TD} of ${T} now, to themselves`,
    ],
    [
      "a Team's email turned off",
      entry({
        action: "team.email_opt_out_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments", group: "digest", receiving: false },
      }),
      `Turned off the ${TD} from ${T}`,
    ],
    [
      "an extra address of a Team's",
      entry({
        action: "team.extra_address_removed",
        target: { type: "extra_address", id: "x1" },
        appRegistrationId: null,
        details: { team: "Payments", address: "ops@contoso.example" },
      }),
      `Removed ops@contoso.example from the email of ${T}`,
    ],
    [
      "a Team's defaults",
      entry({
        action: "team.rotation_defaults_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments", from: { lifetimeDays: 90 }, to: { lifetimeDays: 30 } },
      }),
      `Changed the ${T} Team’s ${D}: Lifetime 90 days → 30 days`,
    ],
    [
      "a Team's defaults an Organization Lock cleared",
      entry({
        action: "team.rotation_defaults_cleared",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: {
          team: "Payments",
          reason: "organization_lock",
          cleared: [{ field: "lifetimeDays", old: 30 }],
        },
      }),
      `Locking the ${OD} cleared the ${T} Team’s ${D}: Lifetime, 30 days`,
    ],
    [
      "a Membership request",
      entry({
        action: "membership_request.submitted",
        target: { type: "membership_request", id: "r1" },
        appRegistrationId: null,
        details: { team: "Payments" },
      }),
      `Asked to join ${T}`,
    ],
    [
      "a member leaving a Team",
      entry({
        action: "team.member_removed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: { team: "Payments", left: true },
      }),
      `Left the Team ${T}`,
    ],
    [
      "a Registered vault shared with a Team",
      entry({
        action: "key_vault.shared",
        target: { type: "key_vault", id: "v1" },
        appRegistrationId: null,
        details: { name: "Payments prod", team: "Payments" },
      }),
      `Shared the Registered vault [Payments prod](key_vault v1) with ${T}`,
    ],
    [
      "a Registered vault shared with All Teams, which isn't a Team",
      entry({
        action: "key_vault.unshared",
        target: { type: "key_vault", id: "v1" },
        appRegistrationId: null,
        teamId: null,
        details: { name: "Payments prod", allTeams: true },
      }),
      `Stopped sharing the Registered vault [Payments prod](key_vault v1) with All Teams`,
    ],
  ])("names them in %s", (_, e, want) => {
    expect(marked(e)).toBe(want);
    expect(links(e)).toBeLessThanOrEqual(maxLinks);
  });

  it("names an object plain where the entry holds no ID for it, as older entries don't", () => {
    const e = entry({
      action: "rotation_binding.rotated",
      appRegistrationId: null,
      teamId: null,
      target: { type: "rotation_binding", id: bindingId },
      details: { appRegistration: app, keyVaultSecretName: "payroll" },
    });
    // A binding's page is under its app registration's, so it needs that ID too.
    expect(marked(e)).toBe("Rotated Payroll API’s client secret into payroll");
    expect(describeAuditEntry(e)).toBe("Rotated Payroll API’s client secret into payroll");
  });
});

describe("the members an audit sentence names", () => {
  const sam = { accountId: "m1", displayName: "Sam Lee" };
  const robin = { accountId: "m2", displayName: "Robin Diaz" };
  const S = "[Sam Lee](account m1)";
  const R = "[Robin Diaz](account m2)";
  const teamEntry = (action: string, details: Record<string, unknown>) =>
    entry({
      action,
      target: { type: "account", id: sam.accountId },
      appRegistrationId: null,
      details: { team: "Payments", ...details },
    });

  it.each<[string, AuditEntry, string, number]>([
    [
      "a role changed",
      entry({
        action: "member.role_changed",
        target: { type: "account", id: "m1" },
        appRegistrationId: null,
        teamId: null,
        details: { displayName: "Sam Lee", from: "member", to: "admin" },
      }),
      `Changed ${S} from Member to Organization admin`,
      1,
    ],
    [
      "an Organization admin made a member, ending their Opt-outs",
      entry({
        action: "member.role_changed",
        target: { type: "account", id: "m1" },
        appRegistrationId: null,
        teamId: null,
        details: {
          displayName: "Sam Lee",
          from: "admin",
          to: "member",
          adminEmailOptOutsEnded: ["attention", "claim_requests"],
        },
      }),
      `Changed ${S} from Organization admin to Member, ending their Opt-outs of Organization admin email (Needs attention, Claim requests)`,
      1,
    ],
    [
      "a member removed, who is gone",
      entry({
        action: "member.removed",
        target: { type: "account", id: "m1" },
        appRegistrationId: null,
        teamId: null,
        details: { displayName: "Sam Lee" },
      }),
      `Removed ${S} from the Organization`,
      1,
    ],
    [
      "a Team member added in another's place",
      teamEntry("team.member_added", { ...sam, role: "owner", replacing: robin }),
      `Added ${S} to ${T} as Team owner, in place of ${R}`,
      3,
    ],
    [
      "a Team member added by a Membership request",
      teamEntry("team.member_added", { ...sam, role: "member", via: "membership_request" }),
      `Added ${S} to ${T} as Team member, by approving their Membership request`,
      2,
    ],
    [
      "a Team member's role changed",
      teamEntry("team.member_role_changed", { ...sam, from: "member", to: "owner" }),
      `Changed ${S} in ${T} from Team member to Team owner`,
      2,
    ],
    [
      "a Team member removed with the Organization",
      teamEntry("team.member_removed", { ...sam, removedFromOrganization: true }),
      `Removed ${S} from ${T}, with the Organization`,
      2,
    ],
    [
      "Team ownership transferred",
      teamEntry("team.ownership_transferred", { from: robin, to: sam }),
      `Transferred Team ownership of ${T} from ${R} to ${S}`,
      3,
    ],
    [
      "a Membership request approved",
      teamEntry("membership_request.approved", { ...sam, automatic: true }),
      `Approved ${S}’s [request](membership_request m1) to join ${T} automatically: they were added to it`,
      3,
    ],
    [
      "a Membership request denied",
      teamEntry("membership_request.denied", sam),
      `Denied ${S}’s [request](membership_request m1) to join ${T}`,
      3,
    ],
    [
      "a Membership request Lookout cancelled",
      teamEntry("membership_request.cancelled", { ...sam, automatic: true }),
      `Cancelled ${S}’s [request](membership_request m1) to join ${T} automatically`,
      3,
    ],
    [
      "a Membership request its requester cancelled, who isn't named",
      teamEntry("membership_request.cancelled", sam),
      `Cancelled their [request](membership_request m1) to join ${T}`,
      2,
    ],
  ])("names them in %s", (_, e, want, n) => {
    expect(marked(e)).toBe(want);
    expect(links(e)).toBe(n);
  });

  it("names a member plain in an entry that holds no ID for them", () => {
    expect(
      marked(
        teamEntry("team.member_added", {
          displayName: "Sam Lee",
          role: "owner",
          replacing: { displayName: "Robin Diaz" },
        }),
      ),
    ).toBe(`Added Sam Lee to ${T} as Team owner, in place of Robin Diaz`);
  });
});

describe("the vaults and connections an audit sentence names", () => {
  const V = "[Payments prod](key_vault v1)";
  const W = "[Payments dev](key_vault v2)";
  const KV = "[Vault writer](key_vault_connection k1)";
  const E = "[Contoso](entra_tenant e1)";
  const vaultEntry = (action: string, details: Record<string, unknown>, over = {}) =>
    entry({
      action,
      target: { type: "key_vault", id: "v1" },
      appRegistrationId: null,
      teamId: null,
      entraTenantId: "e1",
      details: {
        name: "Payments prod",
        vaultUri: "https://contoso-payments.vault.azure.net/",
        ...details,
      },
      ...over,
    });

  it.each<[string, AuditEntry, string, number]>([
    [
      "a vault registered with a Key Vault connection",
      vaultEntry("key_vault.registered", {
        connection: "Vault writer",
        connectionKind: "key_vault",
        keyVaultConnectionId: "k1",
      }),
      `Registered the vault ${V} (https://contoso-payments.vault.azure.net/), reached with the Key Vault connection ${KV}`,
      2,
    ],
    [
      "a vault registered with an Entra connection, the entry's Entra tenant",
      vaultEntry("key_vault.registered", { connection: "Contoso", connectionKind: "entra" }),
      `Registered the vault ${V} (https://contoso-payments.vault.azure.net/), reached with ${E}’s Entra connection`,
      2,
    ],
    [
      "a vault registered with a Key Vault connection before its ID was recorded",
      vaultEntry("key_vault.registered", {
        connection: "Vault writer",
        connectionKind: "key_vault",
      }),
      `Registered the vault ${V} (https://contoso-payments.vault.azure.net/), reached with the Key Vault connection Vault writer`,
      1,
    ],
    [
      "a vault's connection changed from an Entra connection to a Key Vault connection",
      vaultEntry(
        "key_vault.connection_changed",
        {
          changes: {
            connection: { from: "Contoso", to: "Vault writer" },
            connectionKind: { from: "entra", to: "key_vault" },
            keyVaultConnectionId: { from: null, to: "k1" },
            entraTenantId: { from: "e1", to: null },
          },
        },
        { entraTenantId: "e9" },
      ),
      `Changed how Lookout reaches the Registered vault ${V}, from ${E}’s Entra connection to the Key Vault connection ${KV}`,
      3,
    ],
    [
      "a vault's connection changed between two Entra connections",
      vaultEntry(
        "key_vault.connection_changed",
        {
          changes: {
            connection: { from: "Contoso", to: "Fabrikam" },
            connectionKind: { from: "entra", to: "entra" },
            keyVaultConnectionId: { from: null, to: null },
            entraTenantId: { from: "e1", to: "e2" },
          },
        },
        { entraTenantId: "e2" },
      ),
      `Changed how Lookout reaches the Registered vault ${V}, from ${E}’s Entra connection to [Fabrikam](entra_tenant e2)’s`,
      3,
    ],
    [
      "a vault's connection changed before their IDs were recorded, but for the new one's Entra tenant",
      vaultEntry(
        "key_vault.connection_changed",
        {
          changes: {
            connection: { from: "Vault writer", to: "Contoso" },
            connectionKind: { from: "key_vault", to: "entra" },
          },
        },
        { entraTenantId: "e1" },
      ),
      `Changed how Lookout reaches the Registered vault ${V}, from the Key Vault connection Vault writer to ${E}’s Entra connection`,
      2,
    ],
    [
      "the setting for unregistered vaults, naming one connection once",
      entry({
        action: "key_vault_settings.updated",
        target: { type: "organization", id: "o1" },
        appRegistrationId: null,
        teamId: null,
        details: {
          from: {
            unregisteredVaults: "allowed",
            connection: "Vault writer",
            entraTenantId: "e1",
            keyVaultConnectionId: "k1",
          },
          to: {
            unregisteredVaults: "registered_only",
            connection: "Vault writer",
            entraTenantId: "e1",
            keyVaultConnectionId: "k1",
          },
        },
      }),
      `Changed [what new Rotation bindings may use](organization) from any vault URI, with the Key Vault connection ${KV} to Registered vaults only (keeping the Key Vault connection ${KV} for others)`,
      2,
    ],
    [
      "the setting for unregistered vaults, from an Entra connection to none",
      entry({
        action: "key_vault_settings.updated",
        target: { type: "organization", id: "o1" },
        appRegistrationId: null,
        teamId: null,
        details: {
          from: { unregisteredVaults: "allowed", connection: "Contoso", entraTenantId: "e1" },
          to: { unregisteredVaults: "allowed", connection: null, entraTenantId: null },
        },
      }),
      `Changed [what new Rotation bindings may use](organization) from any vault URI, with ${E}’s Entra connection to any vault URI, with the app registration’s own Entra tenant’s connection`,
      2,
    ],
    [
      "a Rotation binding created on a Registered vault",
      entry({
        action: "rotation_binding.created",
        details: { ...binding, registeredVaultId: "v1", registeredVault: "Payments prod" },
      }),
      `Bound ${A} to the Key Vault secret ${B} in ${V}`,
      3,
    ],
    [
      "a Rotation binding created on an unregistered vault, or one its reader may not know",
      entry({ action: "rotation_binding.created", details: binding }),
      `Bound ${A} to the Key Vault secret ${B}`,
      2,
    ],
    [
      "a Rotation binding created with a new client secret, on a Registered vault",
      entry({
        action: "rotation_binding.created",
        details: {
          ...binding,
          startedFrom: "new",
          adopted: false,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
        },
      }),
      `Bound ${A} to the Key Vault secret ${B} in ${V}, starting with a new client secret`,
      3,
    ],
    [
      "a Rotation binding created with a new client secret, on an unregistered vault",
      entry({
        action: "rotation_binding.created",
        details: { ...binding, startedFrom: "new", adopted: false },
      }),
      `Bound ${A} to the Key Vault secret ${B}, starting with a new client secret`,
      2,
    ],
    [
      "a Rotation binding's first client secret written",
      entry({ action: "rotation_binding.rotated", details: { ...binding, first: true } }),
      `Created ${A}’s first client secret for ${B} and wrote it to Key Vault`,
      2,
    ],
    [
      "a Rotation binding moved to another Registered vault",
      entry({
        action: "rotation_binding.updated",
        details: {
          ...binding,
          from: {
            vaultUri: "https://a.vault.azure.net/",
            registeredVaultId: "v2",
            registeredVault: "Payments dev",
          },
          to: {
            vaultUri: "https://b.vault.azure.net/",
            registeredVaultId: "v1",
            registeredVault: "Payments prod",
          },
        },
      }),
      // Named as it was, vault first, as the move says where it went.
      `Changed the Rotation binding [Payments dev / payroll](rotation_binding ${appId}/${bindingId}) of ${A}, moving it to ${V}`,
      3,
    ],
    [
      "a Rotation binding changed on the same vault",
      entry({
        action: "rotation_binding.updated",
        details: {
          ...binding,
          from: {
            vaultUri: "https://b.vault.azure.net/",
            registeredVaultId: "v1",
            registeredVault: "Payments prod",
          },
          to: {
            vaultUri: "https://b.vault.azure.net/",
            registeredVaultId: "v1",
            registeredVault: "Payments prod",
          },
        },
      }),
      `Changed the Rotation binding [Payments prod / payroll](rotation_binding ${appId}/${bindingId}) of ${A}`,
      2,
    ],
    [
      "a Rotation binding deleted from a Registered vault, leaving its client secrets: its name is plain, as it's gone",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: true,
          kept: {
            current: [
              { keyId: "k1", clientSecret: "Lookout: payroll 2026-10-02", expiresAt: null },
            ],
            superseded: [
              { keyId: "k2", clientSecret: "Lookout: payroll 2025-10-17", expiresAt: null },
            ],
            pending: [],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, which wrote to ${V}, leaving [2 client secrets](client_secret ${appId}/k1) in Entra`,
      3,
    ],
    [
      "a Rotation binding deleted from an unregistered vault, or one its reader may not know",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          kept: {
            current: [],
            superseded: [],
            pending: [{ keyId: "k3", clientSecret: "", expiresAt: null }],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, leaving [1 client secret](client_secret ${appId}/k3) in Entra`,
      2,
    ],
    [
      "a Broken Rotation binding deleted: its current client secret was gone from Entra already",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          kept: {
            current: [{ keyId: "k1", clientSecret: "", expiresAt: null, inEntra: false }],
            superseded: [
              {
                keyId: "k2",
                clientSecret: "Lookout: payroll 2025-10-17",
                expiresAt: null,
                inEntra: true,
              },
            ],
            pending: [],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, leaving [1 client secret](client_secret ${appId}/k2) in Entra`,
      2,
    ],
    [
      "a Rotation binding deleted before it had a client secret",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: false,
          kept: { current: [], superseded: [], pending: [] },
        },
      }),
      `Deleted the Rotation binding payroll of ${A} in ${V}: the binding had no client secret yet`,
      2,
    ],
    [
      "a Rotation binding deleted before it had a client secret, on an unregistered vault",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          keyVaultSecretWritten: false,
          kept: { current: [], superseded: [], pending: [] },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}: the binding had no client secret yet`,
      1,
    ],
    [
      "a Rotation binding deleted whose first rotation was interrupted: no write is recorded, so its vault is only named",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: false,
          kept: {
            current: [],
            superseded: [],
            pending: [{ keyId: "k3", clientSecret: "", expiresAt: null, inEntra: true }],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A} in ${V}, leaving [1 client secret](client_secret ${appId}/k3) in Entra`,
      3,
    ],
    [
      "a Rotation binding deleted whose interrupted rotation's client secret a sync proved gone: its vault is only named",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: false,
          kept: {
            current: [],
            superseded: [],
            pending: [{ keyId: "k3", clientSecret: "", expiresAt: null, inEntra: false }],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A} in ${V}, leaving nothing in Entra`,
      2,
    ],
    [
      "a Rotation binding deleted that wrote to its vault, leaving an interrupted rotation's client secret too",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: true,
          kept: {
            current: [{ keyId: "k1", clientSecret: "a", expiresAt: null, inEntra: true }],
            superseded: [],
            pending: [{ keyId: "k3", clientSecret: "", expiresAt: null, inEntra: true }],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, which wrote to ${V}, leaving [2 client secrets](client_secret ${appId}/k1) in Entra`,
      3,
    ],
    [
      "a Rotation binding deleted on a Registered vault, from before entries said whether it wrote: its vault is only named",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          kept: {
            current: [{ keyId: "k1", clientSecret: "a", expiresAt: null, inEntra: true }],
            superseded: [],
            pending: [],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A} in ${V}, leaving [1 client secret](client_secret ${appId}/k1) in Entra`,
      3,
    ],
    [
      "a Rotation binding deleted that adopted its client secret, and never wrote to the vault",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: false,
          kept: {
            current: [{ keyId: "k1", clientSecret: "hr-portal", expiresAt: null, inEntra: true }],
            superseded: [],
            pending: [],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A} in ${V}, leaving [1 client secret](client_secret ${appId}/k1) in Entra`,
      3,
    ],
    [
      "a Broken Rotation binding deleted, whose only client secret was gone from Entra already",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          registeredVaultId: "v1",
          registeredVault: "Payments prod",
          keyVaultSecretWritten: true,
          kept: {
            current: [{ keyId: "k1", clientSecret: "", expiresAt: null, inEntra: false }],
            superseded: [],
            pending: [],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, which wrote to ${V}, leaving nothing in Entra`,
      2,
    ],
    [
      "a Rotation binding deleted, whose interrupted rotation's client secret a sync proved gone",
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          kept: {
            current: [],
            superseded: [],
            pending: [{ keyId: "k3", clientSecret: "", expiresAt: null, inEntra: false }],
          },
        },
      }),
      `Deleted the Rotation binding payroll of ${A}, leaving nothing in Entra`,
      1,
    ],
    [
      "a Team's default Key Vault changed",
      entry({
        action: "team.rotation_defaults_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: {
          team: "Payments",
          from: {
            vault: {
              vaultUri: "https://a.vault.azure.net/",
              registeredVaultId: "v2",
              name: "Payments dev",
            },
          },
          to: {
            vault: {
              vaultUri: "https://b.vault.azure.net/",
              registeredVaultId: "v1",
              name: "Payments prod",
            },
            vaultLocked: true,
          },
        },
      }),
      `Changed the ${T} Team’s ${D}: Key Vault ${W} → ${V}, Locked`,
      3,
    ],
    [
      "a Team's default Key Vault, a vault URI, that registering it made the Registered vault",
      entry({
        action: "team.rotation_defaults_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: {
          team: "Payments",
          reason: "vault_registered",
          from: { vault: { vaultUri: "https://contoso-payments.vault.azure.net/" } },
          to: {
            vault: {
              vaultUri: "https://contoso-payments.vault.azure.net/",
              registeredVaultId: "v1",
              name: "Payments prod",
            },
          },
        },
      }),
      `Registering ${V} changed the ${T} Team’s ${D}: Key Vault contoso-payments.vault.azure.net → ${V}`,
      3,
    ],
    [
      "a Team's default Key Vault Locked",
      entry({
        action: "team.rotation_defaults_changed",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: {
          team: "Payments",
          from: {
            vault: {
              vaultUri: "https://b.vault.azure.net/",
              registeredVaultId: "v1",
              name: "Payments prod",
            },
          },
          to: {
            vault: {
              vaultUri: "https://b.vault.azure.net/",
              registeredVaultId: "v1",
              name: "Payments prod",
            },
            vaultLocked: true,
          },
        },
      }),
      `Changed the ${T} Team’s ${D}: Key Vault Locked to ${V}`,
      3,
    ],
    [
      "a Team's default Key Vault cleared by unsharing it",
      entry({
        action: "team.rotation_defaults_cleared",
        target: { type: "team", id: teamId },
        appRegistrationId: null,
        details: {
          team: "Payments",
          reason: "vault_unshared",
          clearedVault: {
            vaultUri: "https://b.vault.azure.net/",
            registeredVaultId: "v1",
            name: "Payments prod",
          },
          vaultLocked: true,
        },
      }),
      `Unsharing ${V} cleared the ${T} Team’s [default Key Vault](team_settings ${teamId}), and its Lock`,
      3,
    ],
  ])("names them in %s", (_, e, want, n) => {
    expect(marked(e)).toBe(want);
    expect(links(e)).toBe(n);
  });
});

describe("the places an audit sentence names (#294, slice 6)", () => {
  const secret = `[ci](client_secret ${appId}/k1)`;
  const P = `[Payments](team ${teamId})`;
  const onApp = (action: string, details: Record<string, unknown>) =>
    entry({
      action,
      target: { type: "app_registration", id: appId },
      details: { appRegistration: app, ...details },
    });
  const onTeam = (action: string, details: Record<string, unknown>, id = teamId) =>
    entry({
      action,
      target: { type: "team", id },
      appRegistrationId: null,
      details: { team: "Payments", ...details },
    });
  const onOrganization = (action: string, details: Record<string, unknown>) =>
    entry({
      action,
      target: { type: "organization", id: "o1" },
      appRegistrationId: null,
      teamId: null,
      details,
    });

  it.each<[string, AuditEntry, string, number]>([
    // A client secret, by its name or key ID, beside its app registration.
    [
      "a Note on a client secret",
      onApp("note.edited", { clientSecret: "ci", clientSecretId: "c1", clientSecretKeyId: "k1" }),
      `Edited the Note on the client secret ${secret} of ${A}`,
      2,
    ],
    [
      "a client secret exempted",
      onApp("exemption.set", {
        scope: "client_secret",
        clientSecret: "ci",
        clientSecretKeyId: "k1",
        reason: "Owned by the vendor",
      }),
      `Exempted the client secret ${secret} of ${A} from management: “Owned by the vendor”`,
      2,
    ],
    [
      "a client secret's exemption removed",
      onApp("exemption.removed", {
        scope: "client_secret",
        clientSecret: "ci",
        clientSecretKeyId: "k1",
      }),
      `Removed the exemption of the client secret ${secret} of ${A}`,
      2,
    ],
    [
      "a cleanup forced",
      entry({
        action: "rotation_binding.cleanup_forced",
        details: { ...binding, clientSecret: "ci", keyId: "k1" },
      }),
      `Forced the cleanup of the superseded client secret ${secret} of ${A}`,
      2,
    ],
    [
      "a cleanup, by key ID where the client secret has no name",
      entry({ action: "rotation_binding.cleaned_up", details: { ...binding, keyId: "k1" } }),
      `Deleted the superseded client secret [k1](client_secret ${appId}/k1) of ${A} from Entra`,
      2,
    ],
    [
      "a cleanup that failed",
      entry({
        action: "rotation_binding.cleanup_failed",
        details: { ...binding, clientSecret: "ci", keyId: "k1" },
      }),
      `Couldn’t delete the superseded client secret ${secret} of ${A} from Entra`,
      2,
    ],
    [
      "a binding repaired, with the client secret it adopted",
      entry({
        action: "rotation_binding.repaired",
        details: { ...binding, clientSecret: "ci", clientSecretKeyId: "k1" },
      }),
      `Repaired the Rotation binding ${B} of ${A}, adopting ${secret} as current`,
      3,
    ],
    [
      "an orphan deleted",
      onApp("client_secret.orphan_deleted", { clientSecret: "ci", keyId: "k1" }),
      `Deleted the orphaned client secret ${secret} of ${A} from Entra`,
      2,
    ],
    [
      "an expired client secret cleaned up",
      onApp("client_secret.cleaned_up", { clientSecret: "ci", keyId: "k1" }),
      `Cleaned up the expired client secret ${secret} of ${A}, deleting it from Entra`,
      2,
    ],
    [
      "an expired client secret Lookout couldn't confirm it deleted",
      onApp("client_secret.cleanup_unconfirmed", { clientSecret: "ci", keyId: "k1" }),
      `Tried to clean up the expired client secret ${secret} of ${A}: it may have been deleted from Entra, but Lookout couldn’t confirm it`,
      2,
    ],
    [
      "several client secrets with one name, by the first of their key IDs",
      onApp("client_secret.orphan_ambiguous", { clientSecret: "ci", keyIds: ["k1", "k2"] }),
      `Found several client secrets named ${secret} on ${A}, so couldn’t tell which Lookout created, and left them all`,
      2,
    ],
    // Requests, by the words for them.
    [
      "a claim request approved",
      entry({
        action: "claim_request.approved",
        target: { type: "claim_request", id: "r1" },
        details: { appRegistration: app, team: "Payments" },
      }),
      `Approved ${P}’s [claim request](claim_request r1) for ${A}`,
      3,
    ],
    [
      "a member added by an approved Membership request",
      onTeam("team.member_added", {
        accountId: "m1",
        displayName: "Sam Lee",
        role: "member",
        via: "membership_request",
        membershipRequestId: "mr1",
      }),
      `Added [Sam Lee](account m1) to ${P} as Team member, by approving their [Membership request](membership_request mr1)`,
      3,
    ],
    // An Invitation and an extra address, by their address.
    [
      "an Invitation",
      entry({
        action: "invitation.sent",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example" },
      }),
      "Invited [ana@fabrikam.example](invitation i1)",
      1,
    ],
    [
      "an Invitation to be an Organization admin",
      entry({
        action: "invitation.sent",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example", role: "admin" },
      }),
      "Invited [ana@fabrikam.example](invitation i1) as an Organization admin",
      1,
    ],
    [
      "an Invitation to be an Organization admin accepted",
      entry({
        action: "invitation.accepted",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example", role: "admin", alreadyMember: false },
      }),
      "Accepted the Invitation to [ana@fabrikam.example](invitation i1) as an Organization admin",
      1,
    ],
    [
      "an Invitation accepted by someone already a member, whose role stays",
      entry({
        action: "invitation.accepted",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example", role: "admin", alreadyMember: true },
      }),
      "Accepted the Invitation to [ana@fabrikam.example](invitation i1)",
      1,
    ],
    [
      "an Invitation’s role changed",
      entry({
        action: "invitation.role_changed",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example", from: "member", to: "admin" },
      }),
      "Changed the Invitation to [ana@fabrikam.example](invitation i1) from Member to Organization admin",
      1,
    ],
    [
      "an Invitation revoked",
      entry({
        action: "invitation.revoked",
        target: { type: "invitation", id: "i1" },
        appRegistrationId: null,
        teamId: null,
        details: { email: "ana@fabrikam.example" },
      }),
      "Revoked the Invitation to [ana@fabrikam.example](invitation i1)",
      1,
    ],
    [
      "a Team's extra address",
      onTeam("team.extra_address_added", {
        extraAddressId: "x1",
        address: "it-ops@contoso.example",
        receives: { digest: true },
      }),
      `Added [it-ops@contoso.example](extra_address x1) to the email of ${P} (Team digest)`,
      2,
    ],
    [
      "a Team's extra address removed, which is gone",
      onTeam("team.extra_address_removed", {
        extraAddressId: "x1",
        address: "it-ops@contoso.example",
      }),
      `Removed it-ops@contoso.example from the email of ${P}`,
      1,
    ],
    [
      "an extra address of the Organization digest",
      onOrganization("organization.digest_extra_address_added", {
        extraAddressId: "x2",
        address: "audit@contoso.example",
        version: "admin",
      }),
      "Added [audit@contoso.example](extra_address x2) to the Organization digest (Admin version)",
      1,
    ],
    [
      "an extra address of Organization admin email",
      onOrganization("organization.admin_extra_address_added", {
        extraAddressId: "x3",
        address: "lookout-admins@contoso.example",
        receives: { routine: false, attention: true, claimRequests: false },
      }),
      "Added [lookout-admins@contoso.example](extra_address x3) to [Organization admin email](organization) (Needs attention)",
      1,
    ],
    [
      "an extra address of Organization admin email changed",
      onOrganization("organization.admin_extra_address_changed", {
        extraAddressId: "x3",
        address: "lookout-admins@contoso.example",
        from: { routine: false, attention: true, claimRequests: false },
        to: { routine: true, attention: true, claimRequests: true },
      }),
      "Changed what [lookout-admins@contoso.example](extra_address x3) gets of [Organization admin email](organization): Routine updates, Needs attention, Claim requests",
      1,
    ],
    [
      "an extra address of Organization admin email that gets nothing, removed",
      onOrganization("organization.admin_extra_address_removed", {
        extraAddressId: "x3",
        address: "lookout-admins@contoso.example",
        receives: { routine: false, attention: false, claimRequests: false },
      }),
      // Gone, so the sentence links the tab it was on, by its words.
      "Removed lookout-admins@contoso.example from [Organization admin email](organization)",
      1,
    ],
    // An Organization admin's own Opt-outs of Organization admin email.
    [
      "Organization admin email's Needs attention turned off",
      onOrganization("organization.admin_email_opt_out_changed", {
        group: "attention",
        receiving: false,
      }),
      "Turned off Needs attention emails as an Organization admin",
      0,
    ],
    [
      "Organization admin email's Claim requests turned on",
      onOrganization("organization.admin_email_opt_out_changed", {
        group: "claim_requests",
        receiving: true,
      }),
      "Turned on Claim requests as an Organization admin",
      0,
    ],
    [
      "Organization admin email's Routine updates turned off",
      onOrganization("organization.admin_email_opt_out_changed", {
        group: "routine",
        receiving: false,
      }),
      "Turned off Routine updates as an Organization admin",
      0,
    ],
    // A Team's settings, by the words for them.
    [
      "a Team's email group turned on",
      onTeam("team.email_opt_out_changed", { group: "routine", receiving: true }),
      `Turned on [Routine updates](team_settings ${teamId}) from ${P}`,
      2,
    ],
    [
      "a Team's Needs attention email turned off",
      onTeam("team.email_opt_out_changed", { group: "attention", receiving: false }),
      `Turned off [Needs attention](team_settings ${teamId}) emails from ${P}`,
      2,
    ],
    // The Organization's settings, by the words for them.
    [
      "the Organization defaults changed",
      onOrganization("organization_defaults.changed", {
        from: { lifetime: 90 },
        to: { lifetime: 30 },
      }),
      `Changed the ${OD}: Lifetime`,
      1,
    ],
    [
      "overrides an Organization Lock cleared, and not the list",
      onApp("app_registration.overrides_cleared", {
        lockedBy: "organization",
        cleared: [
          {
            kind: "rotation_binding",
            appRegistration: app,
            keyVaultSecretName: "payroll",
            field: "lifetimeDays",
            old: 90,
          },
        ],
      }),
      `Cleared overrides of Locked ${OD} on ${A}: Lifetime 90 days on the Rotation binding payroll of Payroll API`,
      2,
    ],
    [
      "the time zone",
      onOrganization("organization.time_zone_changed", { from: "UTC", to: "Europe/London" }),
      "Changed the Organization’s [time zone](organization) from UTC to Europe/London",
      1,
    ],
    [
      "the Orphan handling",
      onOrganization("organization.orphan_handling_changed", { from: "report_only", to: "delete" }),
      "Changed the [Orphan handling](organization) from Report only to Delete",
      1,
    ],
    [
      "the schedule for extra addresses",
      onOrganization("organization.digest_extra_schedule_changed", { to: { cadence: "off" } }),
      "Set the [Organization digest to extra addresses](organization) to off",
      1,
    ],
    // A Subscription, the reader's own.
    [
      "a Subscription",
      entry({
        action: "subscription.created",
        target: { type: "subscription", id: "s1" },
        appRegistrationId: null,
        teamId: null,
        details: {},
      }),
      "Created a [Subscription](subscription s1)",
      1,
    ],
    [
      "a Subscription deleted, which is gone",
      entry({
        action: "subscription.deleted",
        target: { type: "subscription", id: "s1" },
        appRegistrationId: null,
        teamId: null,
        details: {},
      }),
      "Deleted a Subscription",
      0,
    ],
  ])("names them in %s", (_, e, want, n) => {
    expect(marked(e)).toBe(want);
    expect(links(e)).toBe(n);
  });
});

describe("the client secrets a deleted Rotation binding left", () => {
  it("link, unmarked, to their tab when there are several, and only those still in Entra", () => {
    const sentence = auditSentence(
      entry({
        action: "rotation_binding.deleted",
        details: {
          ...binding,
          kept: {
            current: [{ keyId: "k1", clientSecret: "", expiresAt: null, inEntra: false }],
            superseded: [
              { keyId: "k2", clientSecret: "a", expiresAt: null, inEntra: true },
              { keyId: "k3", clientSecret: "b", expiresAt: null, inEntra: true },
            ],
            pending: [],
          },
        },
      }),
    );
    expect(sentence).toContainEqual({
      type: "client_secret",
      id: "k2",
      name: "2 client secrets",
      appRegistrationId: appId,
      // Words for them, heard with the app registration's name.
      words: true,
      about: [app],
      anyOf: ["k2", "k3"],
    });
  });
});

// A Key Vault secret's name is unique only within its vault, so a sentence
// names a Rotation binding vault first, "contoso-prod / test-secret": by
// the Registered vault the entry records, where the reader may know it, or
// else by its vault URI's host; an entry with neither, written before
// entries recorded the vault, names it alone (ui-review-at-scale.md §5.8).
describe("a Rotation binding, named vault first (#398)", () => {
  const onVault = {
    ...binding,
    keyVaultSecretName: "test-secret",
    vaultUri: "https://kv-prod.vault.azure.net/",
    registeredVaultId: "v1",
    registeredVault: "contoso-prod",
  };
  // As a reader outside its Team gets it, or an entry from before.
  const unregistered = {
    ...binding,
    keyVaultSecretName: "test-secret",
    vaultUri: "https://kv-prod.vault.azure.net/",
  };
  const P = `[contoso-prod / test-secret](rotation_binding ${appId}/${bindingId})`;
  const H = `[kv-prod.vault.azure.net / test-secret](rotation_binding ${appId}/${bindingId})`;

  it.each([
    ["rotation_binding.rotated", {}, `Rotated ${A}’s client secret into ${P}`],
    ["rotation_binding.rotation_failed", {}, `Rotation of ${A} into ${P} failed`],
    [
      "rotation_binding.rotation_refused",
      { untagged: true },
      `Refused to rotate ${A} into ${P}: something other than Lookout wrote its latest version; the binding is failing`,
    ],
    ["rotation_binding.rotation_forced", {}, `Forced a rotation of ${A} into ${P}`],
    [
      "rotation_binding.write_now_requested",
      {},
      `Asked Lookout to write ${P} to Key Vault without waiting`,
    ],
    [
      "rotation_binding.broken",
      {},
      `The Rotation binding ${P} of ${A} is broken: its current client secret is gone from Entra`,
    ],
    [
      "rotation_binding.recovered",
      {},
      `The Rotation binding ${P} of ${A} is no longer broken: its current client secret is in Entra`,
    ],
    ["rotation_binding.paused", {}, `Paused the Rotation binding ${P}: ${A} was deleted in Entra`],
    [
      "rotation_binding.resumed",
      {},
      `Resumed the Rotation binding ${P}: ${A} was restored in Entra`,
    ],
    [
      "rotation_binding.extra_address_added",
      { address: "oncall@contoso.example" },
      `Added oncall@contoso.example to the Rotation binding ${P} of ${A}`,
    ],
  ])("names it in %s", (action, more, want) => {
    expect(marked(entry({ action, details: { ...onVault, ...more } }))).toBe(want);
    // By its host where the entry names no Registered vault.
    expect(marked(entry({ action, details: { ...unregistered, ...more } }))).toBe(
      want.replaceAll(P, H),
    );
    // Alone where it names no vault at all.
    expect(marked(entry({ action, details: { ...binding, ...more } }))).toBe(
      want.replaceAll(P, `[payroll](rotation_binding ${appId}/${bindingId})`),
    );
  });

  it("gives what draws it the binding, and only where it has a vault", () => {
    const part = (details: Record<string, unknown>) =>
      auditSentence(entry({ action: "rotation_binding.rotated", details })).find(
        (p) => typeof p !== "string" && p.type === "rotation_binding",
      );
    expect(part(onVault)).toMatchObject({
      name: "contoso-prod / test-secret",
      binding: {
        registeredVault: { name: "contoso-prod" },
        vaultUri: "https://kv-prod.vault.azure.net/",
        keyVaultSecretName: "test-secret",
      },
    });
    expect(part(unregistered)).toMatchObject({
      binding: { registeredVault: null, vaultUri: "https://kv-prod.vault.azure.net/" },
    });
    expect(part(binding)).not.toHaveProperty("binding");
  });

  it("names it on a Note", () => {
    const e = entry({
      action: "note.edited",
      target: { type: "rotation_binding", id: bindingId },
      details: { ...onVault, bindingId },
    });
    expect(marked(e)).toBe(`Edited the Note on the Rotation binding ${P} of ${A}`);
  });

  it("names it alone where creating it names its Registered vault, and vault first where not", () => {
    const created = (details: Record<string, unknown>) =>
      marked(entry({ action: "rotation_binding.created", details: { ...details, adopted: true } }));
    expect(created(onVault)).toBe(
      `Bound ${A} to the Key Vault secret [test-secret](rotation_binding ${appId}/${bindingId}) in [contoso-prod](key_vault v1), adopting its current client secret`,
    );
    expect(created(unregistered)).toBe(
      `Bound ${A} to the Key Vault secret ${H}, adopting its current client secret`,
    );
  });

  it("names a deleted one, which is gone, as plain text, vault first where nothing else names it", () => {
    const deleted = (details: Record<string, unknown>) =>
      marked(entry({ action: "rotation_binding.deleted", details: { ...details, kept: {} } }));
    expect(deleted(onVault)).toBe(
      `Deleted the Rotation binding test-secret of ${A} in [contoso-prod](key_vault v1): the binding had no client secret yet`,
    );
    expect(deleted(unregistered)).toBe(
      `Deleted the Rotation binding kv-prod.vault.azure.net / test-secret of ${A}: the binding had no client secret yet`,
    );
  });

  it("names each override a Lock cleared vault first", () => {
    const e = entry({
      action: "app_registration.overrides_cleared",
      target: { type: "app_registration", id: appId },
      details: {
        appRegistration: app,
        appRegistrationId: appId,
        cleared: [
          {
            kind: "rotation_binding",
            id: "b1",
            appRegistration: app,
            keyVaultSecretName: "test-secret",
            vaultUri: "https://kv-prod.vault.azure.net/",
            registeredVault: "contoso-prod",
            field: "rotationThresholdDays",
            old: 20,
          },
          // An unregistered one, as entries record it now.
          {
            kind: "rotation_binding",
            id: "b2",
            appRegistration: app,
            keyVaultSecretName: "test-secret",
            vaultUri: "https://kv-dev.vault.azure.net/",
            registeredVaultId: null,
            registeredVault: null,
            field: "lifetimeDays",
            old: 90,
          },
          // One from before entries recorded the vault.
          {
            kind: "rotation_binding",
            id: "b3",
            appRegistration: app,
            keyVaultSecretName: "old-secret",
            field: "headsUpOffsetDays",
            old: 45,
          },
        ],
      },
    });
    expect(describeAuditEntry(e)).toContain(
      "rotation threshold 20 days on the Rotation binding contoso-prod / test-secret of Payroll API; Lifetime 90 days on the Rotation binding kv-dev.vault.azure.net / test-secret of Payroll API; heads-up offset 45 days on the Rotation binding old-secret of Payroll API",
    );
  });
});
