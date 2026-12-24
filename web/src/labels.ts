import type {
  AppRegistration,
  AuditEntry,
  AuditObject,
  BulkActionName,
  ClientSecret,
  ClaimRequest,
  DigestCadence,
  DigestWeekday,
  EntraTenant,
  Invitation,
  Management,
  NotificationDelivery,
  OrganizationAdminEmailGroup,
  OwnershipTransfer,
  Role,
  RotationBinding,
  RotationValues,
  SelfRotation,
  TeamEmailGroup,
  TeamRole,
  TransferRequest,
  WriteMode,
} from "./api/client";
import { bindingLabel, type NamedBinding } from "./bindingNames";
import { onMonthDay } from "./digests";
import { vaultHost } from "./keyVaults";

/** How the UI names each role, in the glossary's words. */
export const roleLabel: Record<Role, string> = {
  admin: "Organization admin",
  member: "Member",
};

export const teamRoleLabel: Record<TeamRole, string> = {
  owner: "Team owner",
  member: "Team member",
};

/** How the UI names each group of a Team's email, in the glossary's words. */
export const teamEmailGroupLabel: Record<TeamEmailGroup, string> = {
  digest: "Team digest",
  routine: "Routine updates",
  attention: "Needs attention",
};

/** What each group of a Team's email holds, in a few words. */
export const teamEmailGroupKinds: Record<TeamEmailGroup, string> = {
  digest: "The scheduled summary",
  routine: "Heads-up, Rotated, Deletion warning, Deleted",
  attention: "Rotation failed, Broken binding, expiring client secrets",
};

/** The three groups of Organization admin email, in the order every view shows them. */
export const adminEmailGroups: OrganizationAdminEmailGroup[] = [
  "routine",
  "attention",
  "claimRequests",
];

/** How the UI names each group of Organization admin email, in the glossary's words. */
export const adminEmailGroupLabel: Record<OrganizationAdminEmailGroup, string> = {
  routine: "Routine updates",
  attention: "Needs attention",
  claimRequests: "Claim requests",
};

/** How each group of Organization admin email reads in a sentence: "Turn off Needs attention emails as an Organization admin?" */
export const adminEmailGroupInSentence: Record<OrganizationAdminEmailGroup, string> = {
  routine: "Routine updates",
  attention: "Needs attention emails",
  claimRequests: "Claim requests",
};

/** Each group of Organization admin email by the name the server stores, as in a stop link or the audit log. */
export const adminEmailGroupByStoredName: Record<string, OrganizationAdminEmailGroup> = {
  routine: "routine",
  attention: "attention",
  claim_requests: "claimRequests",
};

/** What each group of Organization admin email holds, in a sentence. */
export const adminEmailGroupKinds: Record<OrganizationAdminEmailGroup, string> = {
  routine: "Lookout rotated a connection’s client secret.",
  attention:
    "A connection, a Registered vault or a Rotation binding has a problem or works again, or Lookout found an orphaned client secret.",
  claimRequests: "A Team asks to claim an app registration.",
};

/**
 * When a digest goes out, in a sentence: "Mondays at 08:00,
 * Europe/London.", or "Monthly on the 15th at 08:00, Europe/London.", and
 * for a day some months don't have, "Monthly on the 31st, or the month’s
 * last day, at 08:00, Europe/London."
 */
export function describeDigestSchedule(d: {
  cadence: DigestCadence;
  weekday: DigestWeekday;
  monthDay: number;
  time: string;
  timeZone: string;
}): string {
  if (d.cadence === "off") return "It’s off.";
  const day = d.weekday.charAt(0).toUpperCase() + d.weekday.slice(1);
  const when =
    d.cadence === "daily"
      ? "Every day"
      : d.cadence === "monthly"
        ? `Monthly ${onMonthDay(d.monthDay)}`
        : `${day}s`;
  return `${when} at ${d.time}, ${d.timeZone}.`;
}

/** Each group of a Team's email inside a sentence: "Turned off Routine updates". */
const teamEmailGroupInSentence: Record<string, string> = {
  digest: "the Team digest",
  routine: "Routine updates",
  attention: "Needs attention emails",
};

/** Each group of Organization admin email's name, as stored. */
const adminEmailGroupName: Record<string, string> = {
  routine: "Routine updates",
  attention: "Needs attention",
  claim_requests: "Claim requests",
};

type TransferTeam = OwnershipTransfer["teams"][number];

/** Describes what a Team ownership transfer does to one Team. */
export function describeTransferTeam(t: TransferTeam, transfer: OwnershipTransfer): string {
  const target = {
    added: `${transfer.target.displayName} joins as Team owner`,
    promoted: `${transfer.target.displayName} becomes Team owner`,
    unchanged: `${transfer.target.displayName} is already Team owner`,
  }[t.target];
  const source = {
    demoted: `${transfer.source.displayName} becomes Team member`,
    removed: `${transfer.source.displayName} leaves the Team`,
  }[t.source];
  return `${target}; ${source}`;
}

export const invitationStatusLabel: Record<Invitation["status"], string> = {
  pending: "Pending",
  expired: "Expired",
  accepted: "Accepted",
  declined: "Declined",
  revoked: "Revoked",
};

export const deliveryStatusLabel: Record<NotificationDelivery["status"], string> = {
  pending: "Pending",
  sending: "Sending",
  sent: "Sent",
  failed: "Failed",
  unknown: "May have been sent",
};

/**
 * Why a notification email went to its recipient, as the Email deliveries
 * page names it. Which Subscription matched is never said.
 */
export const deliveryReasonLabel: Record<NonNullable<NotificationDelivery["reason"]>, string> = {
  team_member: "Team member",
  team_owner: "Team owner",
  team_recipient: "Recipient",
  team_address: "Extra address",
  subscription: "Subscription",
  organization_admin: "Organization admin",
  organization_digest: "Organization digest",
  organization_digest_address: "Organization digest extra address",
  organization_admin_address: "Organization admin extra address",
  invitee: "Invitee",
  requester: "Requester",
  test: "Test recipient",
};

export const eventKindLabel: Record<NotificationDelivery["eventKind"], string> = {
  invitation: "Invitation",
  mail_connection_test: "Test email",
  claim_request_submitted: "Claim request",
  claim_request_decided: "Claim request decided",
  membership_request_submitted: "Membership request",
  membership_request_decided: "Membership request decided",
  app_registration_transferred: "App registration transferred",
  transfer_request_submitted: "Transfer request",
  transfer_request_decided: "Transfer request declined or cancelled",
  rotated: "Rotated",
  rotation_failed: "Rotation failed",
  deleted: "Deleted",
  broken_binding: "Broken binding",
  deleted_in_entra: "Deleted in Entra",
  connection_rotated: "Connection rotated",
  connection_rotation_failed: "Connection rotation failed",
  connection_expiry_warning: "Connection expiry warning",
  connection_expiry_unknown: "Connection expiry unknown",
  check_failing: "Check failing",
  check_recovered: "Check recovered",
  heads_up: "Heads-up",
  deletion_warning: "Deletion warning",
  expiry_warning: "Expiry warning",
  expired: "Expired",
  extra_address_added: "Extra address added",
};

/** How the UI names what Lookout is doing about a connection's client secret. */
export const selfRotationStatusLabel: Record<SelfRotation["status"], string> = {
  scheduled: "On",
  pending: "Not checked yet",
  disabled: "Off",
  blocked: "Can’t rotate",
  expiry_unknown: "Expiry unknown",
  rotation_failing: "Failing",
};

/**
 * Each self-rotation status in a few words that still say what it's about,
 * for a master list row's pill, beside a Write access that may say Yes.
 */
export const selfRotationShortLabel: Record<SelfRotation["status"], string> = {
  scheduled: "Self-rotating",
  pending: "Self-rotation not checked",
  disabled: "Self-rotation off",
  blocked: "Can’t self-rotate",
  expiry_unknown: "Self-rotation expiry unknown",
  rotation_failing: "Self-rotation failing",
};

/** The tone of each self-rotation status's pill. */
export const selfRotationTone: Record<
  SelfRotation["status"],
  "success" | "neutral" | "warning" | "danger"
> = {
  scheduled: "success",
  pending: "neutral",
  disabled: "neutral",
  blocked: "warning",
  expiry_unknown: "warning",
  rotation_failing: "danger",
};

/** How the UI names each Rotation binding state. */
export const bindingStateLabel: Record<RotationBinding["state"], string> = {
  active: "Active",
  failing: "Failing",
  broken: "Broken",
  paused: "Paused",
};

/** The tone of each Rotation binding state's pill. */
export const bindingStateTone: Record<RotationBinding["state"], "success" | "warning" | "danger"> =
  {
    active: "success",
    failing: "danger",
    broken: "danger",
    paused: "warning",
  };

export const actingRoleLabel: Record<AuditEntry["actingRole"], string> = {
  platform_operator: "Platform operator",
  organization_admin: "Organization admin",
  organization_member: "Organization member",
  team_owner: "Team owner",
  team_member: "Team member",
  invitee: "Invitee",
  system: "System",
};

/**
 * How the audit log's filter names each action group the API lists. A
 * group it doesn't know yet shows as the API names it.
 */
const auditGroupLabels: Record<string, string> = {
  organization: "Organization",
  platform_operators: "Platform operators",
  membership: "Membership",
  teams: "Teams",
  membership_requests: "Membership requests",
  connections: "Connections",
  key_vaults: "Key Vaults",
  settings: "Settings",
  notifications: "Notifications",
  app_registrations: "App registrations",
  claims: "Claims",
  rotation: "Rotation",
  cleanup: "Cleanup",
  bulk_actions: "Bulk actions",
  audit_log: "Audit log",
};

export function auditGroupLabel(group: string): string {
  return auditGroupLabels[group] ?? group;
}

/**
 * How the audit log's filter names each action the API lists. An action it
 * doesn't know yet shows as the API names it.
 */
