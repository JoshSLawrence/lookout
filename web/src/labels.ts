import type { AuditEntry, Invitation, OwnershipTransfer, Role, TeamRole } from "./api/client";

/** How the UI names each role, in the glossary's words. */
export const roleLabel: Record<Role, string> = {
  admin: "Organization admin",
  member: "Member",
};

export const teamRoleLabel: Record<TeamRole, string> = {
  owner: "Team owner",
  member: "Team member",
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

export const actingRoleLabel: Record<AuditEntry["actingRole"], string> = {
  platform_operator: "Platform operator",
  organization_admin: "Organization admin",
  organization_member: "Organization member",
  team_owner: "Team owner",
  team_member: "Team member",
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
    case "team.created":
      return `Created the Team ${text(d, "team")}`;
    case "team.deleted":
      return `Deleted the Team ${text(d, "team")}`;
    case "team.member_added":
      return `Added ${text(d, "displayName")} to ${text(d, "team")} as ${teamRoleName(text(d, "role"))}${replacing(d)}`;
    case "team.member_role_changed":
      return `Changed ${text(d, "displayName")} in ${text(d, "team")} from ${teamRoleName(text(d, "from"))} to ${teamRoleName(text(d, "to"))}${replacing(d)}`;
    case "team.member_removed":
      if (d.left === true) return `Left the Team ${text(d, "team")}`;
      return d.removedFromOrganization === true
        ? `Removed ${text(d, "displayName")} from ${text(d, "team")}, with the Organization`
        : `Removed ${text(d, "displayName")} from ${text(d, "team")}`;
    case "team.ownership_transferred":
      return `Transferred Team ownership of ${text(d, "team")} from ${name(d, "from")} to ${name(d, "to")}`;
    default:
      return e.action;
  }
}

function roleName(role: string): string {
  return role === "admin" || role === "member" ? roleLabel[role] : role;
}

function teamRoleName(role: string): string {
  return role === "owner" || role === "member" ? teamRoleLabel[role] : role;
}

/** The displayName of the Account in details[key]. */
function name(details: Record<string, unknown>, key: string): string {
  const v = details[key];
  return typeof v === "object" && v !== null
    ? text(v as Record<string, unknown>, "displayName")
    : "";
}

function replacing(details: Record<string, unknown>): string {
  const who = name(details, "replacing");
  return who ? `, in place of ${who}` : "";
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
