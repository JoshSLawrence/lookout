import type { AuditEntry, Invitation, Role } from "./api/client";

/** How the UI names each role, in the glossary's words. */
export const roleLabel: Record<Role, string> = {
  admin: "Organization admin",
  member: "Member",
};

export const invitationStatusLabel: Record<Invitation["status"], string> = {
  pending: "Pending",
  expired: "Expired",
  accepted: "Accepted",
  declined: "Declined",
  revoked: "Revoked",
};

export const actingRoleLabel: Record<AuditEntry["actingRole"], string> = {
  platform_operator: "Platform operator",
  organization_admin: "Organization admin",
  invitee: "Invitee",
  system: "System",
};

function text(details: Record<string, unknown>, key: string): string {
  const v = details[key];
  return typeof v === "string" ? v : "";
}

/** Describes an audit entry in a sentence, from its action and details. */
export function describeAuditEntry(e: AuditEntry): string {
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
      return `Changed ${text(d, "displayName")} from ${roleName(text(d, "from"))} to ${roleName(text(d, "to"))}`;
    case "member.removed":
      return `Removed ${text(d, "displayName")} from the Organization`;
    case "invitation.sent":
      return `Invited ${text(d, "email")}`;
    case "invitation.resent":
      return `Resent the Invitation to ${text(d, "email")}`;
    case "invitation.revoked":
      return `Revoked the Invitation to ${text(d, "email")}`;
    case "invitation.accepted":
      return `Accepted the Invitation to ${text(d, "email")}`;
    case "invitation.declined":
      return `Declined the Invitation to ${text(d, "email")}`;
    case "organization_defaults.changed":
      return describeDefaultsChange(d);
    default:
      return e.action;
  }
}

const defaultNames: Record<string, string> = {
  lifetime: "Lifetime",
  rotationThreshold: "rotation threshold",
  headsUpOffset: "heads-up offset",
  deletionWarningOffset: "deletion-warning offset",
  unmanagedExpiryWarningOffsets: "Expiry warning offsets",
};

/** Names the Organization defaults an audit entry's from and to differ in. */
function describeDefaultsChange(d: Record<string, unknown>): string {
  const from = d.from && typeof d.from === "object" ? (d.from as Record<string, unknown>) : {};
  const to = d.to && typeof d.to === "object" ? (d.to as Record<string, unknown>) : {};
  const changed = Object.keys(defaultNames)
    .filter((k) => JSON.stringify(from[k]) !== JSON.stringify(to[k]))
    .map((k) => defaultNames[k]);
  return changed.length > 0
    ? `Changed the Organization defaults: ${changed.join(", ")}`
    : "Changed the Organization defaults";
}

function roleName(role: string): string {
  return role === "admin" || role === "member" ? roleLabel[role] : role;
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