const auditActionLabels: Record<string, string> = {
  "organization.created": "Organization created",
  "platform_operator.granted": "Platform operator role granted",
  "platform_operator.revoked": "Platform operator role revoked",
  "platform_operator.config_revoked": "Platform operator role revoked by config",
  "member.role_changed": "Member’s role changed",
  "member.removed": "Member removed",
  "invitation.sent": "Invitation sent",
  "invitation.resent": "Invitation resent",
  "invitation.role_changed": "Invitation’s role changed",
  "invitation.revoked": "Invitation revoked",
  "invitation.accepted": "Invitation accepted",
  "invitation.declined": "Invitation declined",
  "team.member_added": "Team member added",
  "team.member_role_changed": "Team member’s role changed",
  "team.member_removed": "Team member removed",
  "team.ownership_transferred": "Team ownership transferred",
  "team.created": "Team created",
  "team.deleted": "Team deleted",
  "membership_request.submitted": "Membership request submitted",
  "membership_request.approved": "Membership request approved",
  "membership_request.denied": "Membership request denied",
  "membership_request.cancelled": "Membership request cancelled",
  "entra_tenant.registered": "Entra tenant registered",
  "entra_tenant.updated": "Entra tenant changed",
  "entra_tenant.removed": "Entra tenant removed",
  "entra_tenant.switched_to_list_sync": "Switched to list sync",
  "entra_tenant.switched_to_delta_sync": "Switched back to delta query",
  "key_vault.registered": "Vault registered",
  "key_vault.updated": "Registered vault renamed",
  "key_vault.connection_changed": "Registered vault’s connection changed",
  "key_vault.shared": "Registered vault shared",
  "key_vault.unshared": "Registered vault no longer shared",
  "key_vault.removed": "Registered vault removed",
  "key_vault_settings.updated": "Setting for unregistered vaults changed",
  "key_vault_connection.created": "Key Vault connection added",
  "key_vault_connection.updated": "Key Vault connection renamed",
  "key_vault_connection.client_secret_replaced": "Key Vault connection’s client secret replaced",
  "key_vault_connection.removed": "Key Vault connection removed",
  "mail_connection.created": "Mail connection set up",
  "mail_connection.updated": "Mail connection changed",
  "connection.self_rotation_changed": "Self-rotation turned on or off",
  "connection.rotated": "Connection’s client secret rotated",
  "connection.rotation_failed": "Self-rotation failed",
  "connection.cleaned_up": "Connection’s superseded client secret removed",
  "organization_defaults.changed": "Organization defaults changed",
  "organization_defaults.overrides_cleared": "Overrides of Locked defaults cleared",
  "organization_defaults.app_registration_defaults_removed": "App registration defaults removed",
  "organization.time_zone_changed": "Time zone changed",
  "organization.orphan_handling_changed": "Orphan handling changed",
  "subscription.created": "Subscription created",
  "subscription.updated": "Subscription changed",
  "subscription.deleted": "Subscription deleted",
  "team.digest_changed": "Team digest changed",
  "organization_digest.changed": "Organization digest changed",
  "team.digest_sent": "Team digest sent now",
  "team.email_opt_out_changed": "Team email turned on or off",
  "team.extra_address_added": "Extra address added",
  "team.extra_address_changed": "Extra address changed",
  "team.extra_address_removed": "Extra address removed",
  "organization_digest.sent": "Organization digest sent now",
  "organization.digest_extra_address_added": "Organization digest extra address added",
  "organization.digest_extra_address_changed": "Organization digest extra address changed",
  "organization.digest_extra_address_removed": "Organization digest extra address removed",
  "organization.digest_extra_schedule_changed":
    "Organization digest extra addresses' schedule changed",
  "organization.extra_address_settings_changed": "Allowed domains changed",
  "organization.admin_extra_address_added": "Organization admin email extra address added",
  "organization.admin_extra_address_changed": "Organization admin email extra address changed",
  "organization.admin_extra_address_removed": "Organization admin email extra address removed",
  "organization.admin_email_opt_out_changed": "Organization admin email turned on or off",
  "app_registration.dropped": "App registration dropped",
  "note.edited": "Note edited",
  "app_registration.claimed": "Claimed",
  "app_registration.released": "Released",
  "app_registration.transferred": "Transferred",
  "transfer_request.submitted": "Transfer requested",
  "transfer_request.accepted": "Transfer accepted",
  "transfer_request.declined": "Transfer declined",
  "transfer_request.cancelled": "Transfer cancelled",
  "claim_request.submitted": "Claim request submitted",
  "claim_request.approved": "Claim request approved",
  "claim_request.denied": "Claim request denied",
  "claim_request.cancelled": "Claim request cancelled",
  "exemption.set": "Exemption set",
  "exemption.changed": "Exemption changed",
  "exemption.removed": "Exemption removed",
  "rotation_binding.created": "Rotation binding created",
  "rotation_binding.updated": "Rotation binding changed",
  "rotation_binding.deleted": "Rotation binding deleted",
  "rotation_binding.extra_address_added": "Rotation binding extra address added",
  "rotation_binding.rotation_forced": "Rotation forced",
  "rotation_binding.write_now_requested": "Write now requested",
  "rotation_binding.rotated": "Rotated",
  "rotation_binding.rotation_failed": "Rotation failed",
  "rotation_binding.rotation_refused": "Rotation refused",
  "rotation_binding.broken": "Rotation binding broken",
  "rotation_binding.recovered": "Rotation binding recovered",
  "rotation_binding.repaired": "Rotation binding repaired",
  "rotation_binding.paused": "Rotation binding paused",
  "rotation_binding.resumed": "Rotation binding resumed",
  "app_registration.rotation_default_changed": "App registration default changed",
  "app_registration.rotation_default_removed": "App registration default removed",
  "app_registration.overrides_cleared": "Overrides cleared by a Lock",
  "team.rotation_defaults_changed": "Team defaults changed",
  "team.rotation_defaults_cleared": "Team defaults cleared",
  "rotation_binding.cleanup_forced": "Cleanup forced",
  "rotation_binding.cleaned_up": "Cleaned up",
  "rotation_binding.cleanup_failed": "Cleanup failed",
  "audit_log.exported": "Audit log exported",
  "client_secret.orphan_deleted": "Orphaned client secret deleted",
  "client_secret.orphan_reported": "Orphaned client secret reported",
  "client_secret.orphan_ambiguous": "Orphaned client secret ambiguous",
  "client_secret.cleaned_up": "Expired client secret cleaned up",
  "client_secret.cleanup_unconfirmed": "Expired client secret cleanup unconfirmed",
  "bulk_action.started": "Bulk action started",
  "bulk_action.stopped": "Bulk action stopped",
  "bulk_action.finished": "Bulk action finished",
};

export function auditActionLabel(action: string): string {
  return auditActionLabels[action] ?? action;
}

/**
 * The status pill an audit entry's action gets, for the outcomes worth
 * spotting in a long log: a failure, a Broken binding, a pause. Most
 * actions get none.
 */
export function auditOutcome(action: string): { label: string; tone: "danger" | "warning" } | null {
  if (action.endsWith("_failed")) return { label: "Failed", tone: "danger" };
  switch (action) {
    case "rotation_binding.broken":
      return { label: "Broken", tone: "danger" };
    case "rotation_binding.rotation_refused":
      return { label: "Refused", tone: "danger" };
    case "rotation_binding.paused":
      return { label: "Paused", tone: "warning" };
    default:
      return null;
  }
}

/**
 * Which groups of a Team's email an extra address gets, as an audit entry
 * records them: "Team digest, Needs attention", or "nothing".
 */
function describeReceives(receives: unknown): string {
  if (typeof receives !== "object" || receives === null) return "nothing";
  const r = receives as Record<string, unknown>;
  const on = (["digest", "routine", "attention"] as const)
    .filter((g) => r[g] === true)
    .map((g) => teamEmailGroupLabel[g]);
  return on.length === 0 ? "nothing" : on.join(", ");
}

/**
 * Which groups of Organization admin email an extra address gets, in the
 * audit log's words: "Needs attention, Claim requests", or "nothing".
 */
function describeAdminReceives(receives: unknown): string {
  if (typeof receives !== "object" || receives === null) return "nothing";
  const r = receives as Record<string, unknown>;
  const on = adminEmailGroups.filter((g) => r[g] === true).map((g) => adminEmailGroupLabel[g]);
  return on.length === 0 ? "nothing" : on.join(", ");
}

function text(details: Record<string, unknown>, key: string): string {
  const v = details[key];
  return typeof v === "string" ? v : "";
}

/**
 * Describes a change to the Allowed domains and the Notification contact:
 * "Allowed fabrikam.example, and removed tailspin.example, blocking 2
 * extra addresses".
 */
function describeExtraAddressSettingsChange(d: Record<string, unknown>): string {
  const side = (v: unknown) => {
    const o = typeof v === "object" && v !== null ? (v as Record<string, unknown>) : {};
    const domains = Array.isArray(o.domains)
      ? o.domains.filter((x): x is string => typeof x === "string")
      : [];
    return {
      any: o.anyDomain === true,
      domains,
      contact: typeof o.notificationContact === "string" ? o.notificationContact : "",
    };
  };
  const from = side(d.from);
  const to = side(d.to);
  const parts: string[] = [];
  const added = to.domains.filter((x) => !from.domains.includes(x));
  const removed = from.domains.filter((x) => !to.domains.includes(x));
  if (added.length > 0) parts.push(`allowed ${added.join(", ")}`);
  if (removed.length > 0) parts.push(`removed ${removed.join(", ")}`);
  if (from.any !== to.any) parts.push(to.any ? "allowed any domain" : "turned off Any domain");
  if (from.contact !== to.contact) {
    parts.push(
      to.contact === ""
        ? "removed the Notification contact"
        : `set the Notification contact to ${to.contact}`,
    );
  }
  const what = parts.length > 0 ? parts.join(", and ") : "changed the allowed domains";
  const sentence = what.charAt(0).toUpperCase() + what.slice(1);
  const blocked = typeof d.blocked === "number" ? d.blocked : 0;
  if (blocked === 0) return sentence;
  return `${sentence}, blocking ${String(blocked)} extra ${blocked === 1 ? "address" : "addresses"}`;
}

/** What an audit entry's details.changes say one field changed from and to. */
function changeOf(changes: unknown, field: string): { from: string; to: string } {
  const all = typeof changes === "object" && changes !== null ? changes : {};
  const change = (all as Record<string, unknown>)[field];
  const c = typeof change === "object" && change !== null ? change : {};
  return {
    from: text(c as Record<string, unknown>, "from"),
    to: text(c as Record<string, unknown>, "to"),
  };
}

/**
 * A connection as an audit entry names it: by its Entra tenant's display name,
 * or its own. Entries from before Key Vault connections have no kind.
 */
function auditedConnection(name: string, kind: string, id?: string): AuditSentence {
  return kind === "key_vault"
    ? s`the Key Vault connection ${named("key_vault_connection", id, name)}`
    : s`${named("entra_tenant", id, name)}’s Entra connection`;
}

/**
 * The setting for unregistered vaults, as an audit entry's from and to hold
 * it. The connection is named whether or not it has an effect.
 */
function unregisteredVaults(value: unknown): AuditSentence {
  const d = record(value);
  const kvId = text(d, "keyVaultConnectionId");
  const connection =
    typeof d.connection === "string"
      ? kvId
        ? auditedConnection(d.connection, "key_vault", kvId)
        : auditedConnection(d.connection, "entra", text(d, "entraTenantId"))
      : ["the app registration’s own Entra tenant’s connection"];
  return d.unregisteredVaults === "allowed"
    ? s`any vault URI, with ${connection}`
    : s`Registered vaults only (keeping ${connection} for others)`;
}

/** Who an audit entry says a Registered vault is, or was, shared with. */
function sharedWith(e: AuditEntry): AuditName | string {
  return e.details.allTeams === true ? "All Teams" : team(e);
}

/**
 * An object an audit sentence names, which has a place, a page or a tab or
 * list that shows it: its type and ID, by which the page's objects say
 * whether the reader may open it, and its name as the entry recorded it,
 * which is the link's text.
 */
export interface AuditName {
  type: AuditObject["type"];
  /**
   * Its ID, as the page's objects name it. The Organization's settings have
   * none: there's one Organization a page, so its objects name them once.
   */
  id: string;
  name: string;
  /**
   * Whether name is words that describe it, such as "this Entra tenant",
   * rather than its name, and so already say its kind.
   */
  description?: true;
  /**
   * Whether name is words for it, such as "claim request" or "defaults",
   * rather than its name. Under the cap of links, a name links first.
   */
  words?: true;
  /**
   * The names in its sentence that say which one words are, which a screen
   * reader hears after them: "claim request, Payments, Payroll API".
   */
  about?: string[];
  /**
   * The tab or page of its place that shows this part of it, such as a
   * Team's Defaults, or an app registration's Note on its Details tab. It's
   * linked from the page of the object itself.
   */
  place?:
    | "defaults"
    | "notifications"
    | "details"
    | "extra-addresses"
    | "organization-admin-email"
    | "key-vaults";
  /**
   * The app registration of a Rotation binding or a client secret, whose
   * page shows it.
   */
  appRegistrationId?: string;
  /**
   * A Rotation binding named vault first, which `BindingName` draws: name is
   * its text, "contoso-prod / test-secret".
   */
  binding?: NamedBinding;
  /**
   * The Team of a request or an extra address, whose requests or tab shows
   * it, or of a bulk action on its members, whose result page is under it.
   * An extra address with none is the Organization digest's.
   */
  teamId?: string;
  /** A bulk action's action, which says where its result page is. */
  bulkAction?: BulkActionName;
  /**
   * Several client secrets with one name, by key ID: it links, to their
   * tab, if any one of them may be opened.
   */
  anyOf?: string[];
  /**
   * Another name in the sentence these words stand in for, where it isn't
   * a link: they link only if it doesn't, so the two never link to one
   * place twice. Such as "Organization admin email", for an extra address
   * removed since, which its tab no longer shows.
   */
  insteadOf?: Pick<AuditName, "type" | "id">;
}

/** An audit entry's sentence: its words, and the objects it names, in order. */
export type AuditSentence = (string | AuditName)[];

/**
 * A sentence from a template, whose values are words or the objects it
 * names: s`Claimed ${app} for ${team}`. A value that's a sentence itself
 * joins in, and adjacent words are joined.
 */
function s(
  strings: TemplateStringsArray,
  ...values: (string | AuditName | AuditSentence)[]
): AuditSentence {
  const out: AuditSentence = [];
  const push = (part: string | AuditName) => {
    const last = out.at(-1);
    if (typeof part === "string" && typeof last === "string") out[out.length - 1] = last + part;
    else if (part !== "") out.push(part);
  };
  strings.forEach((str, i) => {
    push(str);
    const v = values[i];
    if (v === undefined) return;
    if (Array.isArray(v)) v.forEach(push);
    else push(v);
  });
  return out;
}

/**
 * The entry's target, by the name its sentence gives it. Only a target
 * with a page is ever a link (AuditObject).
 */
function target(e: AuditEntry, name: string): AuditName {
  return { type: e.target.type as AuditObject["type"], id: e.target.id, name };
}

/**
 * The entry's target, by words that describe it and so say its kind
 * already: "this Entra tenant", "Mail connection".
 */
function described(e: AuditEntry, words: string): AuditName {
  return { ...target(e, words), description: true };
}

/**
 * What Microsoft Graph said of a failed rotation, to end its sentence with:
 * its status and code, from the entry's details, in the last error's form,
 * or "" if it said nothing. The message and request IDs are in the details.
 */
