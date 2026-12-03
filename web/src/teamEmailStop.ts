import type { MyTeamEmail, TeamEmailGroup } from "./api/client";

/**
 * An email's footer link to stop one group of it, as the Notifications
 * page's URL carries it. A Team email's is /o/{orgSlug}/notifications?team=
 * {teamId}&stop={digest|routine|attention} (the server's notify.StopPath);
 * an Organization admin's is ?as=organization-admin&stop={routine|attention|
 * claim_requests} (notify.AdminStopPath, read by adminStopOutcome). Nothing
 * changes until the person confirms, so a forwarded email, or a mail
 * scanner that follows links, can't turn anything off.
 */
export interface StopSearch {
  /** Whose email it stops, "organization-admin" for Organization admin email, unchecked. */
  as?: string;
  /** The Team's ID, as the link has it, unchecked. */
  team?: string;
  /** The group, as the link has it, unchecked. */
  stop?: string;
}

/** The longest value of any parameter the page keeps: a UUID is 36. */
const maxStopParam = 64;

/** The stop link's parameters, kept as text to check against the member's Teams. */
export function validateStopSearch(search: Record<string, unknown>): StopSearch {
  const out: StopSearch = {};
  for (const key of ["as", "team", "stop"] as const) {
    const v = search[key];
    if (v === undefined) continue;
    // A value that isn't text, such as a number the router parsed, is
    // kept as text, so the page can say the link is wrong.
    const s = typeof v === "string" ? v : JSON.stringify(v);
    out[key] = s.slice(0, maxStopParam);
  }
  return out;
}

/** An Organization admin's stop link's as. */
export const asOrganizationAdmin = "organization-admin";

/**
 * Which stop link the URL has, if any: an Organization admin's, or a Team
 * email's. One with any other as is a Team email's, which the page then
 * says it can't read unless it names a Team and a group.
 */
export function splitStopSearch(search: StopSearch): { team?: StopSearch; admin?: StopSearch } {
  if (search.as === asOrganizationAdmin) return { admin: search };
  if (search.as === undefined && search.team === undefined && search.stop === undefined) return {};
  return { team: search };
}

const groups: readonly TeamEmailGroup[] = ["digest", "routine", "attention"];

/** What the page does with a stop link, given the member's Teams here. */
export type StopOutcome =
  /** Ask to confirm turning group off for team. */
  | { kind: "confirm"; team: MyTeamEmail; group: TeamEmailGroup }
  /** It's off already. */
  | { kind: "already-off"; team: MyTeamEmail; group: TeamEmailGroup }
  /** The member isn't on the Team, or there's no such Team here. */
  | { kind: "not-member" }
  /** The link's group or Team isn't one Lookout makes. */
  | { kind: "invalid" };

const uuidPattern = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/**
 * What a stop link asks, given teams, the Teams the signed-in Account is on
 * in the Organization, or undefined if it isn't a stop link.
 */
export function stopOutcome(search: StopSearch, teams: MyTeamEmail[]): StopOutcome | undefined {
  if (search.as === undefined && search.team === undefined && search.stop === undefined) {
    return undefined;
  }
  const group = groups.find((g) => g === search.stop);
  if (group === undefined || search.team === undefined || !uuidPattern.test(search.team)) {
    return { kind: "invalid" };
  }
  const id = search.team.toLowerCase();
  const team = teams.find((t) => t.team.id.toLowerCase() === id);
  if (!team) return { kind: "not-member" };
  if (!team.receives[group]) return { kind: "already-off", team, group };
  return { kind: "confirm", team, group };
}
