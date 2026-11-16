import type { AuditEntry, Invitation, NotificationDelivery, Role } from "./api/client";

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

export const deliveryStatusLabel: Record<NotificationDelivery["status"], string> = {
  pending: "Pending",
  sending: "Sending",
  sent: "Sent",
  failed: "Failed",
  unknown: "May have been sent",
};

export const eventKindLabel: Record<NotificationDelivery["eventKind"], string> = {
  invitation: "Invitation",
  mail_connection_test: "Test email",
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
    case "mail_connection.created":
      return `Set up the Mail connection, sending as ${text(d, "senderMailbox")}`;
    case "mail_connection.updated":
      return d.clientSecretChanged === true
        ? `Changed the Mail connection and its client secret, sending as ${text(d, "senderMailbox")}`
        : `Changed the Mail connection, sending as ${text(d, "senderMailbox")}`;
    default:
      return e.action;
  }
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