function graphSaid(d: Record<string, unknown>): string {
  if (typeof d.graphStatus !== "number") return "";
  const code = text(d, "graphCode");
  return `. Graph said: ${String(d.graphStatus)}${code ? ` ${code}` : ""}`;
}

/**
 * An object a sentence names, by name, with the ID the entry holds for it,
 * or its name alone where the entry holds none: an older entry's, or one
 * whose detail the reader doesn't get.
 */
function named(
  type: AuditObject["type"],
  id: string | null | undefined,
  name: string,
  teamId?: string | null,
): AuditName | string {
  if (!id || !name) return name;
  return teamId ? { type, id, name, teamId } : { type, id, name };
}

/** The app registration an entry is related to, by the name its details give it. */
function app(e: AuditEntry): AuditName | string {
  return named(
    "app_registration",
    e.appRegistrationId ?? text(e.details, "appRegistrationId"),
    text(e.details, "appRegistration"),
  );
}

/**
 * The Team an entry names, by the name its details give it: the Team it's
 * related to, or the one whose ID is id.
 */
function team(
  e: AuditEntry,
  id: string | null = e.teamId ?? text(e.details, "teamId"),
): AuditName | string {
  return named("team", id, text(e.details, "team"));
}

/**
 * A Rotation binding an entry names: its target, or the binding whose ID is
 * id. Its page is under its app registration's, so it needs that too.
 *
 * It's named vault first, "contoso-prod / test-secret", as a Key Vault
 * secret's name is unique only within its vault (#398): by the Registered
 * vault its details name, where the reader may know it, or else by the host
 * of their vaultUri, or, in an entry that has neither, by the Key Vault
 * secret's name alone. of is the part of the details that has them, the
 * entry's own by default. With alone, the sentence names its Registered
 * vault in words of its own, so it's the name alone.
 */
function binding(
  e: AuditEntry,
  {
    id,
    of = e.details,
    alone = false,
  }: { id?: string; of?: Record<string, unknown>; alone?: boolean } = {},
): AuditName | string {
  const vault = text(of, "registeredVault");
  const named: NamedBinding = {
    registeredVault: vault ? { name: vault } : null,
    vaultUri: alone ? "" : text(of, "vaultUri"),
    keyVaultSecretName: text(of, "keyVaultSecretName"),
  };
  const name = bindingLabel(alone ? { ...named, registeredVault: null } : named);
  const bindingId = id ?? (e.target.type === "rotation_binding" ? e.target.id : "");
  const appRegistrationId = e.appRegistrationId ?? text(e.details, "appRegistrationId");
  if (!bindingId || !appRegistrationId) return name;
  return {
    type: "rotation_binding",
    id: bindingId,
    name,
    appRegistrationId,
    ...(name === named.keyVaultSecretName ? {} : { binding: named }),
  };
}

/**
 * A client secret an entry names, by name, its key ID, keyId, and its app
 * registration, whose Client secrets tab shows it: the one beside the key ID
 * in its details, or else the entry's, as the server pairs them.
 */
function clientSecret(e: AuditEntry, name: string, keyId: string): AuditName | string {
  const appRegistrationId = text(e.details, "appRegistrationId") || e.appRegistrationId;
  if (!name || !keyId || !appRegistrationId) return name;
  return { type: "client_secret", id: keyId, name, appRegistrationId };
}

/** The names a sentence gives, without the empty ones, for words' about. */
function names(...parts: (AuditName | string)[]): string[] {
  return parts.map((p) => (typeof p === "string" ? p : p.name)).filter((n) => n !== "");
}

/**
 * A Team's settings an entry names, by words, words: its Defaults or its
 * Team digest and email, in their place, for the Team it's related to or
 * the one whose ID is id.
 */
function teamSettings(
  e: AuditEntry,
  words: string,
  place: "defaults" | "notifications",
  id: string | null = e.teamId ?? text(e.details, "teamId"),
): AuditName | string {
  if (!id) return words;
  return { type: "team_settings", id, name: words, words: true, about: names(team(e, id)), place };
}

/**
 * The Organization's settings, by words: its defaults and time zone, its
 * digest's extra addresses, or what its vaults may be, in their place.
 */
function organizationSettings(
  words: string,
  place: "defaults" | "extra-addresses" | "organization-admin-email" | "key-vaults",
): AuditName {
  return { type: "organization", id: "", name: words, words: true, place };
}

/**
 * The request an entry is about, its target, by words: a claim request, or
 * a Membership request, which the Requests list shows by its kind and Team.
 */
function request(
  e: AuditEntry,
  type: "claim_request" | "membership_request" | "transfer_request",
  words: string,
  about: string[],
  id: string = e.target.id,
): AuditName | string {
  if (!id) return words;
  return {
    type,
    id,
    name: words,
    words: true,
    about,
    ...(e.teamId ? { teamId: e.teamId } : {}),
  };
}

/**
 * An extra address an entry names, by its address: a Team's, on the Team's
 * Notifications tab, the Organization digest's, or Organization admin
 * email's, on its tab.
 */
function extraAddress(
  e: AuditEntry,
  of: "team" | "organization" | "organization-admins",
): AuditName | string {
  const d = e.details;
  // A Team's needs its Team, to say whose tab shows it.
  if (of === "team" && !e.teamId) return text(d, "address");
  const name = named("extra_address", text(d, "extraAddressId"), text(d, "address"), e.teamId);
  if (of !== "organization-admins" || typeof name === "string") return name;
  return { ...name, place: "organization-admin-email" };
}

/**
 * The words "Organization admin email", for its tab: a link where address,
 * the extra address the sentence names, isn't one, as once it's removed.
 */
function adminEmailWords(address: AuditName | string): AuditName {
  const words = organizationSettings("Organization admin email", "organization-admin-email");
  return typeof address === "string"
    ? words
    : { ...words, insteadOf: { type: address.type, id: address.id } };
}

/** Describes an audit entry in a sentence, from its action and details. */
export function describeAuditEntry(e: AuditEntry): string {
  return auditSentence(e)
    .map((part) => (typeof part === "string" ? part : part.name))
    .join("");
}

/**
 * An audit entry's sentence, from its action and details, with the objects
 * it names, which the audit log links to their pages where the reader may
 * open them.
 */
export function auditSentence(e: AuditEntry): AuditSentence {
  const sentence = sentenceOf(e);
  return typeof sentence === "string" ? [sentence] : sentence;
}

