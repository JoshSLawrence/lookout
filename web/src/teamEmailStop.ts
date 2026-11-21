import type { MyTeamEmail, TeamEmailGroup } from "./api/client";

/**
 * A Team email's footer link to stop one group of it, as the Notifications
 * page's URL carries it: /o/{orgSlug}/notifications?team={teamId}&stop=
 * {digest|routine|attention} (the server's notify.StopPath). Nothing
 * changes until the member confirms, so a forwarded email, or a mail
 * scanner that follows links, can't turn anything off.
 */
export interface StopSearch {
  /** The Team's ID, as the link has it, unchecked. */
  team?: string;
  /** The group, as the link has it, unchecked. */
  stop?: string;
}

/** The longest value of either parameter the page keeps: a UUID is 36. */
const maxStopParam = 64;

/** The stop link's parameters, kept as text to check against the member's Teams. */
export function validateStopSearch(search: Record<string, unknown>): StopSearch {
  const out: StopSearch = {};
  for (const key of ["team", "stop"] as const) {
    const v = search[key];
    if (v === undefined) continue;
    // A value that isn't text, such as a number the router parsed, is
    // kept as text, so the page can say the link is wrong.
    const s = typeof v === "string" ? v : JSON.stringify(v);
    out[key] = s.slice(0, maxStopParam);
  }
  return out;
}

const groups: readonly TeamEmailGroup[] = ["digest", "routine", "attention"];

/** What the page does with a stop link, given the member's Teams here. */
export type StopOutcome =
  /** Ask to confirm turning group off for team. */
  | { kind: "confirm"; team: MyTeamEmail; group: TeamEmailGroup }
  /** It's off already. */
  | { kind: "already-off"; team: MyTeamEmail; group: TeamEmailGroup }
  /** A Team owner's Needs attention, which they always get. */
  | { kind: "locked"; team: MyTeamEmail; group: TeamEmailGroup }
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
  if (search.team === undefined && search.stop === undefined) return undefined;
  const group = groups.find((g) => g === search.stop);
  if (group === undefined || search.team === undefined || !uuidPattern.test(search.team)) {
    return { kind: "invalid" };
  }
  const id = search.team.toLowerCase();
  const team = teams.find((t) => t.team.id.toLowerCase() === id);
  if (!team) return { kind: "not-member" };
  if (team.locked.includes(group)) return { kind: "locked", team, group };
  if (!team.receives[group]) return { kind: "already-off", team, group };
  return { kind: "confirm", team, group };
}
