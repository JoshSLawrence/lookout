import type { QueryClient } from "@tanstack/react-query";

import type {
  DigestCadence,
  DigestWeekday,
  MyTeamEmailList,
  OrganizationDigest,
  TeamEmailGroup,
  TeamEmailReceives,
} from "./api/client";
import {
  myTeamEmailQuery,
  organizationDigestQuery,
  setMyTeamEmail,
  setOrganizationDigest,
} from "./api/queries";
import type { SettingValues, SettingsPart } from "./components/ui";
import type { Schedule } from "./digests";

// The Notifications page's one settings form (direction.md §3, Saving
// settings): the Organization digest's settings and each Team's choices of
// its email, by their keys, and the parts one Save sends.

/** The Organization digest's settings, by their keys in the form. */
export const organizationDigestKeys = {
  cadence: "organizationDigest.cadence",
  time: "organizationDigest.time",
  weekday: "organizationDigest.weekday",
  timeZone: "organizationDigest.timeZone",
} as const;

export type OrganizationDigestSettings = Schedule & { timeZone: string };

/** The Organization digest's settings as saved, for the form: unset until it loads. */
export function organizationDigestSettings(d: OrganizationDigest | undefined): SettingValues {
  const k = organizationDigestKeys;
  return {
    [k.cadence]: d?.cadence,
    [k.time]: d?.time,
    [k.weekday]: d?.weekday,
    [k.timeZone]: d?.timeZone,
  };
}

/** What the form's values say of the Organization digest, once it has loaded. */
export function organizationDigestOf(values: SettingValues): OrganizationDigestSettings {
  const k = organizationDigestKeys;
  return {
    cadence: values[k.cadence] as DigestCadence,
    time: values[k.time] as string,
    weekday: values[k.weekday] as DigestWeekday,
    timeZone: values[k.timeZone] as string,
  };
}

/** What the browser's time field holds once it has a whole time: 08:00. */
const wholeTime = /^\d{2}:\d{2}(:\d{2})?$/;

/** Why the Organization digest's time can't be saved, if it can't. */
export function organizationDigestTimeError(values: SettingValues): string | undefined {
  const cadence = values[organizationDigestKeys.cadence];
  const time = values[organizationDigestKeys.time];
  // Not loaded yet, or off, when the time doesn't show.
  if (cadence === undefined || cadence === "off") return undefined;
  return typeof time === "string" && wholeTime.test(time)
    ? undefined
    : "Enter a time as hours and minutes, such as 08:00.";
}

/** Whether the Organization digest, as the form has it, can't be saved. */
export function organizationDigestInvalid(values: SettingValues): boolean {
  return organizationDigestTimeError(values) !== undefined;
}

/**
 * The Organization digest, as a part of the form: one PUT of all of it,
 * whose answer is what's saved.
 */
export function organizationDigestPart(orgSlug: string): SettingsPart<SettingValues> {
  return {
    name: "Organization digest",
    keys: Object.values(organizationDigestKeys),
    queryKey: organizationDigestQuery(orgSlug).queryKey,
    save: (values) => setOrganizationDigest(orgSlug, organizationDigestOf(values)),
  };
}

/** The three groups of a Team's email. */
const groups: TeamEmailGroup[] = ["digest", "routine", "attention"];

/** One group of a Team's email, by its key in the form. */
export function teamEmailKey(teamId: string, group: TeamEmailGroup): string {
  return `teamEmail.${teamId}.${group}`;
}

/** What each Team's email the Account gets, as saved, for the form: by teamEmailKey. */
export function teamEmailSettings(list: MyTeamEmailList | undefined): SettingValues {
  const values: SettingValues = {};
  for (const t of list?.teams ?? []) {
    for (const g of groups) values[teamEmailKey(t.team.id, g)] = t.receives[g];
  }
  return values;
}

/** What the form's values say of a Team's email the Account gets. */
export function teamReceivesOf(values: SettingValues, teamId: string): TeamEmailReceives {
  return {
    digest: values[teamEmailKey(teamId, "digest")] === true,
    routine: values[teamEmailKey(teamId, "routine")] === true,
    attention: values[teamEmailKey(teamId, "attention")] === true,
  };
}

/** A Team's choices as a part of the form, after "The": "email from the Payments Team". */
export function teamEmailPartName(teamName: string): string {
  return `email from the ${teamName} Team`;
}

/**
 * Each Team's choices, as a part of the form: a PUT of all three groups for
 * each Team that changed. Its answer is that Team, so the part writes it
 * into the cached list of every Team itself, cancelling any load of the
 * list first, as the form does for a part's own query: a load from before
 * the save, landing between two Teams' answers, would put back the first.
 * onSaved hears each Team that saved, for the reload after.
 */
export function teamEmailParts(
  queryClient: QueryClient,
  orgSlug: string,
  list: MyTeamEmailList | undefined,
  onSaved?: (teamId: string) => void,
): SettingsPart<SettingValues>[] {
  const listKey = myTeamEmailQuery(orgSlug).queryKey;
  return (list?.teams ?? []).map(({ team }) => ({
    name: teamEmailPartName(team.name),
    subject: `Your email from the ${team.name} Team`,
    keys: groups.map((g) => teamEmailKey(team.id, g)),
    queryKey: listKey,
    save: async (values) => {
      const saved = await setMyTeamEmail(orgSlug, team.id, teamReceivesOf(values, team.id));
      onSaved?.(team.id);
      await queryClient.cancelQueries({ queryKey: listKey, exact: true });
      queryClient.setQueryData<MyTeamEmailList>(listKey, (old) =>
        old ? { ...old, teams: old.teams.map((t) => (t.team.id === team.id ? saved : t)) } : old,
      );
      // Written already: the form writes a whole query's answer, not a Team's.
      return undefined;
    },
  }));
}