function sentenceOf(e: AuditEntry): string | AuditSentence {
  const d = e.details;
  switch (e.action) {
    case "organization.created":
      return `Created the Organization ${text(d, "name")} (${text(d, "slug")})`;
    case "platform_operator.granted":
      return `Granted the Platform operator role to ${text(d, "displayName")}`;
    case "platform_operator.revoked":
      return `Revoked the Platform operator role of ${text(d, "displayName")}`;
    case "platform_operator.config_revoked":
      return "Revoked a Platform operator role that deployment config no longer grants";
    case "member.role_changed":
      return s`Changed ${target(e, text(d, "displayName"))} from ${roleName(text(d, "from"))} to ${roleName(text(d, "to"))}${endedAdminEmailOptOuts(d)}`;
    case "member.removed":
      return s`Removed ${target(e, text(d, "displayName"))} from the Organization`;
    case "invitation.sent":
      return s`Invited ${target(e, text(d, "email"))}${asOrganizationAdmin(d)}`;
    case "invitation.resent":
      return s`Resent the Invitation to ${target(e, text(d, "email"))}${asOrganizationAdmin(d)}`;
    case "invitation.role_changed":
      return s`Changed the Invitation to ${target(e, text(d, "email"))} from ${roleName(text(d, "from"))} to ${roleName(text(d, "to"))}`;
    case "invitation.revoked":
      return s`Revoked the Invitation to ${target(e, text(d, "email"))}`;
    case "invitation.accepted":
      return s`Accepted the Invitation to ${target(e, text(d, "email"))}${asOrganizationAdmin(d)}`;
    case "invitation.declined":
      return s`Declined the Invitation to ${target(e, text(d, "email"))}`;
    case "mail_connection.created":
      return s`Set up the ${described(e, "Mail connection")}, sending as ${text(d, "senderMailbox")}`;
    case "mail_connection.updated":
      return d.clientSecretChanged === true
        ? s`Changed the ${described(e, "Mail connection")} and its client secret, sending as ${text(d, "senderMailbox")}`
        : s`Changed the ${described(e, "Mail connection")}, sending as ${text(d, "senderMailbox")}`;
    case "entra_tenant.registered":
      return s`Registered the Entra tenant ${target(e, text(d, "displayName"))}`;
    case "entra_tenant.updated":
      return s`Changed the Entra tenant ${target(e, text(d, "displayName"))}${describeEntraChanges(d.changes)}`;
    case "entra_tenant.removed":
      return s`Removed the Entra tenant ${target(e, text(d, "displayName"))}`;
    // These two don't name the Entra tenant: the words for it are its link.
    case "entra_tenant.switched_to_list_sync":
      return s`Switched to list sync: Microsoft Graph refused delta queries for ${described(e, "this Entra tenant")}.`;
    case "entra_tenant.switched_to_delta_sync":
      return s`Switched back to delta query: Microsoft Graph accepted delta queries for ${described(e, "this Entra tenant")}.`;
    case "key_vault.registered":
      return s`Registered the vault ${target(e, text(d, "name"))} (${text(d, "vaultUri")}), reached with ${auditedConnection(
        text(d, "connection"),
        text(d, "connectionKind"),
        // An Entra connection's is the entry's Entra tenant.
        text(d, "connectionKind") === "key_vault"
          ? text(d, "keyVaultConnectionId")
          : (e.entraTenantId ?? undefined),
      )}`;
    case "key_vault.updated": {
      // A rename links the name it gave.
      const name = changeOf(d.changes, "name");
      return s`Renamed the Registered vault ${name.from} to ${target(e, name.to)}`;
    }
    case "key_vault.connection_changed": {
      const connection = changeOf(d.changes, "connection");
      const kind = changeOf(d.changes, "connectionKind");
      // Each connection's ID by its kind. Older entries have none, but for
      // the new one's Entra tenant, which is the entry's.
      const kvIds = changeOf(d.changes, "keyVaultConnectionId");
      const tenantIds = changeOf(d.changes, "entraTenantId");
      const fromId = kind.from === "key_vault" ? kvIds.from : tenantIds.from;
      const toId = kind.to === "key_vault" ? kvIds.to : tenantIds.to || (e.entraTenantId ?? "");
      // Two Entra connections need saying so only once.
      const to =
        kind.from !== "key_vault" && kind.to !== "key_vault"
          ? s`${named("entra_tenant", toId, connection.to)}’s`
          : auditedConnection(connection.to, kind.to, toId);
      return s`Changed how Lookout reaches the Registered vault ${target(e, text(d, "name"))}, from ${auditedConnection(connection.from, kind.from, fromId)} to ${to}`;
    }
    case "key_vault_connection.created":
      return s`Added the Key Vault connection ${target(e, text(d, "displayName"))} (client ID ${text(d, "clientId")})`;
    case "key_vault_connection.updated": {
      const name = changeOf(d.changes, "displayName");
      return s`Renamed the Key Vault connection ${name.from} to ${target(e, name.to)}`;
    }
    case "key_vault_connection.client_secret_replaced":
      return s`Replaced the client secret of the Key Vault connection ${target(e, text(d, "displayName"))}`;
    case "key_vault_connection.removed":
      return s`Removed the Key Vault connection ${target(e, text(d, "displayName"))}`;
    case "key_vault.shared":
      return s`Shared the Registered vault ${target(e, text(d, "name"))} with ${sharedWith(e)}`;
    case "key_vault.unshared":
      return s`Stopped sharing the Registered vault ${target(e, text(d, "name"))} with ${sharedWith(e)}`;
    case "key_vault.removed":
      return s`Removed the Registered vault ${target(e, text(d, "name"))} (${text(d, "vaultUri")})`;
    case "key_vault_settings.updated":
      return s`Changed ${organizationSettings("what new Rotation bindings may use", "key-vaults")} from ${unregisteredVaults(d.from)} to ${unregisteredVaults(d.to)}`;
    case "team.created":
      return s`Created the Team ${target(e, text(d, "team"))}`;
    case "team.deleted":
      return s`Deleted the Team ${target(e, text(d, "team"))}`;
    case "team.member_added":
      return text(d, "via") === "membership_request"
        ? s`Added ${member(d)} to ${team(e)} as ${teamRoleName(text(d, "role"))}, by approving their ${request(e, "membership_request", "Membership request", names(member(d), team(e)), text(d, "membershipRequestId"))}`
        : s`Added ${member(d)} to ${team(e)} as ${teamRoleName(text(d, "role"))}${replacing(d)}`;
    case "membership_request.submitted":
      return s`Asked to join ${team(e)}`;
    case "membership_request.approved":
      return d.automatic === true
        ? s`Approved ${member(d)}’s ${joinRequest(e)} to join ${team(e)} automatically: they were added to it`
        : s`Approved ${member(d)}’s ${joinRequest(e)} to join ${team(e)}`;
    case "membership_request.denied":
      return s`Denied ${member(d)}’s ${joinRequest(e)} to join ${team(e)}`;
    case "membership_request.cancelled":
      return d.automatic === true
        ? s`Cancelled ${member(d)}’s ${joinRequest(e)} to join ${team(e)} automatically`
        : s`Cancelled their ${joinRequest(e)} to join ${team(e)}`;
    case "team.member_role_changed":
      return s`Changed ${member(d)} in ${team(e)} from ${teamRoleName(text(d, "from"))} to ${teamRoleName(text(d, "to"))}${replacing(d)}`;
    case "team.member_removed":
      if (d.left === true) return s`Left the Team ${team(e)}`;
      return d.removedFromOrganization === true
        ? s`Removed ${member(d)} from ${team(e)}, with the Organization`
        : s`Removed ${member(d)} from ${team(e)}`;
    case "team.ownership_transferred":
      return s`Transferred Team ownership of ${team(e)} from ${member(record(d.from))} to ${member(record(d.to))}`;
    case "organization_defaults.changed":
      return describeDefaultsChange(d);
    case "organization_defaults.app_registration_defaults_removed": {
      const n = Array.isArray(d.removedAppRegistrationDefaults)
        ? d.removedAppRegistrationDefaults.length
        : 0;
      return `Removed ${plural(n, "app registration default")} on upgrade: new Rotation bindings start from their Team’s defaults`;
    }
    case "organization_defaults.overrides_cleared":
      return s`Cleared overrides of Locked ${organizationSettings("Organization defaults", "defaults")}, kept from before a Lock cleared them: ${describeClearedOverrides(d.clearedOverrides)}`;
    case "organization.time_zone_changed":
      return s`Changed the Organization’s ${organizationSettings("time zone", "defaults")} from ${text(d, "from")} to ${text(d, "to")}`;
    case "team.digest_changed":
      return s`Set the ${teamSettings(e, "Team digest", "notifications")} of ${team(e)} to ${describeDigest(d.to)}`;
    case "organization_digest.changed":
      return `Set their Organization digest to ${describeDigest(d.to)}`;
    case "team.digest_sent":
      return s`Sent the ${teamSettings(e, "Team digest", "notifications")} of ${team(e)} now, ${describeDigestAudience(d)}`;
    case "organization_digest.sent":
      return `Sent the Organization digest now, ${describeDigestAudience(d)}`;
    case "team.email_opt_out_changed":
      return s`Turned ${d.receiving === true ? "on" : "off"} ${teamEmailGroup(e)} from ${team(e)}`;
    case "team.extra_address_added":
      return s`Added ${extraAddress(e, "team")} to the email of ${team(e)} (${describeReceives(d.receives)})`;
    case "team.extra_address_changed":
      return s`Changed what ${extraAddress(e, "team")} gets of the email of ${team(e)}: ${describeReceives(d.to)}`;
    case "team.extra_address_removed":
      return s`Removed ${text(d, "address")} from the email of ${team(e)}`;
    case "organization.digest_extra_address_added":
      return s`Added ${extraAddress(e, "organization")} to the Organization digest (${digestVersionLabel(d.version)})`;
    case "organization.digest_extra_address_changed":
      return s`Changed ${extraAddress(e, "organization")} to the ${digestVersionLabel(d.to)} of the Organization digest`;
    case "organization.digest_extra_address_removed":
      return `Removed ${text(d, "address")} from the Organization digest`;
    case "organization.digest_extra_schedule_changed":
      return s`Set the ${organizationSettings("Organization digest to extra addresses", "extra-addresses")} to ${describeDigest(d.to)}`;
    case "organization.extra_address_settings_changed":
      return describeExtraAddressSettingsChange(d);
    // Organization admin email's extra addresses, on the Email page's
    // Organization admin email tab, which the address links to while it's
    // there. Once it's removed, the words "Organization admin email" link
    // the tab instead.
    case "organization.admin_extra_address_added": {
      const address = extraAddress(e, "organization-admins");
      return s`Added ${address} to ${adminEmailWords(address)} (${describeAdminReceives(d.receives)})`;
    }
    case "organization.admin_extra_address_changed": {
      const address = extraAddress(e, "organization-admins");
      return s`Changed what ${address} gets of ${adminEmailWords(address)}: ${describeAdminReceives(d.to)}`;
    }
    case "organization.admin_extra_address_removed":
      return s`Removed ${text(d, "address")} from ${adminEmailWords(text(d, "address"))}`;
    case "organization.admin_email_opt_out_changed": {
      const group = text(d, "group");
      const known = Object.hasOwn(adminEmailGroupByStoredName, group)
        ? adminEmailGroupByStoredName[group]
        : undefined;
      const words = known ? adminEmailGroupInSentence[known] : group;
      return `Turned ${d.receiving === true ? "on" : "off"} ${words} as an Organization admin`;
    }
    case "note.edited":
      if (text(d, "bindingId")) {
        return s`Edited the Note on the Rotation binding ${binding(e, { id: text(d, "bindingId") })} of ${app(e)}`;
      }
      return text(d, "clientSecret") || text(d, "clientSecretId")
        ? s`Edited the Note on the client secret ${clientSecret(e, text(d, "clientSecret") || text(d, "clientSecretKeyId"), text(d, "clientSecretKeyId"))} of ${app(e)}`
        : s`Edited the ${appNote(e)} on ${app(e)}`;
    case "app_registration.claimed":
      return s`Claimed ${app(e)} for ${team(e)}${claimMethod(text(d, "method"))}`;
    case "app_registration.released":
      return d.reason
        ? s`Released ${app(e)} from ${team(e)}${endedExemptions(d)}: ${text(d, "reason")}`
        : s`Released ${app(e)} from ${team(e)}${endedExemptions(d)}`;
    case "app_registration.transferred": {
      const ids = record(d.teamId);
      const names = record(d.team);
      const from = named("team", text(ids, "from"), text(names, "from"));
      const to = named("team", text(ids, "to"), text(names, "to"));
      return d.method === "transfer_request"
        ? s`Transferred ${app(e)} from ${from} to ${to}, ${transferredWith(d, ", by an accepted transfer request")}`
        : s`Transferred ${app(e)} from ${from} to ${to}, ${transferredWith(d)}`;
    }
    case "transfer_request.submitted": {
      const { from, to } = transferTeams(e);
      return s`Asked ${to} to take ${app(e)} from ${from}`;
    }
    case "transfer_request.accepted": {
      const { from, to } = transferTeams(e);
      return s`Accepted the ${transferRequest(e)} for ${app(e)}, from ${from} to ${to}`;
    }
    case "transfer_request.declined": {
      const { from, to } = transferTeams(e);
      return d.reason
        ? s`Declined the ${transferRequest(e)} for ${app(e)}, from ${from} to ${to}: “${text(d, "reason")}”`
        : s`Declined the ${transferRequest(e)} for ${app(e)}, from ${from} to ${to}`;
    }
    case "transfer_request.cancelled": {
      const { from, to } = transferTeams(e);
      return d.automatic === true
        ? s`Cancelled the ${transferRequest(e)} for ${app(e)}, from ${from} to ${to}, automatically: ${text(d, "reason")}`
        : s`Cancelled the ${transferRequest(e)} for ${app(e)}, from ${from} to ${to}`;
    }
    case "claim_request.submitted":
      return s`Requested ${app(e)} for ${team(e)}`;
    case "claim_request.approved":
      return s`Approved ${team(e)}’s ${claimRequest(e)} for ${app(e)}`;
    case "claim_request.denied":
      return d.automatic === true
        ? s`Denied ${team(e)}’s ${claimRequest(e)} for ${app(e)} automatically`
        : s`Denied ${team(e)}’s ${claimRequest(e)} for ${app(e)}`;
    case "claim_request.cancelled":
      return d.automatic === true
        ? s`Cancelled ${team(e)}’s ${claimRequest(e)} for ${app(e)} automatically`
        : s`Cancelled ${team(e)}’s ${claimRequest(e)} for ${app(e)}`;
    case "exemption.set":
      return s`Exempted ${exemptionSubject(e)} from management${d.expiryWarnings === false ? ", with expiry warnings off" : ""}: “${text(d, "reason")}”`;
    case "exemption.changed":
      return describeExemptionChange(e);
    case "exemption.removed":
      return s`Removed the exemption of ${exemptionSubject(e)}`;
    case "app_registration.dropped":
      return s`Dropped ${target(e, text(d, "displayName"))}, 30 days after it was deleted in Entra`;
    case "rotation_binding.created": {
      // " in Payments production" names its Registered vault, where it
      // does: otherwise the binding's name says its vault first.
      const created = binding(e, { alone: text(d, "registeredVault") !== "" });
      if (d.startedFrom === "new") {
        return s`Bound ${app(e)} to the Key Vault secret ${created}${inVault(d)}, starting with a new client secret`;
      }
      return d.adopted === true
        ? s`Bound ${app(e)} to the Key Vault secret ${created}${inVault(d)}, adopting its current client secret${endedExemption(d)}`
        : s`Bound ${app(e)} to the Key Vault secret ${created}${inVault(d)}${endedExemption(d)}`;
    }
    case "rotation_binding.updated": {
      // As it was, if it moved, as the move says where to; else as it is.
      const moved = movedTo(d);
      const was = { ...d, ...record(moved.length > 0 ? d.from : d.to) };
      return s`Changed the Rotation binding ${binding(e, { of: was })} of ${app(e)}${moved}`;
    }
    case "rotation_binding.deleted": {
      // It's gone, so its name is plain text (#377). Only what was still
      // in Entra stays there: a Broken binding's current client secret isn't.
      // Those it left link to their app registration's Client secrets tab.
      const kept = record(d.kept);
      const tracked = ["current", "superseded", "pending"]
        .flatMap((role) => (Array.isArray(kept[role]) ? (kept[role] as unknown[]) : []))
        .map(record);
      const left = tracked.filter((cs) => cs.inEntra !== false);
      // Its Registered vault, if it was on one and the reader may know it.
      // That Lookout wrote to it is said only where a recorded rotation
      // shows it; otherwise the vault is only named, as an interrupted one
      // may have written there, or, before a move, to another.
      const vault = text(d, "registeredVault");
      const where =
        vault && d.keyVaultSecretWritten === true
          ? s`, which wrote to ${named("key_vault", text(d, "registeredVaultId"), vault)}`
          : inVault(d);
      // Where that names its Registered vault, its name is alone; else it
      // says its vault first. It's gone, so it's plain text either way.
      const gone = bindingLabel({
        registeredVault: null,
        vaultUri: vault ? "" : text(d, "vaultUri"),
        keyVaultSecretName: text(d, "keyVaultSecretName"),
      });
      if (tracked.length === 0) {
        return s`Deleted the Rotation binding ${gone} of ${app(e)}${where}: the binding had no client secret yet`;
      }
      // It had some, all gone from Entra already, such as a Broken one's.
      if (left.length === 0) {
        return s`Deleted the Rotation binding ${gone} of ${app(e)}${where}, leaving nothing in Entra`;
      }
      const keyIds = left.map((cs) => text(cs, "keyId")).filter((k) => k !== "");
      const secret = clientSecret(e, plural(left.length, "client secret"), keyIds[0] ?? "");
      // Words for them, not a name, heard with the app registration's.
      const secrets =
        typeof secret === "string"
          ? secret
          : {
              ...secret,
              words: true as const,
              about: names(app(e)),
              ...(keyIds.length < 2 ? {} : { anyOf: keyIds }),
            };
      return s`Deleted the Rotation binding ${gone} of ${app(e)}${where}, leaving ${secrets} in Entra`;
    }
    case "rotation_binding.extra_address_added":
      return s`Added ${text(d, "address")} to the Rotation binding ${binding(e)} of ${app(e)}`;
    case "rotation_binding.rotation_forced":
      return s`Forced a rotation of ${app(e)} into ${binding(e)}`;
    case "rotation_binding.write_now_requested":
      return s`Asked Lookout to write ${binding(e)} to Key Vault without waiting`;
    case "rotation_binding.rotated":
      if (d.first === true) {
        return s`Created ${app(e)}’s first client secret for ${binding(e)} and wrote it to Key Vault`;
      }
      return d.repaired === true
        ? s`Rotated ${app(e)}’s client secret into ${binding(e)}, repairing the Broken binding`
        : s`Rotated ${app(e)}’s client secret into ${binding(e)}`;
    case "rotation_binding.cleanup_forced":
      return s`Forced the cleanup of ${clientSecretName(e)} of ${app(e)}`;
    case "rotation_binding.cleaned_up":
      return d.alreadyGone === true
        ? s`Stopped tracking ${clientSecretName(e)} of ${app(e)}, already gone from Entra`
        : s`Deleted ${clientSecretName(e)} of ${app(e)} from Entra${d.forced === true ? ", as forced" : ""}`;
    case "rotation_binding.cleanup_failed":
      return s`Couldn’t delete ${clientSecretName(e)} of ${app(e)} from Entra`;
    case "client_secret.orphan_deleted":
      return s`Deleted the orphaned client secret ${clientSecret(e, text(d, "clientSecret") || text(d, "keyId"), text(d, "keyId"))} of ${app(e)} from Entra`;
    case "client_secret.cleanup_unconfirmed":
      return s`Tried to clean up the expired client secret ${clientSecret(e, text(d, "clientSecret") || text(d, "keyId"), text(d, "keyId"))} of ${app(e)}: it may have been deleted from Entra, but Lookout couldn’t confirm it`;
    case "client_secret.cleaned_up": {
      const secret = clientSecret(e, text(d, "clientSecret") || text(d, "keyId"), text(d, "keyId"));
      return d.alreadyGone === true
        ? s`Cleaned up the expired client secret ${secret} of ${app(e)}, already gone from Entra`
        : s`Cleaned up the expired client secret ${secret} of ${app(e)}, deleting it from Entra`;
    }
    case "client_secret.orphan_reported":
      return s`Found the orphaned client secret ${clientSecret(e, text(d, "clientSecret") || text(d, "keyId"), text(d, "keyId"))} on ${app(e)}, and left it in Entra`;
    case "client_secret.orphan_ambiguous":
      return s`Found several client secrets named ${clientSecretsNamed(e)} on ${app(e)}, so couldn’t tell which Lookout created, and left them all`;
    case "organization.orphan_handling_changed":
      return s`Changed the ${organizationSettings("Orphan handling", "defaults")} from ${orphanHandlingName(text(d, "from"))} to ${orphanHandlingName(text(d, "to"))}`;
    case "rotation_binding.recovered":
      return s`The Rotation binding ${binding(e)} of ${app(e)} is no longer broken: its current client secret is in Entra`;
    case "rotation_binding.broken":
      return s`The Rotation binding ${binding(e)} of ${app(e)} is broken: its current client secret is gone from Entra`;
    case "rotation_binding.repaired":
      return s`Repaired the Rotation binding ${binding(e)} of ${app(e)}, adopting ${clientSecret(e, text(d, "clientSecret") || text(d, "clientSecretKeyId"), text(d, "clientSecretKeyId"))} as current${endedExemption(d)}`;
    case "rotation_binding.paused":
      return s`Paused the Rotation binding ${binding(e)}: ${app(e)} was deleted in Entra`;
    case "rotation_binding.resumed":
      return s`Resumed the Rotation binding ${binding(e)}: ${app(e)} was restored in Entra`;
    case "rotation_binding.rotation_failed":
      return d.failing === true
        ? s`Rotation of ${app(e)} into ${binding(e)} failed; the binding is failing${graphSaid(d)}`
        : s`Rotation of ${app(e)} into ${binding(e)} failed${graphSaid(d)}`;
    case "rotation_binding.rotation_refused":
      if (d.untagged === true) {
        return s`Refused to rotate ${app(e)} into ${binding(e)}: something other than Lookout wrote its latest version; the binding is failing`;
      }
      if (!text(d, "keyVaultSecretAppId")) {
        return s`Refused to rotate ${app(e)} into ${binding(e)}: its latest version’s lookout-app-id tag isn’t an application ID; the binding is failing`;
      }
      return s`Refused to rotate ${app(e)} into ${binding(e)}: its latest version is app ${text(d, "keyVaultSecretAppId")}’s client secret; the binding is failing`;
    case "connection.self_rotation_changed":
      return s`Turned self-rotation ${d.enabled === true ? "on" : "off"} for ${connectionName(e)}`;
    case "connection.rotated":
      return s`Rotated the client secret of ${connectionName(e)}`;
    case "connection.rotation_failed":
      return d.failing === true
        ? s`Self-rotation of ${connectionName(e)} failed again; it keeps failing${graphSaid(d)}`
        : s`Self-rotation of ${connectionName(e)} failed${graphSaid(d)}`;
    case "connection.cleaned_up":
      return s`Removed a superseded client secret of ${connectionName(e)}`;
    case "subscription.created":
      return s`Created a ${subscription(e)}${subscriber(d)}`;
    case "subscription.updated":
      return s`Changed a ${subscription(e)}${subscriber(d)}`;
    case "subscription.deleted":
      return `Deleted a Subscription${subscriber(d)}`;
    case "app_registration.overrides_cleared":
      return d.lockedBy === "team"
        ? s`Locking the ${team(e, text(d, "teamId"))} Team’s ${teamSettings(e, "defaults", "defaults", text(d, "teamId"))} cleared overrides on ${app(e)}: ${describeClearedOverrides(d.cleared)}`
        : s`Cleared overrides of Locked ${organizationSettings("Organization defaults", "defaults")} on ${app(e)}: ${describeClearedOverrides(d.cleared)}`;
    case "team.rotation_defaults_changed":
      return describeTeamDefaultsChange(e);
    case "team.rotation_defaults_cleared":
      return describeTeamDefaultsCleared(e);
    case "app_registration.rotation_default_removed":
      return describeAppDefaultRemoved(e);
    case "app_registration.rotation_default_changed":
      return d.cleared === true
        ? s`Cleared the app registration default of ${app(e)}`
        : s`Changed the app registration default of ${app(e)}`;
    case "audit_log.exported":
      return describeExport(d);
    case "bulk_action.started":
    case "bulk_action.stopped":
    case "bulk_action.finished":
      return describeBulkAction(e);
    default:
      return e.action;
  }
}

