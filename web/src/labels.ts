import type { AuditEntry, Invitation, Role, WriteMode } from "./api/client";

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
    case "entra_tenant.registered":
      return `Registered the Entra tenant ${text(d, "displayName")}`;
    case "entra_tenant.updated":
      return `Changed the Entra tenant ${text(d, "displayName")}${describeEntraChanges(d.changes)}`;
    case "entra_tenant.removed":
      return `Removed the Entra tenant ${text(d, "displayName")}`;
    default:
      return e.action;
  }
}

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

/** What each write mode lets Lookout do. */
export const writeModeHelp: Record<WriteMode, string> = {
  tenant_wide:
    "Application.ReadWrite.All: Lookout can rotate client secrets on every app registration.",
  owned_only:
    "Application.Read.All and Application.ReadWrite.OwnedBy: Lookout can rotate client secrets only on app registrations it’s an Entra owner of.",
  read_only:
    "Application.Read.All only: Lookout shows the app registrations but can’t rotate client secrets.",
  insufficient:
    "The connection can’t read every app registration. Grant it Application.ReadWrite.All, or Application.Read.All and Application.ReadWrite.OwnedBy.",
};

/** A sync lag, such as "45 s" or "3 min". */
export function formatLag(seconds: number): string {
  if (seconds < 120) return `${String(seconds)} s`;
  if (seconds < 7200) return `${String(Math.floor(seconds / 60))} min`;
  if (seconds < 172800) return `${String(Math.floor(seconds / 3600))} h`;
  return `${String(Math.floor(seconds / 86400))} days`;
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