/**
 * Whose Subscription an audit entry is about: the actor's own, or, in an entry
 * from when Teams had Subscriptions, a Team's.
 */
function subscriber(d: Record<string, unknown>): string {
  return text(d, "subscriber") === "team" ? ` for the Team ${text(d, "team")}` : "";
}

/**
 * The Subscription an entry is about, its target, by words: one is only
 * ever offered to the member whose it is, so it's theirs.
 */
function subscription(e: AuditEntry): AuditName {
  return {
    type: "subscription",
    id: e.target.id,
    name: "Subscription",
    words: true,
    about: ["yours"],
  };
}

/** The claim request an entry is about, by words, and the names that say which. */
function claimRequest(e: AuditEntry): AuditName | string {
  return request(e, "claim_request", "claim request", names(team(e), app(e)));
}

/** A transfer's or Transfer request's two Teams, each linked while it's there. */
function transferTeams(e: AuditEntry): { from: AuditName | string; to: AuditName | string } {
  const ids = record(e.details.teamId);
  const names = record(e.details.team);
  return {
    from: named("team", text(ids, "from"), text(names, "from")),
    to: named("team", text(ids, "to"), text(names, "to")),
  };
}

/**
 * The Transfer request an entry is about, by its words "transfer request",
 * which the Requests list shows by its kind and receiving Team.
 */
function transferRequest(e: AuditEntry): AuditName | string {
  const { from, to } = transferTeams(e);
  return request(e, "transfer_request", "transfer request", names(app(e), from, to));
}

/**
 * The Membership request an entry is about, by its word "request", and the
 * names that say which: its requester, or the actor, who cancelled their
 * own, and its Team.
 */
function joinRequest(e: AuditEntry): AuditName | string {
  const requester = text(e.details, "displayName") || (e.actor.account?.displayName ?? "");
  return request(e, "membership_request", "request", names(requester, team(e)));
}

/** An app registration's own Note, on its Details tab. */
function appNote(e: AuditEntry): AuditName | string {
  const a = app(e);
  if (typeof a === "string") return "Note";
  return { ...a, name: "Note", words: true, about: names(a), place: "details" };
}

/**
 * A group of a Team's email, as its Team member turned it on or off, by its
 * name: "the Team digest", "Routine updates", "Needs attention emails". The
 * group's name is a link to the Team's Notifications tab.
 */
function teamEmailGroup(e: AuditEntry): AuditSentence {
  const group = text(e.details, "group");
  switch (group) {
    case "digest":
      return s`the ${teamSettings(e, "Team digest", "notifications")}`;
    case "routine":
      return s`${teamSettings(e, "Routine updates", "notifications")}`;
    case "attention":
      return s`${teamSettings(e, "Needs attention", "notifications")} emails`;
    default:
      return [teamEmailGroupInSentence[group] ?? group];
  }
}

/** How an Orphan handling reads in a sentence. */
function orphanHandlingName(h: string): string {
  switch (h) {
    case "delete":
      return "Delete";
    case "report_only":
      return "Report only";
    default:
      return h;
  }
}

/**
 * What an exemption's audit entry is about: "the client secret ci of
 * Payroll API", or "Payroll API".
 */
function exemptionSubject(e: AuditEntry): AuditSentence {
  const d = e.details;
  if (text(d, "scope") !== "client_secret") return s`${app(e)}`;
  return s`the client secret ${clientSecret(e, text(d, "clientSecret") || text(d, "clientSecretKeyId"), text(d, "clientSecretKeyId"))} of ${app(e)}`;
}

/**
 * An exemption's change: its reason, its expiry warnings, or both.
 */
function describeExemptionChange(e: AuditEntry): AuditSentence {
  const d = e.details;
  const from = record(d.from);
  const to = record(d.to);
  const parts: AuditSentence[] = [];
  if (text(from, "reason") !== text(to, "reason")) {
    parts.push(s`changed the reason ${exemptionSubject(e)} is exempt to “${text(to, "reason")}”`);
  }
  if (from.expiryWarnings !== to.expiryWarnings) {
    const turned = `turned ${to.expiryWarnings === false ? "off" : "on"} expiry warnings`;
    parts.push(parts.length > 0 ? [turned] : s`${turned} for ${exemptionSubject(e)}`);
  }
  if (parts.length === 0) return s`Changed the exemption of ${exemptionSubject(e)}`;
  return capitalized(parts.reduce((all, part) => s`${all}, and ${part}`));
}

/** A sentence that starts with a capital letter. */
function capitalized(sentence: AuditSentence): AuditSentence {
  const [first, ...rest] = sentence;
  if (typeof first !== "string") return sentence;
  return [first.charAt(0).toUpperCase() + first.slice(1), ...rest];
}

/**
 * The Opt-outs of Organization admin email a role change ended, as the
 * admin was made a member: ", ending their Opt-outs of Organization admin
 * email (Needs attention, Claim requests)", or nothing.
 */
function endedAdminEmailOptOuts(d: Record<string, unknown>): string {
  const groups = Array.isArray(d.adminEmailOptOutsEnded) ? d.adminEmailOptOutsEnded : [];
  if (groups.length === 0) return "";
  const names = groups.map((g) => adminEmailGroupName[String(g)] ?? String(g));
  return `, ending their Opt-outs of Organization admin email (${names.join(", ")})`;
}

/** A release's exemptions it ended: ", ending 2 exemptions", or nothing. */
function endedExemptions(d: Record<string, unknown>): string {
  const n = Array.isArray(d.exemptionsEnded) ? d.exemptionsEnded.length : 0;
  return n === 0 ? "" : `, ending ${plural(n, "exemption")}`;
}

/**
 * What a transfer's entry says moved with the app registration, and, in
 * older entries, what changed of it: "with 3 Rotation bindings and 1 exemption: 2 with setting
 * changes, 1 own value cleared, 1 on a vault not shared with Payments".
 */
function transferredWith(d: Record<string, unknown>, how = ""): string {
  const bindings = Array.isArray(d.bindings) ? d.bindings.map(record) : [];
  const exemptions = typeof d.exemptions === "number" ? d.exemptions : 0;
  const cleared = typeof d.ownValuesCleared === "number" ? d.ownValuesCleared : 0;
  const what =
    bindings.length === 0 ? "no Rotation bindings" : plural(bindings.length, "Rotation binding");
  const out =
    (exemptions > 0 ? `with ${what} and ${plural(exemptions, "exemption")}` : `with ${what}`) + how;
  const changed = bindings.filter((b) => Array.isArray(b.changes) && b.changes.length > 0).length;
  const unshared = bindings.filter((b) => b.vaultShared === false).length;
  const parts = [
    changed > 0 ? `${String(changed)} with setting changes` : "",
    cleared > 0 ? `${plural(cleared, "own value")} cleared` : "",
    unshared > 0
      ? `${String(unshared)} on a vault not shared with ${text(record(d.team), "to")}`
      : "",
  ].filter(Boolean);
  return parts.length > 0 ? `${out}: ${parts.join(", ")}` : out;
}

/**
 * The Registered vault a new Rotation binding is on, if it's on one and
 * the reader may know it (#294, D3): " in Payments production".
 */
function inVault(d: Record<string, unknown>): AuditSentence {
  const name = text(d, "registeredVault");
  return name ? s` in ${named("key_vault", text(d, "registeredVaultId"), name)}` : [];
}

/**
 * The Registered vault a change moved a Rotation binding to, if it moved
 * it to one and the reader may know it (#294, D3): ", moving it to
 * Payments production".
 */
function movedTo(d: Record<string, unknown>): AuditSentence {
  const from = record(d.from);
  const to = record(d.to);
  const moved =
    text(from, "vaultUri") !== text(to, "vaultUri") ||
    text(from, "registeredVaultId") !== text(to, "registeredVaultId");
  const name = text(to, "registeredVault");
  if (!moved || !name) return [];
  return s`, moving it to ${named("key_vault", text(to, "registeredVaultId"), name)}`;
}

/** A binding's audit entry for the exemption it ended, if it ended one. */
function endedExemption(d: Record<string, unknown>): string {
  return d.exemptionEnded ? ", ending its client secret’s exemption" : "";
}

/** A details value that's an object, or an empty one. */
function record(v: unknown): Record<string, unknown> {
  return typeof v === "object" && v !== null && !Array.isArray(v)
    ? (v as Record<string, unknown>)
    : {};
}

/**
 * A superseded client secret in a cleanup's audit entry: by its display
 * name, or its key ID.
 */
function clientSecretName(e: AuditEntry): AuditSentence {
  const keyId = text(e.details, "keyId");
  return s`the superseded client secret ${clientSecret(e, text(e.details, "clientSecret") || keyId, keyId)}`;
}

/**
 * Several client secrets an entry names by their one name, linked to
 * their app registration's Client secrets tab, unmarked, if any of them
 * may be opened.
 */
function clientSecretsNamed(e: AuditEntry): AuditName | string {
  const d = e.details;
  const keyIds = Array.isArray(d.keyIds)
    ? d.keyIds.filter((k): k is string => typeof k === "string")
    : [];
  const secret = clientSecret(e, text(d, "clientSecret"), keyIds[0] ?? "");
  return typeof secret === "string" ? secret : { ...secret, anyOf: keyIds };
}

/**
 * Names the connection a self-rotation audit entry is about, its target:
 * "the Key Vault connection Vault writer".
 */
function connectionName(e: AuditEntry): AuditSentence {
  const d = e.details;
  if (text(d, "connection") === "mail") return s`the ${described(e, "Mail connection")}`;
  const name = text(d, "displayName");
  if (text(d, "connection") === "key_vault") return s`the Key Vault connection ${target(e, name)}`;
  return name ? s`the Entra connection of ${target(e, name)}` : ["an Entra connection"];
}

/** How an app_registration.claimed entry's method reads. */

function claimMethod(method: string): string {
  switch (method) {
    case "entra_owner":
      return ", as one of its Entra owners";
    case "organization_admin":
      return ", as Organization admin";
    case "claim_request":
      return ", by an approved claim request";
    default:
      return "";
  }
}

/** How the UI names each claim request status. */
export const claimRequestStatusLabel: Record<ClaimRequest["status"], string> = {
  pending: "Pending",
  approved: "Approved",
  denied: "Denied",
  cancelled: "Cancelled",
};

/** Every request's status: a Transfer request is accepted or declined (#408). */
export const requestStatusLabel: Record<
  ClaimRequest["status"] | TransferRequest["status"],
  string
> = {
  ...claimRequestStatusLabel,
  accepted: "Accepted",
  declined: "Declined",
};

const entraChangeNames: Record<string, string> = {
  displayName: "display name",
  usersMaySignIn: "sign-in setting",
  clientId: "client ID",
  clientSecret: "client secret",
};

/** Lists what an entra_tenant.updated entry changed, such as ": client secret". */
function describeEntraChanges(changes: unknown): string {
  if (typeof changes !== "object" || changes === null) return "";
  const names = Object.keys(changes).map((k) => entraChangeNames[k] ?? k);
  return names.length > 0 ? `: ${names.join(", ")}` : "";
}

/** How the UI names each write mode, in the spec's words. */
export const writeModeLabel: Record<WriteMode, string> = {
  tenant_wide: "Tenant-wide",
  owned_only: "Owned-only",
  read_only: "Read-only",
  insufficient: "Insufficient",
};

/** How each write mode's pill is toned: what Lookout can do with it. */
export const writeModeTone: Record<WriteMode, "success" | "info" | "warning" | "danger"> = {
  tenant_wide: "success",
  owned_only: "info",
  read_only: "warning",
  insufficient: "danger",
};

/** What each write mode lets Lookout do. */
export const writeModeHelp: Record<WriteMode, string> = {
  tenant_wide:
    "Application.ReadWrite.All: Lookout can rotate client secrets on every app registration.",
  owned_only:
    "Application.Read.All and Application.ReadWrite.OwnedBy: Lookout can rotate client secrets only on app registrations it’s an Entra owner of.",
  read_only:
    "Application.Read.All only: Lookout shows the app registrations but can’t rotate client secrets.",
  insufficient:
    "The connection has neither Application.Read.All nor Application.ReadWrite.All, so Lookout can’t sync the tenant. Grant it Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy.",
};

const HOUR_MS = 60 * 60 * 1000;
const DAY_MS = 24 * HOUR_MS;

/**
 * A span of time, rounded for reading: hours under two days, so "1 day"
 * never stands for 47 hours, and otherwise the nearest day, so a client
 * secret created a moment ago for 180 days reads "180 days", not 179.
 */
function describeSpan(ms: number): string {
  return ms < 2 * DAY_MS
    ? plural(Math.max(1, Math.round(ms / HOUR_MS)), "hour")
    : plural(Math.round(ms / DAY_MS), "day");
}

/**
 * When a client secret or certificate expires, from now: "Expired 3 days
 * ago", "Expires in 5 hours", "Expires in 20 days", or "No expiry".
 */
export function describeExpiry(endAt: string | null | undefined, now = Date.now()): string {
  if (!endAt) return "No expiry";
  const ms = new Date(endAt).getTime() - now;
  const amount = describeSpan(Math.abs(ms));
  return ms <= 0 ? `Expired ${amount} ago` : `Expires in ${amount}`;
}

/**
 * When a superseded client secret is cleaned up, once it has expired and its
 * grace period has passed: "Cleanup in 12 days", or "Cleanup due" from then.
 * It's expected, so it isn't a warning.
 */
export function describeCleanup(cleanupAt: string | null | undefined, now = Date.now()): string {
  if (!cleanupAt) return "No expiry, so no cleanup";
  const ms = new Date(cleanupAt).getTime() - now;
  return ms <= 0 ? "Cleanup due" : `Cleanup in ${describeSpan(ms)}`;
}

/** Whether a superseded client secret has expired and has a grace period, so it's still in Entra. */
export function inGracePeriod(
  s: { endAt: string | null; cleanupAt: string | null },
  now = Date.now(),
): boolean {
  if (!s.endAt || !s.cleanupAt) return false;
  const endAt = new Date(s.endAt).getTime();
  return endAt <= now && new Date(s.cleanupAt).getTime() > endAt;
}

/**
 * When a Rotation binding next rotates on schedule, or, with no time, that
 * it's queued or due, or why it doesn't.
 */
export function nextRotation(
  b: Pick<
    RotationBinding,
    "state" | "rotation" | "rotationQueued" | "schedule" | "invalidReason" | "currentClientSecret"
  >,
  now = Date.now(),
): { at: string; label?: undefined } | { at?: undefined; label: string } {
  if (b.state === "paused") return { label: "Not scheduled while paused" };
  if (b.rotation) return { label: "Next —" };
  if (b.state === "broken") return { label: "Not scheduled while Broken" };
  // Asked for, so it doesn't wait for its threshold.
  if (b.rotationQueued) return { label: "Queued" };
  if (b.invalidReason !== null) return { label: "Can’t rotate until its values are fixed" };
  if (!b.currentClientSecret) return { label: "Not scheduled: no current client secret" };
  const { endAt } = b.currentClientSecret;
  if (!endAt) return { label: "Not scheduled: its current client secret never expires" };
  const at = new Date(endAt).getTime() - b.schedule.rotationThresholdDays * DAY_MS;
  if (at <= now) return { label: "Due now" };
  return { at: new Date(at).toISOString() };
}

/** Whether the app registration is one of Lookout's own connections. */
export function isConnection(app: AppRegistration): boolean {
  return app.isEntraConnection || app.isMailConnection || app.isKeyVaultConnection;
}

/** Whether a Team may claim, or request, the app registration now. */
export function canBeClaimed(app: AppRegistration): boolean {
  return !app.teamId && !isConnection(app) && !app.deletedInEntraAt;
}

/**
 * An app registration's management status, as its Pill and the Management
 * filter name it, in the filter's order (GLOSSARY).
 */
export const managementLabel: Record<Management, string> = {
  managed: "Managed",
  partially_managed: "Partially managed",
  exempt: "Exempt",
  unmanaged: "Unmanaged",
};

/** The statuses, in the Management filter's order. */
export const managements = Object.keys(managementLabel) as Management[];

/**
 * An app registration's status in full: "Partially managed: 2 unmanaged
 * client secrets", or just "Managed".
 */
export function describeManagement(
  app: Pick<AppRegistration, "management" | "unmanagedClientSecrets">,
): string {
  const label = managementLabel[app.management];
  if (app.management !== "partially_managed") return label;
  return `${label}: ${plural(app.unmanagedClientSecrets, "unmanaged client secret")}`;
}

/** Which kind of Lookout's connections the app registration is. */
export function connectionKind(app: AppRegistration): string {
  if (app.isKeyVaultConnection) return "Key Vault connection";
  return app.isMailConnection ? "Mail connection" : "Entra connection";
}

/**
 * A client secret's badge: superseded; exempt, by its own exemption or its
 * app registration's; the one a connection's Self-rotation
 * keeps, which no Rotation binding manages but Lookout rotates all the same;
 * otherwise managed or unmanaged. Until Self-rotation has matched the
 * connection's client secret, a connection's are all Lookout's, as a Key Vault
 * connection's are to those who don't see its Self-rotation.
 */
export function clientSecretBadge(secret: ClientSecret, app: AppRegistration): string {
  if (secret.superseded) return "Superseded";
  if (secret.exemption) return "Exempt";
  if (app.selfRotation) {
    if (app.selfRotation.clientSecretKeyId === secret.keyId) return "Self-rotated";
    if (app.selfRotation.clientSecretKeyId === null) return "Lookout connection";
  } else if (app.isKeyVaultConnection) {
    return "Lookout connection";
  }
  return secret.managed ? "Managed" : "Unmanaged";
}

/** Whether something expiring at endAt has expired, or will within days. */
export function expiresWithin(endAt: string | null | undefined, days: number, now = Date.now()) {
  return !!endAt && new Date(endAt).getTime() - now <= days * DAY_MS;
}

/**
 * The tone of an expiry's pill: danger under 7 days, or once expired;
 * warning under 30; neutral after that. It goes by the days describeExpiry
 * shows, rounded the same way, so "Expires in 7 days" is never danger. No
 * expiry isn't a status, so it's outline.
 */
export function expiryTone(
  endAt: string | null | undefined,
  now = Date.now(),
): "danger" | "warning" | "neutral" | "outline" {
  if (!endAt) return "outline";
  const ms = new Date(endAt).getTime() - now;
  // Under two days, describeSpan counts hours: all of them danger.
  if (ms < 2 * DAY_MS) return "danger";
  const days = Math.round(ms / DAY_MS);
  if (days < 7) return "danger";
  if (days < 30) return "warning";
  return "neutral";
}

/** "1 override", "2 overrides". */
export function plural(n: number, unit: string): string {
  return `${String(n)} ${unit}${n === 1 ? "" : "s"}`;
}

/** Like plural, with thousands separators: "1 client secret", "1,012 client secrets". */
export function counted(n: number, unit: string): string {
  return `${n.toLocaleString()} ${unit}${n === 1 ? "" : "s"}`;
}

/** A sync lag, such as "45 s" or "3 min". */
export function formatLag(seconds: number): string {
  if (seconds < 120) return `${String(seconds)} s`;
  if (seconds < 7200) return `${String(Math.floor(seconds / 60))} min`;
  if (seconds < 172800) return `${String(Math.floor(seconds / 3600))} h`;
  return `${String(Math.floor(seconds / 86400))} days`;
}

/** How long ago it was, such as "just now", "45 min ago" or "3 days ago". */
export function describeAgo(at: string, now = Date.now()): string {
  const seconds = Math.max(0, Math.floor((now - new Date(at).getTime()) / 1000));
  return seconds < 60 ? "just now" : `${formatLag(seconds)} ago`;
}

/**
 * What people see each value of the rotation schedule called, in its time
 * order: on its rows, in lists of values, in what a Lock clears and in the
 * audit log.
 */
export const rotationValueNames: [keyof RotationValues, string][] = [
  ["lifetimeDays", "Lifetime"],
  ["headsUpOffsetDays", "Heads-up email"],
  ["rotationThresholdDays", "Rotation"],
  ["deletionWarningOffsetDays", "Deletion warning email"],
  ["gracePeriodDays", "Grace period"],
];

/** A value's name: "Rotation", "Heads-up email". An audit entry's field may be one there's no name for. */
export function rotationValueName(field: string): string {
  return rotationValueNames.find(([f]) => f === field)?.[1] ?? field;
}

const defaultNames: Record<string, string> = {
  lifetime: rotationValueName("lifetimeDays"),
  headsUpOffset: rotationValueName("headsUpOffsetDays"),
  rotationThreshold: rotationValueName("rotationThresholdDays"),
  deletionWarningOffset: rotationValueName("deletionWarningOffsetDays"),
  gracePeriod: rotationValueName("gracePeriodDays"),
  unmanagedExpiryWarningOffsets: "Expiry warning emails",
  syncIntervalSeconds: "sync interval",
  listSyncIntervalSeconds: "list sync interval",
};

const weekdayNames = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

/** Who a digest sent now went to, as its audit entry records it. */
function describeDigestAudience(d: Record<string, unknown>): string {
  if (d.to === "self") return "to themselves";
  // A Team digest's extra addresses are recorded apart, and only its Team
  // owners and Organization admins get that count.
  const n =
    (typeof d.recipients === "number" ? d.recipients : 0) +
    (typeof d.extraAddresses === "number" ? d.extraAddresses : 0);
  return `to its ${plural(n, "recipient")}`;
}

/** Describes digest settings as an audit entry records them. */
export function describeDigest(v: unknown): string {
  if (typeof v !== "object" || v === null) return "unknown settings";
  const s = v as Record<string, unknown>;
  if (s.cadence === "off") return "off";
  const minute = typeof s.minute === "number" ? s.minute : 0;
  const at = `${String(Math.floor(minute / 60)).padStart(2, "0")}:${String(minute % 60).padStart(2, "0")}`;
  const zone = typeof s.timeZone === "string" ? ` ${s.timeZone}` : "";
  if (s.cadence === "daily") return `daily at ${at}${zone}`;
  if (s.cadence === "monthly") {
    const on = typeof s.monthDay === "number" ? ` ${onMonthDay(s.monthDay)}` : "";
    return `monthly${on} at ${at}${zone}`;
  }
  const day = typeof s.weekday === "number" ? (weekdayNames[s.weekday] ?? "") : "";
  return `weekly on ${day} at ${at}${zone}`;
}

/** A version of the Organization digest, as an audit entry records it. */
function digestVersionLabel(v: unknown): string {
  return v === "admin" ? "Admin version" : v === "member" ? "Member version" : "unknown version";
}

/** Names the Organization defaults an audit entry's from and to differ in. */
function describeDefaultsChange(d: Record<string, unknown>): AuditSentence {
  const from = d.from && typeof d.from === "object" ? (d.from as Record<string, unknown>) : {};
  const to = d.to && typeof d.to === "object" ? (d.to as Record<string, unknown>) : {};
  const changed = Object.keys(defaultNames)
    .filter((k) => JSON.stringify(from[k]) !== JSON.stringify(to[k]))
    .map((k) => defaultNames[k]);
  const defaults = organizationSettings("Organization defaults", "defaults");
  const said =
    changed.length > 0
      ? s`Changed the ${defaults}: ${changed.join(", ")}`
      : s`Changed the ${defaults}`;
  const cleared = Array.isArray(d.clearedOverrides) ? d.clearedOverrides.length : 0;
  const withOverrides =
    cleared > 0
      ? s`${said}. Locking cleared ${plural(cleared, "override")}: ${describeClearedOverrides(d.clearedOverrides)}`
      : said;
  /** The Teams' values that the save cleared or lowered, each as it was. */
  const teams = (v: unknown[]) =>
    v
      .flatMap((x: unknown) => {
        if (typeof x !== "object" || x === null) return [];
        const t = x as Record<string, unknown>;
        return [`the ${text(t, "team")} Team’s ${describeOldTeamDefaults([t])}`];
      })
      .join("; ");
  const clearedTeams = Array.isArray(d.clearedTeamDefaults) ? d.clearedTeamDefaults : [];
  const withCleared =
    clearedTeams.length > 0
      ? s`${withOverrides}. Locking cleared ${plural(clearedTeams.length, "Team default")}: ${teams(clearedTeams)}`
      : withOverrides;
  const lowered = Array.isArray(d.loweredTeamDefaults) ? d.loweredTeamDefaults : [];
  return lowered.length > 0
    ? s`${withCleared}. A lower longest Lifetime lowered ${plural(lowered.length, "Team default")}: ${teams(lowered)}`
    : withCleared;
}

/**
 * A change to a Team's defaults, naming each value that changed, from
 * what to what, and each Lock: "Changed the Payments Team’s defaults:
 * Rotation Organization default → 21 days, Locked". Then, in older
 * entries, the overrides a Lock cleared.
 */
function describeTeamDefaultsChange(e: AuditEntry): AuditSentence {
  const d = e.details;
  const record = (v: unknown) => (v && typeof v === "object" ? (v as Record<string, unknown>) : {});
  const from = record(d.from);
  const to = record(d.to);
  const fromLocked = record(from.locked);
  const toLocked = record(to.locked);
  const days = (v: unknown) => (typeof v === "number" ? plural(v, "day") : "Organization default");
  const changed: AuditSentence[] = rotationValueNames.flatMap(([k, name]) => {
    const valueChanged = JSON.stringify(from[k] ?? null) !== JSON.stringify(to[k] ?? null);
    const wasLocked = fromLocked[k] === true;
    const isLocked = toLocked[k] === true;
    if (valueChanged) {
      const lock = isLocked && !wasLocked ? ", Locked" : wasLocked && !isLocked ? ", unlocked" : "";
      return [[`${name} ${days(from[k])} → ${days(to[k])}${lock}`]];
    }
    if (isLocked && !wasLocked) return [[`${name} Locked at ${days(to[k])}`]];
    if (wasLocked && !isLocked) return [[`${name} unlocked`]];
    return [];
  });
  const fromVault = vaultName(from.vault);
  const toVault = vaultName(to.vault);
  const vaultWasLocked = from.vaultLocked === true;
  const vaultIsLocked = to.vaultLocked === true;
  if (fromVault !== toVault) {
    const lock =
      vaultIsLocked && !vaultWasLocked
        ? ", Locked"
        : vaultWasLocked && !vaultIsLocked
          ? ", unlocked"
          : "";
    changed.push(s`Key Vault ${vaultOf(from.vault)} → ${vaultOf(to.vault)}${lock}`);
  } else if (vaultIsLocked && !vaultWasLocked) {
    changed.push(s`Key Vault Locked to ${vaultOf(to.vault)}`);
  } else if (vaultWasLocked && !vaultIsLocked) {
    changed.push(["Key Vault unlocked"]);
  }
  const defaults = teamSettings(e, "defaults", "defaults");
  const said =
    d.reason === "vault_registered"
      ? s`Registering ${vaultOf(to.vault)} changed the ${team(e)} Team’s ${defaults}`
      : d.reason === "longest_lifetime_lowered"
        ? s`Lowering the longest Lifetime in the ${organizationSettings("Organization defaults", "defaults")} changed the ${team(e)} Team’s ${defaults}`
        : s`Changed the ${team(e)} Team’s ${defaults}`;
  const withChanges =
    changed.length > 0
      ? s`${said}: ${changed.reduce((all, change) => s`${all}, ${change}`)}`
      : said;
  const cleared = Array.isArray(d.clearedOverrides) ? d.clearedOverrides.length : 0;
  return cleared > 0
    ? s`${withChanges}. Locking cleared ${plural(cleared, "override")}: ${describeClearedOverrides(d.clearedOverrides)}`
    : withChanges;
}

/**
 * An app registration default the upgrade removed, with what it held and
 * what became of its vault: "Removed the app registration default of
 * ledger-export on upgrade: Lifetime 365 days, extra address
 * finance-ops@contoso.example. Its vault became the Payments Team’s default
 * Key Vault."
 */
function describeAppDefaultRemoved(e: AuditEntry): AuditSentence {
  const d = e.details;
  const held = rotationValueNames.flatMap(([k, name]) =>
    typeof d[k] === "number" ? [`${name} ${String(d[k])} days`] : [],
  );
  const vault = typeof d.vaultUri === "string" ? vaultHost(d.vaultUri) : "";
  if (vault) held.unshift(`vault ${vault}`);
  const addresses = Array.isArray(d.extraRecipients)
    ? d.extraRecipients.filter((a): a is string => typeof a === "string")
    : [];
  if (addresses.length > 0) {
    held.push(
      `${addresses.length === 1 ? "extra address" : "extra addresses"} ${addresses.join(", ")}`,
    );
  }
  const said = s`Removed the app registration default of ${app(e)} on upgrade${
    held.length > 0 ? `: ${held.join(", ")}` : ""
  }.`;
  if (d.vaultBecameTeamDefault === true) {
    return s`${said} Its vault became the ${team(e)} Team’s default Key Vault.`;
  }
  return said;
}

/**
 * A Team's default Key Vault as the audit log records it, by vaultName,
 * with its ID where it's a Registered vault.
 */
function vaultOf(v: unknown): AuditName | string {
  const r = record(v);
  return named("key_vault", text(r, "registeredVaultId"), vaultName(v));
}

/**
 * A Team's default Key Vault's name as the audit log records it, by its
 * name, or its host: "none" if it has none.
 */
function vaultName(v: unknown): string {
  if (!v || typeof v !== "object") return "none";
  const r = v as Record<string, unknown>;
  const name = text(r, "name");
  return name || vaultHost(text(r, "vaultUri"));
}

/**
 * What cleared part of a Team's defaults, and what it cleared: an
 * Organization Lock its own value of it, or a change to the vaults its
 * default Key Vault.
 */
function describeTeamDefaultsCleared(e: AuditEntry): AuditSentence {
  const d = e.details;
  const whose = s`the ${team(e)} Team’s`;
  const vault = vaultOf(d.clearedVault);
  const defaultVault = teamSettings(e, "default Key Vault", "defaults");
  const andLock = d.vaultLocked === true ? ", and its Lock" : "";
  switch (d.reason) {
    case "vault_unshared":
      return s`Unsharing ${vault} cleared ${whose} ${defaultVault}${andLock}`;
    case "vault_removed":
      return s`Removing ${vault} cleared ${whose} ${defaultVault}${andLock}`;
    case "vault_registered":
      return s`Registering ${vault} without sharing it with the Team cleared ${whose} ${defaultVault}${andLock}`;
    case "unregistered_vaults_not_allowed":
      return s`Allowing only Registered vaults cleared ${whose} ${defaultVault}, ${vault}${andLock}`;
    default:
      return s`Locking the ${organizationSettings("Organization defaults", "defaults")} cleared ${whose} ${teamSettings(e, "defaults", "defaults")}: ${describeOldTeamDefaults(d.cleared)}`;
  }
}

/** The Team defaults a Lock cleared, or a lower longest Lifetime lowered, each with its old value: "Rotation, 21 days". */
function describeOldTeamDefaults(v: unknown): string {
  if (!Array.isArray(v)) return "";
  return v
    .flatMap((x: unknown) => {
      if (typeof x !== "object" || x === null) return [];
      const t = x as Record<string, unknown>;
      const field = text(t, "field");
      const old = typeof t.old === "number" ? plural(t.old, "day") : "";
      return [`${rotationValueName(field)}, ${old}${t.locked === true ? ", Locked" : ""}`];
    })
    .join("; ");
}

/**
 * An override of a default that a Lock cleared, as older audit entries
 * record it: what kept it, and which value it is. A Lock clears none now.
 */
interface OverrideOf {
  appRegistration: string;
  field: string;
  /** A Rotation binding's, or an app registration default's, which were retired. */
  kind: "rotation_binding" | "app_registration_default";
  keyVaultSecretName?: string | null;
  /**
   * The binding's vault, which names it first: an audit entry's from before
   * entries recorded it has none.
   */
  vaultUri?: string;
  registeredVault?: { name: string } | null;
}

/**
 * One override of an Organization default, set to days, as a phrase:
 * "Rotation 21 days on the Rotation binding contoso-prod / payroll of
 * Payroll API".
 */
function describeOverride(o: OverrideOf, days: number): string {
  const named = bindingLabel({
    registeredVault: o.registeredVault ?? null,
    vaultUri: o.vaultUri ?? "",
    keyVaultSecretName: o.keyVaultSecretName ?? "",
  });
  const where =
    o.kind === "rotation_binding"
      ? `the Rotation binding ${named} of ${o.appRegistration}`
      : `the app registration default of ${o.appRegistration}`;
  return `${rotationValueName(o.field)} ${plural(days, "day")} on ${where}`;
}

/**
 * What registering a vault at a URI does to the Teams whose default Key
 * Vault is that URI, naming each once: those it's shared with have it as
 * the Registered vault, and those it isn't lose it, with its Lock. "It’s the
 * default Key Vault of Payments and Identity (Locked), by its URI.
 * Registering it makes the Payments Team’s default this Registered vault,
 * and clears the Identity Team’s, which it isn’t shared with, and the
 * Lock." None if there are no such Teams.
 */
export function registersTeamDefaultVault(
  becomes: { team: string }[],
  clears: { team: string; locked: boolean }[],
): string[] {
  if (becomes.length === 0 && clears.length === 0) return [];
  const list = (names: string[]) =>
    names.length > 1
      ? `${names.slice(0, -1).join(", ")} and ${names[names.length - 1] ?? ""}`
      : (names[0] ?? "");
  const whose = (teams: { team: string }[]) =>
    teams.length === 1
      ? `the ${teams[0]?.team ?? ""} Team’s`
      : `the ${list(teams.map((t) => t.team))} Teams’`;
  const locks = clears.filter((t) => t.locked).length;
  const lock = locks === 0 ? "" : locks === 1 ? ", and the Lock" : ", and the Locks";
  const intro = `It’s the default Key Vault of ${list([
    ...becomes.map((t) => t.team),
    ...clears.map((t) => `${t.team}${t.locked ? " (Locked)" : ""}`),
  ])}, by its URI.`;
  let what: string;
  if (clears.length === 0) {
    what =
      becomes.length === 1
        ? "Registering it makes its default this Registered vault."
        : "Registering it makes their defaults this Registered vault.";
  } else if (becomes.length === 0) {
    what = `Registering it clears ${clears.length === 1 ? "that default" : "those defaults"}${lock}, as it isn’t shared with ${clears.length === 1 ? "that Team" : "those Teams"}.`;
  } else {
    what = `Registering it makes ${whose(becomes)} ${becomes.length === 1 ? "default" : "defaults"} this Registered vault, and clears ${whose(clears)}, which it isn’t shared with${lock}.`;
  }
  return [`${intro} ${what}`];
}

/**
 * What unsharing or removing a Registered vault does to the Teams whose
 * default Key Vault it is, as a sentence: "It’s the default Key Vault of
 * Payments (Locked) and Identity. Removing it clears that, and the Lock."
 */
export function clearsTeamDefaultVault(
  teams: { team: string; locked: boolean }[],
  doing: "Removing" | "Unsharing",
): string {
  const each = teams.map((t) => `${t.team}${t.locked ? " (Locked)" : ""}`);
  const list =
    each.length > 1
      ? `${each.slice(0, -1).join(", ")} and ${each[each.length - 1] ?? ""}`
      : (each[0] ?? "");
  const locks = teams.filter((t) => t.locked).length;
  const lockText = locks === 0 ? "" : locks === 1 ? ", and the Lock" : ", and the Locks";
  return `It’s the default Key Vault of ${list}. ${doing} it clears ${teams.length === 1 ? "that" : "those"}${lockText}.`;
}

/**
 * The overrides an audit entry says a Lock cleared, each with its old
 * value, so an Organization admin can set it again after unlocking.
 */
function describeClearedOverrides(v: unknown): string {
  if (!Array.isArray(v)) return "";
  return v
    .flatMap((x: unknown) => {
      if (typeof x !== "object" || x === null) return [];
      const o = x as Record<string, unknown>;
      const old = typeof o.old === "number" ? o.old : NaN;
      const kind = o.kind === "rotation_binding" ? "rotation_binding" : "app_registration_default";
      return [
        describeOverride(
          {
            kind,
            appRegistration: text(o, "appRegistration"),
            keyVaultSecretName: text(o, "keyVaultSecretName"),
            vaultUri: text(o, "vaultUri"),
            registeredVault: text(o, "registeredVault")
              ? { name: text(o, "registeredVault") }
              : null,
            field: text(o, "field"),
          },
          old,
        ),
      ];
    })
    .join("; ");
}

function roleName(role: string): string {
  return role === "admin" || role === "member" ? roleLabel[role] : role;
}

/**
 * What an Invitation's entry says of an Organization admin's: nothing for a
 * member's, which every Invitation was before they had roles, nor for one
 * accepted by a member, whose role it didn't change.
 */
function asOrganizationAdmin(d: AuditEntry["details"]): string {
  return d.role === "admin" && d.alreadyMember !== true ? " as an Organization admin" : "";
}

function teamRoleName(role: string): string {
  return role === "owner" || role === "member" ? teamRoleLabel[role] : role;
}

/**
 * The member an entry's details, or a part of them, name: by their
 * displayName, and their accountId.
 */
function member(details: Record<string, unknown>): AuditName | string {
  return named("account", text(details, "accountId"), text(details, "displayName"));
}

/** The member a Team member took the place of, if one did. */
function replacing(details: Record<string, unknown>): AuditSentence {
  const who = record(details.replacing);
  return text(who, "displayName") ? s`, in place of ${member(who)}` : [];
}

/** Whether Lookout can rotate the app registration's client secrets, and why not. */
export function writeAccessLabel(app: AppRegistration, tenant: EntraTenant | undefined): string {
  if (app.writeAccess) {
    return tenant?.writeMode.mode === "owned_only" ? "Yes, as an Entra owner" : "Yes";
  }
  if (app.deletedInEntraAt) return "No: deleted in Entra";
  if (tenant?.writeMode.mode === "owned_only") return "No: Lookout isn’t an Entra owner";
  return "No";
}

/** A URL-safe slug for an Organization name, as the API accepts it. */
export function slugify(name: string): string {
  return name
    .normalize("NFKD")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+/, "")
    .slice(0, 40)
    .replace(/-+$/, "");
}

/** Describes a download of the audit log, as its audit entry records it. */
function describeExport(d: Record<string, unknown>): string {
  const format = text(d, "format").toUpperCase() || "a file";
  const n = typeof d.entries === "number" ? d.entries : 0;
  const entries = n === 1 ? "1 entry" : `${n.toLocaleString()} entries`;
  const filters = d.filters;
  const filtered =
    typeof filters === "object" && filters !== null && Object.keys(filters).length > 0;
  return `Exported the audit log as ${format}${filtered ? ", filtered" : ""}: ${entries}`;
}

/** How a bulk action on requests' entries say what it does. */
const requestDecisions: Record<string, { ing: string; ed: string; Ed: string } | undefined> = {
  "requests.approve": { ing: "approving", ed: "approved", Ed: "Approved" },
  "requests.deny": { ing: "denying", ed: "denied", Ed: "Denied" },
  "requests.cancel": { ing: "cancelling", ed: "cancelled", Ed: "Cancelled" },
};

/** How a bulk action on members' or Invitations' entries say what it does (bulk-actions.md slice 8). */
const memberBulkActions: Record<
  string,
  { ing: string; ed: string; Ed: string; noun: string } | undefined
> = {
  "team_members.remove": { ing: "removing", ed: "removed", Ed: "Removed", noun: "member" },
  "members.remove": { ing: "removing", ed: "removed", Ed: "Removed", noun: "member" },
  "invitations.revoke": { ing: "revoking", ed: "revoked", Ed: "Revoked", noun: "Invitation" },
  "invitations.resend": { ing: "resending", ed: "resent", Ed: "Resent", noun: "Invitation" },
};

/**
 * A bulk action's own entry: what it does, as the result line will say it
 * (bulk-actions.md §9), and how many rows. Each object it changed has an
 * entry of its own. The first count names the bulk action, which links to
 * its result page while it's kept.
 */
function describeBulkAction(e: AuditEntry): AuditSentence {
  const d = e.details;
  const action = e.action;
  const n = (key: string) => (typeof d[key] === "number" ? d[key] : 0);
  const bulkAction = text(d, "action");
  const teamId = text(d, "teamId");
  // The words that link to its result page: one of its counts.
  const result = (words: string): AuditName => ({
    ...target(e, words),
    ...(bulkAction ? { bulkAction: bulkAction as BulkActionName } : {}),
    ...(teamId ? { teamId } : {}),
  });
  const cleanup = bulkAction === "app_registrations.clean_up_expired";
  const claim = bulkAction === "app_registrations.claim";
  const request = bulkAction === "app_registrations.request";
  const forTeam = text(d, "team") ? ` for the ${text(d, "team")} Team` : "";
  const skipping = n("skipped") > 0 ? `, skipping ${n("skipped").toLocaleString()}` : "";
  const notStarted = n("notStarted").toLocaleString();
  const failed = n("failed") > 0 ? `; ${n("failed").toLocaleString()} failed` : "";
  const decision = requestDecisions[bulkAction];
  if (decision) {
    const requests = (k: number) => result(counted(k, "request"));
    switch (action) {
      case "bulk_action.started":
        return s`Started ${decision.ing} ${requests(n("rows"))}${skipping}`;
      case "bulk_action.stopped":
        return s`Stopped ${decision.ing} requests: ${requests(n("done"))} ${decision.ed}, ${notStarted} not started`;
      default:
        return s`${decision.Ed} ${requests(n("done"))}${failed}`;
    }
  }
  const member = memberBulkActions[bulkAction];
  if (member) {
    const from =
      bulkAction === "team_members.remove"
        ? ` from the ${text(d, "team") || "deleted"} Team`
        : bulkAction === "members.remove"
          ? " from the Organization"
          : "";
    const rows = (k: number) => result(counted(k, member.noun));
    switch (action) {
      case "bulk_action.started":
        return s`Started ${member.ing} ${rows(n("rows"))}${from}${skipping}`;
      case "bulk_action.stopped":
        return s`Stopped ${member.ing} ${member.noun}s${from}: ${rows(n("done"))} ${member.ed}, ${notStarted} not started`;
      default:
        return s`${member.Ed} ${rows(n("done"))}${from}${failed}`;
    }
  }
  if (request || claim) {
    const apps = (k: number) => result(counted(k, "app registration"));
    const [ing, ed, Ed] = request
      ? ["requesting", "requested", "Requested"]
      : ["claiming", "claimed", "Claimed"];
    switch (action) {
      case "bulk_action.started":
        return s`Started ${ing} ${apps(n("rows"))}${forTeam}${skipping}`;
      case "bulk_action.stopped":
        return s`Stopped ${ing}${forTeam}: ${apps(n("done"))} ${ed}, ${notStarted} not started`;
      default:
        return s`${Ed} ${apps(n("done"))}${forTeam}${failed}`;
    }
  }
  if (bulkAction === "teams.delete") {
    const teams = (k: number) => result(counted(k, "Team"));
    switch (action) {
      case "bulk_action.started":
        return s`Started deleting ${teams(n("rows"))}${skipping}`;
      case "bulk_action.stopped":
        return s`Stopped deleting Teams: ${teams(n("done"))} deleted, ${notStarted} not started`;
      default:
        return s`Deleted ${teams(n("done"))}${failed}`;
    }
  }
  if (bulkAction === "rotation_bindings.update_to_defaults") {
    const bindings = (k: number) => result(counted(k, "Rotation binding"));
    const values = Array.isArray(d.values)
      ? d.values.filter((v) => typeof v === "string").map((v) => rotationValueName(v))
      : [];
    const of = values.length > 0 ? ` (${values.join(", ")})` : "";
    switch (action) {
      case "bulk_action.started":
        return s`Started updating ${bindings(n("rows"))} to current defaults${of}${skipping}`;
      case "bulk_action.stopped":
        return s`Stopped updating Rotation bindings to current defaults: ${bindings(n("done"))} updated, ${notStarted} not started`;
      default:
        return s`Updated ${bindings(n("done"))} to current defaults${failed}`;
    }
  }
  const what = cleanup ? "cleaning up expired client secrets" : "a bulk action";
  const rows = (k: number) => result(counted(k, cleanup ? "app registration" : "row"));
  switch (action) {
    case "bulk_action.started":
      return s`Started ${what} on ${rows(n("rows"))}${skipping}`;
    case "bulk_action.stopped":
      return s`Stopped ${what}: ${rows(n("done"))} done, ${notStarted} not started`;
    default:
      return cleanup
        ? s`Cleaned up ${counted(n("clientSecretsDeleted"), "expired client secret")} on ${rows(n("done"))}${failed}`
        : s`Finished a bulk action: ${rows(n("done"))} done${failed}`;
  }
}
